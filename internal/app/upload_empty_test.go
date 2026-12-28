package app

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http/httptest"
	"testing"
)

// An empty file (0 bytes) was refused with "unsupported image type", which sends people looking
// for a format problem. It now says the file is empty and names it.
func TestUploadEmptyFileSaysEmpty(t *testing.T) {
	a, h := linkApp(t)
	_, key := member(t, a, "empty@example.com")
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	mw.CreateFormFile("file", "zero.jpg")
	mw.Close()
	req := httptest.NewRequest("POST", "/api/v1/upload", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+key)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var r struct {
		Success bool
		Error   string
	}
	json.Unmarshal(rec.Body.Bytes(), &r)
	if r.Success || rec.Code != 400 || r.Error != "zero.jpg is empty (0 bytes)." {
		t.Fatalf("empty upload: %d %q, want 400 %q", rec.Code, r.Error, "zero.jpg is empty (0 bytes).")
	}
}
