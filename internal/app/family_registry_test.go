package app

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
)

// A self-hosted family links to itself: the menus list the apps the hub's registry has, at the
// addresses it gives, and never the public *.hel.ink apps. Without a hub the family menus are left out.
func TestFamilyLinksFollowTheHub(t *testing.T) {
	prod := regexp.MustCompile(`<a [^>]*href="https://([a-z]+\.)?hel\.ink(/[^"]*)?"`) // links; the family font host is an asset, not a link

	h := newTestApp(t) // no hub
	for _, path := range []string{"/", "/about", "/tools", "/help"} {
		body := fetch(h, path).Body.String()
		if m := prod.FindString(body); m != "" {
			t.Errorf("stand-alone %s links production: %s", path, m)
		}
		if strings.Contains(body, `class="family-switcher"`) || strings.Contains(body, `id="family"`) {
			t.Errorf("stand-alone %s shows a family menu", path)
		}
	}

	// The hub answers its registry; a hidden or paused app stays out of the menus.
	var calls atomic.Int32
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/hop/apps" || r.Header.Get("X-HOP-App") != "pixelhop" || r.Header.Get("X-HOP-Signature") == "" {
			http.Error(w, "unsigned", http.StatusUnauthorized)
			return
		}
		calls.Add(1)
		w.Write([]byte(`{"ok":true,"data":[{"slug":"linkhop","url":"http://links.home.test/","status":"active"},` +
			`{"slug":"notehop","url":"http://notes.home.test","status":"active"},{"slug":"payhop","url":"http://pay.home.test","status":"paused"},` +
			`{"slug":"imperium","url":"http://admin.home.test","status":"active","hidden":true}]}`))
	}))
	defer hub.Close()
	a, sso := ssoApp(t)
	a.cfg.HelinkURL = hub.URL
	apps, err := a.fetchHubApps(t.Context())
	if err != nil || calls.Load() != 1 {
		t.Fatalf("registry fetch: %v (%d calls)", err, calls.Load())
	}
	a.setHubApps(apps)
	var got []string
	for _, m := range a.familyApps(false) {
		got = append(got, m.Slug+"="+m.URL)
	}
	if strings.Join(got, " ") != "hub="+hub.URL+" linkhop=http://links.home.test notehop=http://notes.home.test" {
		t.Fatalf("family = %v", got)
	}
	for _, path := range []string{"/", "/about", "/tools"} {
		body := fetch(sso, path).Body.String()
		if m := prod.FindString(body); m != "" {
			t.Errorf("connected %s links production: %s", path, m)
		}
	}
	if body := fetch(sso, "/").Body.String(); !strings.Contains(body, `href="http://notes.home.test"`) || strings.Contains(body, "pay.home.test") {
		t.Error("the home page does not follow the hub's registry")
	}
	if rec := fetch(sso, "/qr"); rec.Header().Get("Location") != "http://links.home.test/qr" {
		t.Errorf("/qr -> %q, want this family's LinkHop", rec.Header().Get("Location"))
	}
}
