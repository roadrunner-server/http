package handler

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Invalid UTF-8 in a client-supplied value fails while the payload is encoded; the client gets 400, as for any
// other request it formed wrong, not the internal error code meant for server faults.
func TestServeHTTP_InvalidUTF8_Returns400(t *testing.T) {
	var valueBody bytes.Buffer
	vw := multipart.NewWriter(&valueBody)
	if err := vw.WriteField("v", "a\xffb"); err != nil {
		t.Fatal(err)
	}
	if err := vw.Close(); err != nil {
		t.Fatal(err)
	}
	fileBody, fileType := multipartBody(t, "f", "a\xffb.txt", "x")

	tests := []struct {
		name        string
		contentType string
		body        string
		query       string
	}{
		{name: "multipart value", contentType: vw.FormDataContentType(), body: valueBody.String()},
		{name: "multipart file name", contentType: fileType, body: fileBody},
		{name: "urlencoded value", contentType: "application/x-www-form-urlencoded", body: "v=a\xffb"},
		{name: "raw byte in query", query: "q=a\xffb"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newTestHandler(t, defaultCfg(), nil)
			method := http.MethodGet
			if tt.body != "" {
				method = http.MethodPost
			}
			req := httptest.NewRequestWithContext(t.Context(), method, "/", strings.NewReader(tt.body))
			req.URL.RawQuery = tt.query
			if tt.contentType != "" {
				req.Header.Set("Content-Type", tt.contentType)
			}

			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, req)

			if rr.Code != http.StatusBadRequest {
				t.Errorf("expected 400, got %d", rr.Code)
			}
		})
	}
}
