package services

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"chi-mongo-backend/internal/models"
)

const defaultOCRAPITimeout = 300 * time.Second
const (
	ocrProviderModePrimaryWithFallback = "primary_with_fallback"
	ocrProviderModePrimaryOnly         = "primary_only"
	ocrProviderModeFallbackOnly        = "fallback_only"

	defaultOCRPrimaryURL = "http://164.52.194.75:5006/document/extract-text"
)

type OCRAPIService interface {
	ProcessOCR(ctx context.Context, req *models.OCRRequest, opts ...models.OCRRuntimeOptions) (*models.OCRResult, error)
}

type ocrAPIService struct {
	httpClient  *http.Client
	mode        string
	primaryURL  string
	fallbackURL string
}

func NewOCRAPIService() OCRAPIService {
	return &ocrAPIService{
		httpClient: &http.Client{
			Timeout: OCRAPIRequestTimeout(),
		},
		mode:        getOCRProviderMode(),
		primaryURL:  getOCRPrimaryURL(),
		fallbackURL: getOCRFallbackURL(),
	}
}

func (s *ocrAPIService) ProcessOCR(ctx context.Context, req *models.OCRRequest, opts ...models.OCRRuntimeOptions) (*models.OCRResult, error) {
	if len(opts) > 0 {
		return s.processWithRuntimeOptions(ctx, req, opts[0])
	}
	mode := normalizeOCRProviderMode(s.mode)
	switch mode {
	case ocrProviderModePrimaryOnly:
		return s.processPrimaryTextOCR(ctx, req)
	case ocrProviderModePrimaryWithFallback:
		primaryResult, primaryErr := s.processPrimaryTextOCR(ctx, req)
		if primaryErr == nil && primaryResult != nil && primaryResult.Success {
			return primaryResult, nil
		}
		fallbackResult, fallbackErr := s.processFallbackJSONOCR(ctx, req)
		if fallbackErr == nil {
			return fallbackResult, nil
		}
		if primaryErr != nil {
			return nil, primaryErr
		}
		return primaryResult, nil
	case ocrProviderModeFallbackOnly:
		fallthrough
	default:
		return s.processFallbackJSONOCR(ctx, req)
	}
}

func (s *ocrAPIService) processWithRuntimeOptions(ctx context.Context, req *models.OCRRequest, opts models.OCRRuntimeOptions) (*models.OCRResult, error) {
	facet := normalizeOCRRuntimeFacet(opts.Facet)
	originalPrimaryURL := s.primaryURL
	originalFallbackURL := s.fallbackURL
	defer func() {
		s.primaryURL = originalPrimaryURL
		s.fallbackURL = originalFallbackURL
	}()
	if opts.DirectAPIURL != "" {
		s.primaryURL = opts.DirectAPIURL
	}
	if opts.FallbackURL != "" {
		s.fallbackURL = opts.FallbackURL
	}
	switch facet {
	case models.OCRRuntimeFacetDirectAPI:
		primaryResult, primaryErr := s.processPrimaryTextOCR(ctx, req)
		if primaryErr == nil && primaryResult != nil && primaryResult.Success {
			primaryResult.RuntimeFacet = models.OCRRuntimeFacetDirectAPI
			return primaryResult, nil
		}
		if !opts.AllowFailover {
			if primaryErr != nil {
				return nil, primaryErr
			}
			if primaryResult != nil {
				primaryResult.RuntimeFacet = models.OCRRuntimeFacetDirectAPI
			}
			return primaryResult, nil
		}
		fallbackResult, fallbackErr := s.processFallbackJSONOCR(ctx, req)
		if fallbackErr == nil && fallbackResult != nil {
			fallbackResult.RuntimeFacet = models.OCRRuntimeFacetGPUPool
			fallbackResult.FailoverReason = "direct_api_failed"
			return fallbackResult, nil
		}
		if primaryErr != nil {
			return nil, primaryErr
		}
		if fallbackErr != nil {
			return nil, fallbackErr
		}
		return primaryResult, nil
	case models.OCRRuntimeFacetGPUPool:
		result, err := s.processFallbackJSONOCR(ctx, req)
		if result != nil {
			result.RuntimeFacet = models.OCRRuntimeFacetGPUPool
		}
		return result, err
	default:
		return s.processFallbackJSONOCR(ctx, req)
	}
}

func (s *ocrAPIService) processPrimaryTextOCR(ctx context.Context, req *models.OCRRequest) (*models.OCRResult, error) {
	providerReqID, err := randomOCRProviderReqID()
	if err != nil {
		return nil, err
	}
	payload := map[string]interface{}{
		"req_id":     providerReqID,
		"doc_base64": req.DocBase64,
	}

	jsonData, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request payload: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, "POST", s.primaryURL, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, fmt.Errorf("failed to create HTTP request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/plain")
	httpReq.Header.Set("User-Agent", "api-client")

	resp, err := s.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("failed to call OCR primary provider: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	log.Printf("OCR primary provider response status=%d bytes=%d", resp.StatusCode, len(body))

	if resp.StatusCode != http.StatusOK {
		return &models.OCRResult{
			ReqID:          req.ReqID,
			Success:        false,
			Status:         "failed",
			Message:        "OCR operation failed",
			UpstreamStatus: resp.StatusCode,
			RuntimeFacet:   models.OCRRuntimeFacetDirectAPI,
			Data: models.OCRData{
				Text:   "",
				Blocks: []map[string]interface{}{},
			},
		}, nil
	}
	return &models.OCRResult{
		ReqID:          req.ReqID,
		Success:        true,
		Status:         "completed",
		Message:        "Document extraction completed successfully",
		UpstreamStatus: resp.StatusCode,
		RuntimeFacet:   models.OCRRuntimeFacetDirectAPI,
		Data: models.OCRData{
			Text:   string(body),
			Blocks: []map[string]interface{}{},
		},
	}, nil
}

func (s *ocrAPIService) processFallbackJSONOCR(ctx context.Context, req *models.OCRRequest) (*models.OCRResult, error) {
	providerReqID, err := randomOCRProviderReqID()
	if err != nil {
		return nil, err
	}
	payload := map[string]interface{}{
		"req_id":     providerReqID,
		"doc_base64": req.DocBase64,
	}

	jsonData, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request payload: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, "POST", s.fallbackURL, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, fmt.Errorf("failed to create HTTP request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := s.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("failed to call OCR fallback provider: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	log.Printf("OCR fallback provider response status=%d bytes=%d", resp.StatusCode, len(body))

	var result models.OCRResult
	if err := json.Unmarshal(body, &result); err != nil {
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("OCR fallback provider returned status %d with unparseable response: %w", resp.StatusCode, err)
		}
		return nil, fmt.Errorf("failed to parse OCR fallback provider response: %w", err)
	}

	normalizeOCRResult(&result, req.ReqID, resp.StatusCode)

	if resp.StatusCode != http.StatusOK && result.Success {
		return nil, fmt.Errorf("OCR API returned status %d for successful response", resp.StatusCode)
	}

	return &result, nil
}

func normalizeOCRResult(result *models.OCRResult, reqID string, upstreamStatus int) {
	result.ReqID = reqID
	result.UpstreamStatus = upstreamStatus
	result.Data.Blocks = []map[string]interface{}{}
	if result.Status == "" {
		if result.Success {
			result.Status = "completed"
		} else {
			result.Status = "failed"
		}
	}
	if result.Message == "" {
		if result.Success {
			result.Message = "Document extraction completed successfully"
		} else {
			result.Message = "OCR operation failed"
		}
	}
}

func normalizeOCRRuntimeFacet(facet string) string {
	switch strings.ToLower(strings.TrimSpace(facet)) {
	case models.OCRRuntimeFacetDirectAPI:
		return models.OCRRuntimeFacetDirectAPI
	case models.OCRRuntimeFacetGPUPool:
		return models.OCRRuntimeFacetGPUPool
	default:
		return ""
	}
}

func getOCRPrimaryURL() string {
	return OCRPrimaryURL()
}

func OCRPrimaryURL() string {
	if value := os.Getenv("OCR_PRIMARY_URL"); value != "" {
		return value
	}
	return defaultOCRPrimaryURL
}

func getOCRFallbackURL() string {
	return OCRFallbackURL()
}

func OCRFallbackURL() string {
	if value := os.Getenv("OCR_FALLBACK_URL"); value != "" {
		return value
	}
	if value := os.Getenv("OCR_API_URL"); value != "" {
		return value
	}
	return "https://api.automica.ai/v1/ocr/gpu"
}

func getOCRProviderMode() string {
	return normalizeOCRProviderMode(os.Getenv("OCR_PROVIDER_MODE"))
}

func normalizeOCRProviderMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case ocrProviderModePrimaryWithFallback:
		return ocrProviderModePrimaryWithFallback
	case ocrProviderModePrimaryOnly:
		return ocrProviderModePrimaryOnly
	case ocrProviderModeFallbackOnly:
		return ocrProviderModeFallbackOnly
	default:
		return ocrProviderModeFallbackOnly
	}
}

func randomOCRProviderReqID() (string, error) {
	var buf [24]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("failed to create OCR provider request id: %w", err)
	}
	return hex.EncodeToString(buf[:]), nil
}

func OCRAPIRequestTimeout() time.Duration {
	value := os.Getenv("OCR_API_TIMEOUT_SECONDS")
	if value == "" {
		return defaultOCRAPITimeout
	}
	seconds, err := strconv.Atoi(value)
	if err != nil || seconds <= 0 {
		log.Printf("Invalid OCR_API_TIMEOUT_SECONDS=%q; using default %s", value, defaultOCRAPITimeout)
		return defaultOCRAPITimeout
	}
	return time.Duration(seconds) * time.Second
}
