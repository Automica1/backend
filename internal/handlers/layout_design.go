package handlers

import (
	"net/http"
	"strings"

	"chi-mongo-backend/internal/middleware"
	"chi-mongo-backend/internal/models"
	"chi-mongo-backend/internal/services"
	apperrors "chi-mongo-backend/pkg/errors"
	"chi-mongo-backend/pkg/utils"
)

type LayoutDesignHandler struct {
	creditsService services.CreditsService
	userService    services.UserService
	usageService   services.UsageService
}

func NewLayoutDesignHandler(creditsService services.CreditsService, userService services.UserService, usageService services.UsageService) *LayoutDesignHandler {
	return &LayoutDesignHandler{creditsService: creditsService, userService: userService, usageService: usageService}
}

func (h *LayoutDesignHandler) ChargeGeneration(w http.ResponseWriter, r *http.Request) {
	var req models.LayoutDesignChargeRequest
	if err := utils.DecodeJSONBody(r, &req); err != nil {
		utils.SendErrorResponse(w, err)
		return
	}

	email, ok := middleware.GetEmailFromContext(r.Context())
	if !ok || strings.TrimSpace(email) == "" {
		utils.SendErrorResponse(w, apperrors.NewAppError(apperrors.ErrUnauthorized, http.StatusUnauthorized, "authentication required"))
		return
	}
	user, err := h.userService.GetUserByEmail(r.Context(), email)
	if err != nil {
		utils.SendErrorResponse(w, err)
		return
	}

	balance, err := h.creditsService.DeductCredits(r.Context(), &models.DeductCreditsRequest{UserID: user.UserID, Amount: req.Credits})
	if err != nil {
		utils.SendErrorResponse(w, err)
		return
	}

	if h.usageService != nil {
		_ = h.usageService.TrackUsage(r.Context(), &models.UsageTrackingRequest{
			UserID:      user.UserID,
			Email:       email,
			ServiceName: "layout-design",
			Endpoint:    "/api/v1/layout-design/charge",
			Method:      http.MethodPost,
			Success:     true,
			CreditsUsed: req.Credits,
			RequestID:   req.RequestID,
			IPAddress:   r.RemoteAddr,
			UserAgent:   r.UserAgent(),
			AuthMethod:  "bearer",
			ProcessTime: req.ProcessTimeMS,
		})
	}

	utils.SendJSONResponse(w, http.StatusOK, &models.LayoutDesignChargeResponse{
		Message:          "Layout generation charged successfully",
		RemainingCredits: balance.Credits,
		CreditsCharged:   req.Credits,
	})
}
