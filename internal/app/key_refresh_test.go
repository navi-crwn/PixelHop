package app

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Creating a key answered the POST with a page, so refreshing it made a second key. Now the form
// redirects; the new key is shown once on the page it lands on, and a refresh shows it no more.
func TestCreateKeyRefreshMakesNoSecondKey(t *testing.T) {
	a, h := ssoApp(t)
	u, c := settingsMember(t, a, "refresh@example.com")
	before, _ := a.db.APIKeys(t.Context(), u.ID)

	rec := post(h, "/settings/keys", url.Values{"name": {"Laptop"}}, c)
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/settings") {
		t.Fatalf("create key: %d → %q, want a redirect to settings", rec.Code, rec.Header().Get("Location"))
	}
	var flash *http.Cookie
	for _, k := range rec.Result().Cookies() {
		if k.Name == newKeyCookie {
			flash = k
		}
	}
	if flash == nil || !flash.HttpOnly {
		t.Fatal("the new key is not handed to the next page")
	}
	page := fetch(h, strings.Split(rec.Header().Get("Location"), "#")[0], c, flash) // a browser sends no #fragment
	body := page.Body.String()
	if !strings.Contains(body, `id="new-key"`) || !strings.Contains(body, flash.Value) {
		t.Fatal("the page after the redirect does not show the new key")
	}
	if got, in := startOf(body), panelOf(t, body, `id="new-key"`); got != in {
		t.Errorf("the page starts on tab %q but the key is in tab %q", got, in)
	}
	if page.Header().Get("Cache-Control") != "private, no-store" {
		t.Errorf("the page with the key may be cached: %q", page.Header().Get("Cache-Control"))
	}
	cleared := false
	for _, k := range page.Result().Cookies() {
		cleared = cleared || (k.Name == newKeyCookie && k.MaxAge < 0)
	}
	if !cleared {
		t.Error("the one-time key is not cleared after it was shown")
	}
	if strings.Contains(fetch(h, "/settings", c).Body.String(), `id="new-key"`) {
		t.Error("a refresh still shows a new key")
	}
	if after, _ := a.db.APIKeys(t.Context(), u.ID); len(after) != len(before)+1 {
		t.Errorf("keys: %d before, %d after, want one more", len(before), len(after))
	}

	// Another account's key in the cookie is not shown.
	_, c2 := settingsMember(t, a, "refresh2@example.com")
	if strings.Contains(fetch(h, "/settings", c2, flash).Body.String(), flash.Value) {
		t.Error("someone else's new key was shown")
	}
}
