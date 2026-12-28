package app

import (
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/navi-crwn/pixelhop/internal/db"
)

// A HOP ID account makes its keys at HOP ID; the ones it made here before stay, work and can be deleted.
func TestHopIDAccountsMakeTheirKeysAtHopID(t *testing.T) {
	a, h := ssoApp(t)
	u := linked(t, a, "7", "c@example.com")
	c := sessionFor(t, a, u.ID)
	raw := memberKey(t, a, u.ID)

	body := fetch(h, "/settings", c).Body.String()
	if !strings.Contains(body, `href="`+a.cfg.HelinkURL+`/settings?scopes=pixel:upload#api"`) || strings.Contains(body, `action="/settings/keys"`) {
		t.Error("the page has no button to HOP ID, or still the form for a key of its own")
	}
	if !strings.Contains(body, raw[:8]) || !strings.Contains(body, "/delete") {
		t.Error("the old key is not listed")
	}
	// The form of a page opened before the update.
	rec := post(h, "/settings/keys", url.Values{"name": {"x"}}, c)
	if keys, _ := a.db.APIKeys(t.Context(), u.ID); len(keys) != 1 || !strings.Contains(rec.Body.String(), "made at HOP ID") {
		t.Errorf("%d keys after the old form, answer %d", len(keys), rec.Code)
	}
	if rec := withKeyReq(h, "GET", "/api/v1/me", raw, nil); rec.Code != 200 {
		t.Errorf("the old key: %d", rec.Code)
	}
	keys, _ := a.db.APIKeys(t.Context(), u.ID)
	post(h, "/settings/keys/"+strconv.FormatInt(keys[0].ID, 10)+"/delete", url.Values{}, c)
	if rec := withKeyReq(h, "GET", "/api/v1/me", raw, nil); rec.Code != 401 {
		t.Errorf("the old key after deleting it: %d", rec.Code)
	}

	// The getting-started step is done once a HOP ID key was used here.
	if d := fetch(h, "/dashboard", c).Body.String(); strings.Count(d, "Create an API key for ShareX") == 0 {
		t.Fatal("no getting-started step")
	}
	before := fetch(h, "/dashboard", c).Body.String()
	a.db.MarkHubKeyUsed(t.Context(), u.ID)
	if after := fetch(h, "/dashboard", c).Body.String(); after == before {
		t.Error("the step about a key is still open after using one")
	}
}

// Ten forms sent at once make no more keys than the limit; whoever has more keeps them.
func TestAccountsHoldAtMostTheLimitOfKeys(t *testing.T) {
	a, h := ssoApp(t)
	u := &db.User{Email: "local@example.com", QuotaBytes: 1 << 20}
	a.db.InsertUser(t.Context(), u)
	c := sessionFor(t, a, u.ID)
	if a.cfg.APIMaxKeys != 10 {
		t.Fatalf("limit %d", a.cfg.APIMaxKeys)
	}
	for range 8 {
		post(h, "/settings/keys", url.Values{}, c)
	}
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() { post(h, "/settings/keys", url.Values{}, c) })
	}
	wg.Wait()
	if n := a.db.CountAPIKeys(t.Context(), u.ID); n != 10 {
		t.Errorf("%d keys, want 10", n)
	}
	if body := post(h, "/settings/keys", url.Values{}, c).Body.String(); !strings.Contains(body, "up to 10 API keys") {
		t.Error("the refusal does not say the limit")
	}
	var last string
	for range 5 { // made when the limit was 20
		last = memberKey(t, a, u.ID)
	}
	if rec := withKeyReq(h, "GET", "/api/v1/me", last, nil); rec.Code != 200 {
		t.Errorf("a key above the limit: %d", rec.Code)
	}
}

// The API page takes its numbers from the settings, and describes the keys this server really has.
func TestDocsStateTheLimitsInForce(t *testing.T) {
	a, h := ssoApp(t)
	a.cfg.APIPerMinute, a.cfg.APIPerHour, a.cfg.APIWritesPerMinute, a.cfg.APIWritesPerHour, a.cfg.APIMaxKeys = 61, 602, 33, 0, 7
	body := fetch(h, "/docs").Body.String()
	for _, want := range []string{"<td>61</td><td>602</td>", "<td>33</td><td>no limit</td>", "can have 7 keys", "RateLimit-Remaining", "hlk_", "pixel:upload"} {
		if !strings.Contains(body, want) {
			t.Errorf("/docs does not say %q", want)
		}
	}
	a.cfg.HelinkURL, a.cfg.HelinkSecret = "", ""
	if body := fetch(h, "/docs").Body.String(); strings.Contains(body, "HOP ID") || !strings.Contains(body, "starts with <code>ph_</code>") {
		t.Error("a site without HOP ID is told about its keys")
	}
}
