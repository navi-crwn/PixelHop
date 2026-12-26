package app

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

// My files shows 24 files per page on a phone and 48 elsewhere; a size picked in the menu still wins.
func TestPhonePageSize(t *testing.T) {
	a, h := ssoApp(t)
	u := linked(t, a, "phone", "phone@example.com")
	for i := 0; i < 60; i++ {
		addImage(t, a, u, fmt.Sprintf("ph%04d", i))
	}
	get := func(path, ua, chMobile string) string {
		req := httptest.NewRequest("GET", path, nil)
		req.AddCookie(sessionFor(t, a, u.ID))
		req.Header.Set("User-Agent", ua)
		if chMobile != "" {
			req.Header.Set("Sec-CH-UA-Mobile", chMobile)
		}
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != 200 {
			t.Fatalf("%s: %d", path, res.Code)
		}
		return res.Body.String()
	}
	tiles := func(body string) int { return strings.Count(body, `class="tick" type="checkbox"`) }
	const iphone = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1"
	const desktop = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36"
	if n := tiles(get("/dashboard?view=tiles", iphone, "")); n != 24 {
		t.Fatalf("phone: %d files on the first page, want 24", n)
	}
	if n := tiles(get("/dashboard?view=tiles", desktop, "?1")); n != 24 {
		t.Fatalf("Chromium phone (Sec-CH-UA-Mobile): %d files, want 24", n)
	}
	body := get("/dashboard?view=tiles", desktop, "?0")
	if n := tiles(body); n != 48 {
		t.Fatalf("computer: %d files, want 48", n)
	}
	body = get("/dashboard?view=tiles", iphone, "")
	if !strings.Contains(body, `href="?page=2&amp;view=tiles#files"`) || strings.Contains(body, "per=24") {
		t.Fatal("phone pager links should leave the default size out of the address")
	}
	body = get("/dashboard?view=tiles&per=48", iphone, "")
	if n := tiles(body); n != 48 || !strings.Contains(body, "per=48") {
		t.Fatalf("phone with per=48: %d files, or the pager forgot the size", n)
	}
}
