package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"chi-mongo-backend/internal/middleware"
	"chi-mongo-backend/internal/models"
	"chi-mongo-backend/internal/services"
	apperrors "chi-mongo-backend/pkg/errors"
	"chi-mongo-backend/pkg/utils"
)

const (
	ocrCreditCost             = 4
	defaultOCRCreditsPerPage  = 1
	defaultOCRMaxUploadSizeMB = 10
	defaultOCRMaxPages        = 10
	defaultOCRMaxFiles        = 1
	defaultOCRPricingMode     = "per_page"
)

type OCRHandler struct {
	creditsService     services.CreditsService
	userService        services.UserService
	ocrAPIService      services.OCRAPIService
	gpuPoolService     services.GPUPoolService
	usageService       services.UsageService
	betaServiceService services.BetaServiceService
}

func NewOCRHandler(
	creditsService services.CreditsService,
	userService services.UserService,
	ocrAPIService services.OCRAPIService,
	gpuPoolService services.GPUPoolService,
	usageService services.UsageService,
	betaServiceService services.BetaServiceService,
) *OCRHandler {
	return &OCRHandler{
		creditsService:     creditsService,
		userService:        userService,
		ocrAPIService:      ocrAPIService,
		gpuPoolService:     gpuPoolService,
		usageService:       usageService,
		betaServiceService: betaServiceService,
	}
}

func (h *OCRHandler) ProcessOCR(w http.ResponseWriter, r *http.Request) {
	startTime := time.Now()

	billing, billingErr := ResolveServiceBilling(r, models.OCRServiceName)
	if billingErr != nil {
		h.trackUsage(r.Context(), h.usageRequest(r, "unknown", "unknown", false, billingErr.Error(), 0, startTime))
		utils.SendErrorResponse(w, billingErr)
		return
	}
	email := billing.Email
	_, isAPIKeyAuth := middleware.GetAPIKeyFromContext(r.Context())
	policy := effectiveOCRPolicy(h.resolveOCRPolicy(r.Context()))

	var req models.OCRRequest
	if err := utils.DecodeJSONBody(r, &req); err != nil {
		h.trackUsage(r.Context(), h.usageRequest(r, email, email, false, "request body parsing failed: "+err.Error(), 0, startTime))
		utils.SendErrorResponse(w, err)
		return
	}

	preflight, err := req.PreflightWithPolicy(policy)
	if err != nil {
		h.trackUsage(r.Context(), h.usageRequest(r, email, email, false, "validation failed: "+err.Error(), 0, startTime))
		utils.SendErrorResponse(w, apperrors.NewAppError(
			apperrors.ErrValidation,
			http.StatusBadRequest,
			"validation failed: "+err.Error(),
		))
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), services.OCRAPIRequestTimeout())
	defer cancel()

	userID, err := ResolveServiceUser(ctx, h.userService, billing)
	if err != nil {
		h.trackUsage(r.Context(), h.usageRequest(r, email, email, false, err.Error(), 0, startTime))
		utils.SendErrorResponse(w, err)
		return
	}

	runtime := effectiveOCRRuntime(policy)
	if runtime.requiresSession {
		status, err := h.gpuPoolService.GetStatus(ctx, userID, models.OCRGPUServiceTag)
		if err != nil {
			h.trackUsage(r.Context(), h.usageRequest(r, userID, email, false, "failed to check OCR Session: "+err.Error(), 0, startTime))
			utils.SendErrorResponse(w, err)
			return
		}
		if status.State != models.GPUPoolStateReady || !status.UserActive {
			h.trackUsage(r.Context(), h.usageRequest(r, userID, email, false, "OCR Session is not ready", 0, startTime))
			utils.SendJSONResponse(w, http.StatusConflict, models.OCRGPURequiredResponse{
				Success:    false,
				Status:     "ocr_session_required",
				Message:    "Start an OCR Session before running OCR.",
				ServiceTag: models.OCRGPUServiceTag,
				State:      status.State,
				UserActive: status.UserActive,
				PollURL:    status.PollURL,
			})
			return
		}
		if runtime.facet == "" {
			runtime.facet = status.RuntimeFacet
		}
		if runtime.facet == "" {
			runtime.facet = runtime.defaultFacet()
			if _, err := h.gpuPoolService.BindRuntimeFacet(ctx, models.OCRGPUServiceTag, userID, runtime.facet, "session_attach"); err != nil {
				h.trackUsage(r.Context(), h.usageRequest(r, userID, email, false, "failed to attach OCR Session runtime: "+err.Error(), 0, startTime))
				utils.SendErrorResponse(w, err)
				return
			}
		}
	}

	balance, err := h.creditsService.GetBalance(ctx, userID)
	if err != nil {
		h.trackUsage(r.Context(), h.usageRequest(r, userID, email, false, "failed to check balance: "+err.Error(), 0, startTime))
		utils.SendErrorResponse(w, err)
		return
	}
	ocrCharge := resolveOCRCharge(policy, preflight.PageCount)
	if balance.Credits < ocrCharge {
		h.trackUsage(r.Context(), h.usageRequest(r, userID, email, false, "insufficient credits for OCR operation", 0, startTime))
		utils.SendErrorResponse(w, apperrors.NewAppError(
			apperrors.ErrInsufficientCredits,
			http.StatusBadRequest,
			fmt.Sprintf("insufficient credits for OCR operation (minimum %d credits required)", ocrCharge),
		))
		return
	}

	ocrResult, err := h.ocrAPIService.ProcessOCR(ctx, &req, models.OCRRuntimeOptions{
		Facet:         runtime.facet,
		AllowFailover: runtime.failoverEnabled,
		DirectAPIURL:  runtime.directAPIURL,
		FallbackURL:   runtime.fallbackURL,
	})
	if err != nil {
		h.trackUsage(r.Context(), h.usageRequest(r, userID, email, false, "OCR operation failed: "+err.Error(), 0, startTime))
		statusCode := http.StatusBadGateway
		message := "OCR operation failed: " + err.Error()
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			statusCode = http.StatusGatewayTimeout
			message = "OCR operation timed out"
		}
		utils.SendErrorResponse(w, apperrors.NewAppError(
			apperrors.ErrInternalServer,
			statusCode,
			message,
		))
		return
	}
	if ocrResult == nil || !ocrResult.Success {
		ocrResult = normalizeOCRFailureResult(&req, ocrResult)
		msg := ocrResult.Message
		h.trackUsage(r.Context(), h.usageRequest(r, userID, email, false, msg, 0, startTime))
		utils.SendJSONResponse(w, ocrFailureStatusCode(ocrResult), ocrResult)
		return
	}
	if runtime.requiresSession && ocrResult.RuntimeFacet == models.OCRRuntimeFacetGPUPool && runtime.facet == models.OCRRuntimeFacetDirectAPI && ocrResult.FailoverReason != "" {
		if _, err := h.gpuPoolService.BindRuntimeFacet(ctx, models.OCRGPUServiceTag, userID, models.OCRRuntimeFacetGPUPool, ocrResult.FailoverReason); err != nil {
			h.trackUsage(r.Context(), h.usageRequest(r, userID, email, false, "OCR completed but failed to bind recovery runtime: "+err.Error(), 0, startTime))
			utils.SendErrorResponse(w, apperrors.NewAppError(
				apperrors.ErrInternalServer,
				http.StatusInternalServerError,
				"OCR completed but failed to update OCR Session recovery state",
			))
			return
		}
	}

	updatedBalance, err := h.creditsService.DeductCredits(ctx, &models.DeductCreditsRequest{
		UserID: userID,
		Amount: ocrCharge,
	})
	if err != nil {
		h.trackUsage(r.Context(), h.usageRequest(r, userID, email, false, "OCR completed but failed to deduct credits: "+err.Error(), 0, startTime))
		utils.SendErrorResponse(w, apperrors.NewAppError(
			apperrors.ErrInternalServer,
			http.StatusInternalServerError,
			"OCR completed but failed to deduct credits: "+err.Error(),
		))
		return
	}

	h.trackUsage(r.Context(), h.usageRequest(r, userID, email, true, "", ocrCharge, startTime))

	if isAPIKeyAuth {
		utils.SendJSONResponse(w, http.StatusOK, ocrResult)
		return
	}
	utils.SendJSONResponse(w, http.StatusOK, &models.OCRResponse{
		Message:          "OCR completed successfully",
		UserID:           userID,
		RemainingCredits: updatedBalance.Credits,
		OCRResult:        ocrResult,
		ProcessedAt:      time.Now(),
	})
}

func (h *OCRHandler) resolveOCRPolicy(ctx context.Context) *models.ServicePolicy {
	if h == nil || h.betaServiceService == nil {
		return nil
	}
	service, err := h.betaServiceService.GetActiveByServiceName(ctx, models.OCRServiceName)
	if err != nil || service == nil {
		return nil
	}
	return service.ServicePolicy
}

func effectiveOCRPolicy(policy *models.ServicePolicy) *models.ServicePolicy {
	maxUpload := defaultOCRMaxUploadSizeMB
	maxPages := defaultOCRMaxPages
	maxFiles := defaultOCRMaxFiles
	creditsPerPage := defaultOCRCreditsPerPage
	creditsPerHit := ocrCreditCost
	mode := defaultOCRPricingMode

	requiresSession := true
	failoverEnabled := true
	failbackWithinSession := false
	directEnabled := true
	gpuPoolEnabled := true
	randomReqIDRequired := true
	redactDocumentContent := true
	effective := &models.ServicePolicy{
		Limits: &models.ServicePolicyLimits{
			MaxUploadSizeMB: &maxUpload,
			MaxPages:        &maxPages,
			MaxFiles:        &maxFiles,
			AllowedFormats:  []string{"pdf", "jpg", "jpeg", "png"},
		},
		Pricing: &models.ServicePolicyPricing{
			Mode:           mode,
			CreditsPerHit:  &creditsPerHit,
			CreditsPerPage: &creditsPerPage,
		},
		Runtime: &models.ServicePolicyRuntime{
			RequiresSession:       &requiresSession,
			FacetPriority:         []string{models.OCRRuntimeFacetDirectAPI, models.OCRRuntimeFacetGPUPool},
			FailoverEnabled:       &failoverEnabled,
			FailbackWithinSession: &failbackWithinSession,
			Facets: map[string]models.RuntimeFacet{
				models.OCRRuntimeFacetDirectAPI: {
					Enabled:                &directEnabled,
					URL:                    services.OCRPrimaryURL(),
					HealthCheckEnabled:     &directEnabled,
					RequestTimeoutSeconds:  intPtr(int(services.OCRAPIRequestTimeout().Seconds())),
					AnonymousHeaderProfile: "generic",
				},
				models.OCRRuntimeFacetGPUPool: {
					Enabled: &gpuPoolEnabled,
					URL:     services.OCRFallbackURL(),
				},
			},
			Safety: &models.RuntimeSafetyPolicy{
				ForbiddenRoutes:       []string{"/document/extract"},
				RandomReqIDRequired:   &randomReqIDRequired,
				RedactDocumentContent: &redactDocumentContent,
			},
		},
	}
	if policy == nil {
		return effective
	}
	if policy.Limits != nil {
		if policy.Limits.MaxUploadSizeMB != nil {
			effective.Limits.MaxUploadSizeMB = policy.Limits.MaxUploadSizeMB
		}
		if policy.Limits.MaxPages != nil {
			effective.Limits.MaxPages = policy.Limits.MaxPages
		}
		if policy.Limits.MaxFiles != nil {
			effective.Limits.MaxFiles = policy.Limits.MaxFiles
		}
		if len(policy.Limits.AllowedFormats) > 0 {
			effective.Limits.AllowedFormats = policy.Limits.AllowedFormats
		}
	}
	if policy.Pricing != nil {
		if strings.TrimSpace(policy.Pricing.Mode) != "" {
			effective.Pricing.Mode = strings.ToLower(strings.TrimSpace(policy.Pricing.Mode))
		}
		if policy.Pricing.CreditsPerHit != nil {
			effective.Pricing.CreditsPerHit = policy.Pricing.CreditsPerHit
		}
		if policy.Pricing.CreditsPerPage != nil {
			effective.Pricing.CreditsPerPage = policy.Pricing.CreditsPerPage
		}
	}
	if policy.Runtime != nil {
		mergeOCRRuntime(effective.Runtime, policy.Runtime)
	}
	return effective
}

func resolveOCRCharge(policy *models.ServicePolicy, pageCount int) int {
	if pageCount < 1 {
		pageCount = 1
	}
	if policy == nil || policy.Pricing == nil {
		return defaultOCRCreditsPerPage * pageCount
	}
	mode := strings.ToLower(strings.TrimSpace(policy.Pricing.Mode))
	pageCharge := policy.PageCredits(defaultOCRCreditsPerPage) * pageCount
	hitCharge := policy.HitCredits(ocrCreditCost)
	switch mode {
	case "per_hit":
		return hitCharge
	case "hybrid":
		if hitCharge > pageCharge {
			return hitCharge
		}
		return pageCharge
	case "per_page", "":
		return pageCharge
	default:
		return pageCharge
	}
}

type resolvedOCRRuntime struct {
	requiresSession bool
	failoverEnabled bool
	facet           string
	directAPIURL    string
	fallbackURL     string
}

func (r resolvedOCRRuntime) defaultFacet() string {
	if r.facet != "" {
		return r.facet
	}
	return models.OCRRuntimeFacetGPUPool
}

func effectiveOCRRuntime(policy *models.ServicePolicy) resolvedOCRRuntime {
	runtime := resolvedOCRRuntime{
		requiresSession: true,
		failoverEnabled: true,
		facet:           models.OCRRuntimeFacetGPUPool,
		directAPIURL:    services.OCRPrimaryURL(),
		fallbackURL:     services.OCRFallbackURL(),
	}
	if policy == nil || policy.Runtime == nil {
		return runtime
	}
	if policy.Runtime.RequiresSession != nil {
		runtime.requiresSession = *policy.Runtime.RequiresSession
	}
	if policy.Runtime.FailoverEnabled != nil {
		runtime.failoverEnabled = *policy.Runtime.FailoverEnabled
	}
	directEnabled := true
	gpuPoolEnabled := true
	if policy.Runtime.Facets != nil {
		if facet, ok := policy.Runtime.Facets[models.OCRRuntimeFacetDirectAPI]; ok {
			directEnabled = facet.Enabled == nil || *facet.Enabled
			if strings.TrimSpace(facet.URL) != "" {
				runtime.directAPIURL = strings.TrimSpace(facet.URL)
			}
		}
		if facet, ok := policy.Runtime.Facets[models.OCRRuntimeFacetGPUPool]; ok {
			gpuPoolEnabled = facet.Enabled == nil || *facet.Enabled
			if strings.TrimSpace(facet.URL) != "" {
				runtime.fallbackURL = strings.TrimSpace(facet.URL)
			}
		}
	}
	runtime.facet = ""
	for _, facet := range policy.Runtime.FacetPriority {
		switch strings.ToLower(strings.TrimSpace(facet)) {
		case models.OCRRuntimeFacetDirectAPI:
			if directEnabled {
				runtime.facet = models.OCRRuntimeFacetDirectAPI
				return runtime
			}
		case models.OCRRuntimeFacetGPUPool:
			if gpuPoolEnabled {
				runtime.facet = models.OCRRuntimeFacetGPUPool
				return runtime
			}
		}
	}
	if directEnabled {
		runtime.facet = models.OCRRuntimeFacetDirectAPI
	} else if gpuPoolEnabled {
		runtime.facet = models.OCRRuntimeFacetGPUPool
	}
	return runtime
}

func mergeOCRRuntime(base, override *models.ServicePolicyRuntime) {
	if base == nil || override == nil {
		return
	}
	if override.RequiresSession != nil {
		base.RequiresSession = override.RequiresSession
	}
	if override.FailoverEnabled != nil {
		base.FailoverEnabled = override.FailoverEnabled
	}
	if override.FailbackWithinSession != nil {
		base.FailbackWithinSession = override.FailbackWithinSession
	}
	if len(override.FacetPriority) > 0 {
		base.FacetPriority = override.FacetPriority
	}
	if len(override.Facets) > 0 {
		if base.Facets == nil {
			base.Facets = map[string]models.RuntimeFacet{}
		}
		for name, facet := range override.Facets {
			base.Facets[name] = mergeRuntimeFacet(base.Facets[name], facet)
		}
	}
	if override.Safety != nil {
		base.Safety = override.Safety
	}
}

func mergeRuntimeFacet(base, override models.RuntimeFacet) models.RuntimeFacet {
	if override.Enabled != nil {
		base.Enabled = override.Enabled
	}
	if strings.TrimSpace(override.URL) != "" {
		base.URL = strings.TrimSpace(override.URL)
	}
	if override.HealthCheckEnabled != nil {
		base.HealthCheckEnabled = override.HealthCheckEnabled
	}
	if override.RequestTimeoutSeconds != nil {
		base.RequestTimeoutSeconds = override.RequestTimeoutSeconds
	}
	if override.StopEndsProvider != nil {
		base.StopEndsProvider = override.StopEndsProvider
	}
	if strings.TrimSpace(override.AnonymousHeaderProfile) != "" {
		base.AnonymousHeaderProfile = strings.TrimSpace(override.AnonymousHeaderProfile)
	}
	return base
}

func intPtr(value int) *int {
	return &value
}

func (h *OCRHandler) usageRequest(r *http.Request, userID, email string, success bool, errMsg string, creditsUsed int, start time.Time) *models.UsageTrackingRequest {
	return &models.UsageTrackingRequest{
		UserID:      userID,
		Email:       email,
		ServiceName: models.OCRServiceName,
		Endpoint:    r.URL.Path,
		Method:      r.Method,
		Success:     success,
		ErrorMsg:    errMsg,
		CreditsUsed: creditsUsed,
		IPAddress:   h.getClientIP(r),
		UserAgent:   r.UserAgent(),
		AuthMethod:  middleware.ResolveAuthMethod(r),
		ProcessTime: time.Since(start).Milliseconds(),
	}
}

func normalizeOCRFailureResult(req *models.OCRRequest, result *models.OCRResult) *models.OCRResult {
	if result == nil {
		return &models.OCRResult{
			ReqID:   req.ReqID,
			Success: false,
			Status:  "failed",
			Message: "OCR operation failed",
			Data: models.OCRData{
				Text:   "",
				Blocks: []map[string]interface{}{},
			},
		}
	}
	if result.ReqID == "" {
		result.ReqID = req.ReqID
	}
	if result.Status == "" {
		result.Status = "failed"
	}
	if result.Message == "" {
		result.Message = "OCR operation failed"
	}
	if result.Data.Blocks == nil {
		result.Data.Blocks = []map[string]interface{}{}
	}
	return result
}

func ocrFailureStatusCode(result *models.OCRResult) int {
	if result.UpstreamStatus >= http.StatusInternalServerError {
		return http.StatusBadGateway
	}
	return http.StatusBadRequest
}

func (h *OCRHandler) trackUsage(ctx context.Context, req *models.UsageTrackingRequest) {
	go func() {
		trackCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := h.usageService.TrackUsage(trackCtx, req); err != nil {
			fmt.Printf("Failed to track OCR usage: %v\n", err)
		}
	}()
}

func (h *OCRHandler) getClientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		if idx := strings.Index(xff, ","); idx != -1 {
			return strings.TrimSpace(xff[:idx])
		}
		return strings.TrimSpace(xff)
	}
	if xri := r.Header.Get("X-Real-IP"); xri != "" {
		return strings.TrimSpace(xri)
	}
	if idx := strings.LastIndex(r.RemoteAddr, ":"); idx != -1 {
		return r.RemoteAddr[:idx]
	}
	return r.RemoteAddr
}
