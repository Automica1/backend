package models

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
)

func TestOCRPreflightCountsPDFPagesAndEnforcesLimits(t *testing.T) {
	maxPages := 2
	req := &OCRRequest{
		ReqID:     "req-1",
		DocBase64: base64.StdEncoding.EncodeToString([]byte(testOCRPDF(3))),
	}

	_, err := req.PreflightWithPolicy(&ServicePolicy{
		Limits: &ServicePolicyLimits{MaxPages: &maxPages},
	})
	if err == nil || !strings.Contains(err.Error(), "max page limit") {
		t.Fatalf("PreflightWithPolicy error = %v, want max page limit", err)
	}
}

func TestOCRPreflightAcceptsImagesAsOnePage(t *testing.T) {
	maxPages := 1
	req := &OCRRequest{
		ReqID:     "req-2",
		DocBase64: base64.StdEncoding.EncodeToString([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 1, 2}),
	}

	preflight, err := req.PreflightWithPolicy(&ServicePolicy{
		Limits: &ServicePolicyLimits{MaxPages: &maxPages, AllowedFormats: []string{"png"}},
	})
	if err != nil {
		t.Fatalf("PreflightWithPolicy returned error: %v", err)
	}
	if preflight.Format != OCRDocumentFormatPNG || preflight.PageCount != 1 {
		t.Fatalf("preflight = %+v, want png with 1 page", preflight)
	}
}

func TestOCRPreflightRejectsUnsupportedFormat(t *testing.T) {
	req := &OCRRequest{
		ReqID:     "req-3",
		DocBase64: base64.StdEncoding.EncodeToString([]byte("plain text file")),
	}

	_, err := req.PreflightWithPolicy(nil)
	if err == nil || !strings.Contains(err.Error(), "format is not supported") {
		t.Fatalf("PreflightWithPolicy error = %v, want unsupported format", err)
	}
}

func testOCRPDF(pages int) string {
	var b strings.Builder
	b.WriteString("%PDF-1.4\n")
	for i := 1; i <= pages; i++ {
		fmt.Fprintf(&b, "%d 0 obj\n<< /Type /Page /Parent 1 0 R >>\nendobj\n", i+1)
	}
	b.WriteString("1 0 obj\n<< /Type /Pages /Count ")
	fmt.Fprintf(&b, "%d", pages)
	b.WriteString(" >>\nendobj\n%%EOF\n")
	return b.String()
}
