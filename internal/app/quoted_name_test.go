package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

// A quote in a file name reaches the server as %22 (browsers, curl), and the address read a-22b.
func TestQuoteInFileName(t *testing.T) {
	a, h := ssoApp(t)
	u, key := member(t, a, "quote@example.com")
	for i, tc := range []struct{ sent, slug, title string }{
		{`a%22b.png`, "a-b-", `a"b`},
		{`a\"b.png`, "a-b-", `a"b`}, // the backslash form some clients send
		{`big%0D%0Asur.png`, "big-sur-", "big sur"},
		{`100%25 wool.png`, "100-25-wool-", "100%25 wool"}, // only what the form encoding escapes is undone
		{`a-22b.png`, "a-22b-", "a-22b"},
	} {
		var body bytes.Buffer
		fmt.Fprintf(&body, "--x\r\nContent-Disposition: form-data; name=\"file\"; filename=\"%s\"\r\nContent-Type: image/png\r\n\r\n", tc.sent)
		body.Write(testPNG(50+i, 30))
		body.WriteString("\r\n--x--\r\n")
		req := httptest.NewRequest("POST", "/api/v1/upload", &body)
		req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
		req.Header.Set("Authorization", "Bearer "+key)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out struct {
			Data struct{ ID, Title string }
		}
		json.Unmarshal(rec.Body.Bytes(), &out)
		if !strings.HasPrefix(out.Data.ID, tc.slug) || out.Data.Title != tc.title {
			t.Errorf("%s: id %q title %q, want %s… and %q (%d)", tc.sent, out.Data.ID, out.Data.Title, tc.slug, tc.title, rec.Code)
		}
		if page := fetch(h, "/"+out.Data.ID).Body.String(); strings.Contains(page, `a"b`) {
			t.Errorf("%s: the quote is not escaped on the page", tc.sent)
		}
	}
	// An address given out before keeps working.
	addImage(t, a, u, "a-22b-Ab12Cd")
	if rec := fetch(h, "/a-22b-Ab12Cd"); rec.Code != 200 {
		t.Errorf("old address: %d", rec.Code)
	}
}
