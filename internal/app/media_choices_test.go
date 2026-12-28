package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// Videos and PDFs follow the same choices as pictures: "Show on my profile" at upload, also when the file
// arrives in pieces, and a file that was taken down cannot come back.
func TestMediaUploadFollowsTheSameChoices(t *testing.T) {
	a, h := ssoApp(t)
	_, key := member(t, a, "choices@example.com")
	big := func(data string, form url.Values) (int, string) {
		t.Helper()
		_, r := call(t, h, "POST", "/api/v1/uploads", key, map[string]any{"name": "paper.pdf", "size": len(data)})
		var up struct{ ID string }
		if json.Unmarshal(r.Data, &up); up.ID == "" {
			t.Fatalf("start: %s", r.Error)
		}
		for _, req := range []struct{ method, path, ctype, body string }{
			{"PUT", "/api/v1/uploads/" + up.ID + "?offset=0", "application/octet-stream", data},
			{"POST", "/api/v1/uploads/" + up.ID + "/finish", "application/x-www-form-urlencoded", form.Encode()},
		} {
			q := httptest.NewRequest(req.method, req.path, strings.NewReader(req.body))
			q.Header.Set("Authorization", "Bearer "+key)
			q.Header.Set("Content-Type", req.ctype)
			rec := httptest.NewRecorder()
			if h.ServeHTTP(rec, q); req.method == "POST" {
				return rec.Code, rec.Body.String()
			}
		}
		return 0, ""
	}
	if code, body := big(testPDF, url.Values{"listed": {"1"}}); code != 200 || !strings.Contains(body, `"listed":true`) {
		t.Fatalf("a PDF chosen for the profile: %d %s", code, body)
	}
	if code, body := big(testPDF+"\n", nil); code != 200 || !strings.Contains(body, `"listed":false`) {
		t.Fatalf("a PDF not chosen for the profile: %d %s", code, body)
	}

	taken := testPDF + "\n\n"
	sum := sha256.Sum256([]byte(taken))
	a.db.BlockHash(context.Background(), hex.EncodeToString(sum[:]), "test")
	if code, body := big(taken, nil); code != 400 || !strings.Contains(body, "not allowed on this server") {
		t.Fatalf("a PDF that was taken down: %d %s", code, body)
	}
}
