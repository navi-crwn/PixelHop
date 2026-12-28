package app

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTextIsSentCompressed(t *testing.T) {
	a, h := ssoApp(t)
	u, key := member(t, a, "small@example.com")
	id := upload(t, h, key, 1)[0]
	get := func(path, accept string, c *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Accept-Encoding", accept)
		if c != nil {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	for _, path := range []string{"/static/css/app.css", "/static/js/app.js", "/static/img/logo.svg", "/sw.js", "/", "/" + id} {
		plain, small := get(path, "", nil), get(path, "br, gzip", nil)
		if plain.Code != 200 || plain.Header().Get("Content-Encoding") != "" || !strings.Contains(strings.Join(plain.Header().Values("Vary"), ","), "Accept-Encoding") {
			t.Errorf("%s: %d, plain: %v", path, plain.Code, plain.Header())
		}
		if small.Header().Get("Content-Encoding") != "gzip" || small.Header().Get("Content-Length") != "" {
			t.Errorf("%s is not compressed: %v", path, small.Header())
			continue
		}
		size := small.Body.Len()
		z, err := gzip.NewReader(small.Body)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(z)
		if err != nil || len(body) < 100 || path != "/" && path != "/"+id && string(body) != plain.Body.String() {
			t.Errorf("%s: %d bytes, %v", path, len(body), err)
		}
		if strings.HasPrefix(path, "/static/") && path != "/static/img/logo.svg" && size*3 > len(body) {
			t.Errorf("%s: %d of %d bytes", path, size, len(body))
		}
	}
	for _, x := range []struct {
		path, accept string
		c            *http.Cookie
	}{{"/i/" + id + ".png", "gzip", nil}, {"/static/css/app.css", "gzip;q=0", nil}, {"/static/css/app.css", "br", nil}, {"/settings", "gzip", signedIn(t, a, u)}, {"/healthz", "gzip", nil}} {
		if rec := get(x.path, x.accept, x.c); rec.Code != 200 || rec.Header().Get("Content-Encoding") != "" || rec.Body.Len() == 0 {
			t.Errorf("%s with %q: %d %v", x.path, x.accept, rec.Code, rec.Header())
		}
	}
}
