package services

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"chi-mongo-backend/internal/models"
)

func TestOCRAPIRequestTimeoutDefaultAndEnv(t *testing.T) {
	t.Setenv("OCR_API_TIMEOUT_SECONDS", "")
	if got := OCRAPIRequestTimeout(); got != 300*time.Second {
		t.Fatalf("default OCR timeout = %s, want 300s", got)
	}

	t.Setenv("OCR_API_TIMEOUT_SECONDS", "900")
	if got := OCRAPIRequestTimeout(); got != 900*time.Second {
		t.Fatalf("env OCR timeout = %s, want 900s", got)
	}
}

func TestOCRAPIServicePrimaryTextContract(t *testing.T) {
	svc := &ocrAPIService{
		httpClient: &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/document/extract-text" {
					t.Fatalf("unexpected path: %s", r.URL.Path)
				}
				if got := r.Header.Get("Content-Type"); got != "application/json" {
					t.Fatalf("Content-Type = %q, want application/json", got)
				}
				if got := r.Header.Get("Accept"); got != "text/plain" {
					t.Fatalf("Accept = %q, want text/plain", got)
				}
				if got := r.Header.Get("User-Agent"); got != "api-client" {
					t.Fatalf("User-Agent = %q, want api-client", got)
				}
				var payload map[string]string
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Fatalf("failed to decode payload: %v", err)
				}
				if payload["req_id"] == "" || payload["req_id"] == "req-1" {
					t.Fatalf("provider req_id = %q, want random non-customer id", payload["req_id"])
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("hello text")),
				}, nil
			}),
		},
		mode:       ocrProviderModePrimaryOnly,
		primaryURL: "http://ocr.example/document/extract-text",
	}

	result, err := svc.ProcessOCR(context.Background(), &models.OCRRequest{
		ReqID:     "req-1",
		DocBase64: "valid-base64-ish",
	})
	if err != nil {
		t.Fatalf("ProcessOCR returned error: %v", err)
	}
	if result == nil || !result.Success {
		t.Fatalf("expected successful OCR result, got %+v", result)
	}
	if result.ReqID != "req-1" || result.Data.Text != "hello text" {
		t.Fatalf("unexpected normalized OCR result: %+v", result)
	}
	if len(result.Data.Blocks) != 0 {
		t.Fatalf("blocks = %+v, want empty", result.Data.Blocks)
	}
}

func TestOCRAPIServiceFallsBackAndDiscardsBlocks(t *testing.T) {
	var paths []string
	svc := &ocrAPIService{
		httpClient: &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				paths = append(paths, r.URL.Path)
				var payload map[string]string
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Fatalf("failed to decode payload: %v", err)
				}
				if payload["req_id"] == "" || payload["req_id"] == "req-2" {
					t.Fatalf("provider req_id = %q, want random non-customer id", payload["req_id"])
				}
				if r.URL.Path == "/document/extract-text" {
					return &http.Response{
						StatusCode: http.StatusInternalServerError,
						Header:     make(http.Header),
						Body:       io.NopCloser(strings.NewReader("Unable to process request")),
					}, nil
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body: io.NopCloser(strings.NewReader(`{
						"req_id":"provider-id",
						"success":true,
						"status":"completed",
						"data":{"text":"fallback text","blocks":[{"x":1}]}
					}`)),
				}, nil
			}),
		},
		mode:        ocrProviderModePrimaryWithFallback,
		primaryURL:  "http://ocr.example/document/extract-text",
		fallbackURL: "http://ocr.example/session-json",
	}

	result, err := svc.ProcessOCR(context.Background(), &models.OCRRequest{
		ReqID:     "req-2",
		DocBase64: "valid-base64-ish",
	})
	if err != nil {
		t.Fatalf("ProcessOCR returned error: %v", err)
	}
	if strings.Join(paths, ",") != "/document/extract-text,/session-json" {
		t.Fatalf("paths = %v, want primary then fallback", paths)
	}
	if result == nil || !result.Success || result.ReqID != "req-2" || result.Data.Text != "fallback text" {
		t.Fatalf("unexpected fallback result: %+v", result)
	}
	if len(result.Data.Blocks) != 0 {
		t.Fatalf("blocks = %+v, want empty", result.Data.Blocks)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}
