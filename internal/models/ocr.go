package models

import (
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

const (
	OCRServiceName   = "ocr"
	OCRGPUServiceTag = "ocr-gpu"

	OCRRuntimeFacetDirectAPI = "direct_api"
	OCRRuntimeFacetGPUPool   = "gpu_pool"
)

type OCRRequest struct {
	ReqID     string `json:"req_id" validate:"required"`
	DocBase64 string `json:"doc_base64" validate:"required"`
}

type OCRData struct {
	Text   string                   `json:"text"`
	Blocks []map[string]interface{} `json:"blocks"`
}

type OCRResult struct {
	ReqID          string  `json:"req_id"`
	Success        bool    `json:"success"`
	Status         string  `json:"status"`
	Message        string  `json:"message,omitempty"`
	Data           OCRData `json:"data"`
	UpstreamStatus int     `json:"-"`
	RuntimeFacet   string  `json:"-"`
	FailoverReason string  `json:"-"`
}

type OCRRuntimeOptions struct {
	Facet         string
	AllowFailover bool
	DirectAPIURL  string
	FallbackURL   string
	Timeout       time.Duration
}

type OCRResponse struct {
	Message          string     `json:"message"`
	UserID           string     `json:"userId"`
	RemainingCredits int        `json:"remainingCredits"`
	OCRResult        *OCRResult `json:"ocrResult"`
	ProcessedAt      time.Time  `json:"processedAt"`
}

type OCRDocumentFormat string

const (
	OCRDocumentFormatPDF  OCRDocumentFormat = "pdf"
	OCRDocumentFormatJPG  OCRDocumentFormat = "jpg"
	OCRDocumentFormatJPEG OCRDocumentFormat = "jpeg"
	OCRDocumentFormatPNG  OCRDocumentFormat = "png"
)

type OCRDocumentPreflight struct {
	SizeBytes int
	Format    OCRDocumentFormat
	PageCount int
}

type OCRGPURequiredResponse struct {
	Success    bool         `json:"success"`
	Status     string       `json:"status"`
	Message    string       `json:"message"`
	ServiceTag string       `json:"serviceTag"`
	State      GPUPoolState `json:"state"`
	UserActive bool         `json:"userActive"`
	PollURL    string       `json:"pollUrl,omitempty"`
}

func (r *OCRRequest) Validate() error {
	if strings.TrimSpace(r.ReqID) == "" {
		return errors.New("req_id is required and cannot be empty")
	}
	if strings.TrimSpace(r.DocBase64) == "" {
		return errors.New("doc_base64 is required and cannot be empty")
	}
	if len(r.DocBase64) < 10 {
		return errors.New("doc_base64 appears to be too short to be a valid document")
	}
	return nil
}

func (r *OCRRequest) ValidateWithPolicy(policy *ServicePolicy) error {
	_, err := r.PreflightWithPolicy(policy)
	return err
}

func (r *OCRRequest) PreflightWithPolicy(policy *ServicePolicy) (*OCRDocumentPreflight, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}

	data, err := r.decodedDocumentBytes()
	if err != nil {
		return nil, err
	}

	format, err := detectOCRDocumentFormat(data)
	if err != nil {
		return nil, err
	}
	if err := validateOCRAllowedFormat(format, policy); err != nil {
		return nil, err
	}

	pageCount, err := countOCRDocumentPages(data, format)
	if err != nil {
		return nil, err
	}
	preflight := &OCRDocumentPreflight{
		SizeBytes: len(data),
		Format:    format,
		PageCount: pageCount,
	}

	if policy == nil || policy.Limits == nil {
		return preflight, nil
	}
	if policy.Limits.MaxFiles != nil && *policy.Limits.MaxFiles < 1 {
		return nil, fmt.Errorf("document exceeds max file limit of %d", *policy.Limits.MaxFiles)
	}
	if policy.Limits.MaxUploadSizeMB != nil {
		maxBytes := *policy.Limits.MaxUploadSizeMB * 1024 * 1024
		if preflight.SizeBytes > maxBytes {
			return nil, fmt.Errorf("document exceeds max upload size of %d MB", *policy.Limits.MaxUploadSizeMB)
		}
	}
	if policy.Limits.MaxPages != nil && preflight.PageCount > *policy.Limits.MaxPages {
		return nil, fmt.Errorf("document exceeds max page limit of %d", *policy.Limits.MaxPages)
	}
	return preflight, nil
}

func (r *OCRRequest) decodedDocumentSizeBytes() (int, error) {
	decoded, err := r.decodedDocumentBytes()
	if err != nil {
		return 0, err
	}
	return len(decoded), nil
}

func (r *OCRRequest) decodedDocumentBytes() ([]byte, error) {
	payload := strings.TrimSpace(r.DocBase64)
	if idx := strings.Index(payload, ","); idx > 0 {
		prefix := strings.ToLower(payload[:idx])
		if strings.HasPrefix(prefix, "data:") && strings.Contains(prefix, ";base64") {
			payload = payload[idx+1:]
		}
	}
	if payload == "" {
		return nil, errors.New("doc_base64 is required and cannot be empty")
	}

	for _, decoder := range []func(string) ([]byte, error){
		base64.StdEncoding.DecodeString,
		base64.RawStdEncoding.DecodeString,
		base64.URLEncoding.DecodeString,
		base64.RawURLEncoding.DecodeString,
	} {
		if decoded, err := decoder(payload); err == nil {
			return decoded, nil
		}
	}
	return nil, errors.New("doc_base64 is not valid base64")
}

func detectOCRDocumentFormat(data []byte) (OCRDocumentFormat, error) {
	if len(data) >= 4 && string(data[:4]) == "%PDF" {
		return OCRDocumentFormatPDF, nil
	}
	if len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n" {
		return OCRDocumentFormatPNG, nil
	}
	if len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff {
		return OCRDocumentFormatJPG, nil
	}
	return "", errors.New("document format is not supported")
}

func validateOCRAllowedFormat(format OCRDocumentFormat, policy *ServicePolicy) error {
	if policy == nil || policy.Limits == nil || len(policy.Limits.AllowedFormats) == 0 {
		return nil
	}
	for _, allowed := range policy.Limits.AllowedFormats {
		normalized := strings.ToLower(strings.TrimSpace(allowed))
		if normalized == string(format) {
			return nil
		}
		if format == OCRDocumentFormatJPG && normalized == string(OCRDocumentFormatJPEG) {
			return nil
		}
		if format == OCRDocumentFormatJPEG && normalized == string(OCRDocumentFormatJPG) {
			return nil
		}
	}
	return fmt.Errorf("document format %s is not allowed", format)
}

func countOCRDocumentPages(data []byte, format OCRDocumentFormat) (int, error) {
	switch format {
	case OCRDocumentFormatPDF:
		count := len(regexp.MustCompile(`/Type\s*/Page\b`).FindAll(data, -1))
		if count == 0 {
			return 0, errors.New("could not determine PDF page count")
		}
		return count, nil
	case OCRDocumentFormatJPG, OCRDocumentFormatJPEG, OCRDocumentFormatPNG:
		return 1, nil
	default:
		return 0, errors.New("document format is not supported")
	}
}
