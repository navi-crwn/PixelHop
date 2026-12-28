package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/navi-crwn/pixelhop/internal/db"
)

func cookieNamed(cs []*http.Cookie, name string) *http.Cookie {
	for _, c := range cs {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// Adding a webhook answered the POST with a page, so refreshing it added a second one. The form now
// redirects and the secret is shown once on the page it lands on.
func TestCreateWebhookRefreshAddsNoSecondWebhook(t *testing.T) {
	a, h := ssoApp(t)
	u, c := settingsMember(t, a, "hookrefresh@example.com")

	rec := post(h, "/settings/webhooks", url.Values{"url": {"https://hooks.example.com/a"}}, c)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/settings#webhooks" {
		t.Fatalf("add webhook: %d → %q, want 303 → /settings#webhooks", rec.Code, rec.Header().Get("Location"))
	}
	flash := cookieNamed(rec.Result().Cookies(), newHookCookie)
	if flash == nil || !flash.HttpOnly || flash.Path != "/settings" {
		t.Fatalf("the secret is not handed to the next page: %+v", flash)
	}
	page := fetch(h, "/settings", c, flash)
	body := page.Body.String()
	if !strings.Contains(body, `id="wh-secret"`) || !strings.Contains(body, flash.Value) {
		t.Fatal("the page after the redirect does not show the secret")
	}
	if got, in := startOf(body), panelOf(t, body, `id="wh-secret"`); got != in {
		t.Errorf("the page starts on tab %q but the secret is in tab %q", got, in)
	}
	if page.Header().Get("Cache-Control") != "private, no-store" {
		t.Errorf("the page with the secret may be cached: %q", page.Header().Get("Cache-Control"))
	}
	if x := cookieNamed(page.Result().Cookies(), newHookCookie); x == nil || x.MaxAge >= 0 {
		t.Error("the one-time secret is not cleared after it was shown")
	}
	if strings.Contains(fetch(h, "/settings", c).Body.String(), `id="wh-secret"`) {
		t.Error("a refresh still shows the secret")
	}
	if hooks, _ := a.db.Webhooks(t.Context(), u.ID); len(hooks) != 1 {
		t.Errorf("%d webhooks, want 1", len(hooks))
	}
	// Another account's secret in the cookie is not shown.
	_, c2 := settingsMember(t, a, "hookrefresh2@example.com")
	if strings.Contains(fetch(h, "/settings", c2, flash).Body.String(), flash.Value) {
		t.Error("someone else's webhook secret was shown")
	}
}

func TestWebhookLimitHoldsForFormsSentTogether(t *testing.T) {
	a, h := ssoApp(t)
	u, c := settingsMember(t, a, "hooklimit@example.com")
	var wg sync.WaitGroup
	for i := range 2 * maxWebhooks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			post(h, "/settings/webhooks", url.Values{"url": {fmt.Sprintf("https://hooks.example.com/%d", i)}}, c)
		}()
	}
	wg.Wait()
	hooks, _ := a.db.Webhooks(t.Context(), u.ID)
	if len(hooks) != 10 {
		t.Fatalf("%d webhooks, want 10", len(hooks))
	}
	rec := post(h, "/settings/webhooks?lang=id", url.Values{"url": {"https://hooks.example.com/more"}}, c)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "hingga 10 webhook") {
		t.Errorf("the 11th webhook: %d", rec.Code)
	}

	// Someone who had more (never possible before, but an import or a merge may) keeps them all, and
	// can add again once below the limit.
	extra := &db.Webhook{UserID: u.ID, URL: "https://hooks.example.com/old", Secret: "whsec_old", Events: "image.uploaded"}
	if err := a.db.InsertWebhook(t.Context(), extra); err != nil {
		t.Fatal(err)
	}
	page := fetch(h, "/settings", c).Body.String()
	if n := strings.Count(page, `action="/settings/webhooks/`); n != 12 { // 11 delete forms and the test form
		t.Errorf("%d webhook forms, want 11 delete forms and the test form", n)
	}
	for _, x := range []int64{extra.ID, hooks[0].ID} {
		post(h, "/settings/webhooks/"+strconv.FormatInt(x, 10)+"/delete", url.Values{}, c)
	}
	if rec := post(h, "/settings/webhooks", url.Values{"url": {"https://hooks.example.com/again"}}, c); rec.Code != http.StatusSeeOther {
		t.Errorf("adding below the limit: %d", rec.Code)
	}
}

// Deleting a webhook twice and sending a test redirect as well, so a refresh repeats nothing; many
// test pings in a row are refused.
func TestWebhookDeleteAndTestRedirect(t *testing.T) {
	a, h := ssoApp(t)
	u, c := settingsMember(t, a, "hookforms@example.com")
	hook := &db.Webhook{UserID: u.ID, URL: "https://127.0.0.1/none", Secret: "whsec_x", Events: "image.deleted"} // hears no test, so nothing is sent
	if err := a.db.InsertWebhook(t.Context(), hook); err != nil {
		t.Fatal(err)
	}
	for i := range hookTestsPerMin + 1 {
		rec := post(h, "/settings/webhooks/test", url.Values{}, c)
		if want := http.StatusSeeOther; i < hookTestsPerMin && rec.Code != want {
			t.Fatalf("test ping %d: %d, want %d", i+1, rec.Code, want)
		}
		if i == hookTestsPerMin && (rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" || startOf(rec.Body.String()) != "api") {
			t.Errorf("test ping %d: %d, want 429 on the API tab", i+1, rec.Code)
		}
	}
	del := "/settings/webhooks/" + strconv.FormatInt(hook.ID, 10) + "/delete"
	for range 2 {
		if rec := post(h, del, url.Values{}, c); rec.Code != http.StatusSeeOther {
			t.Errorf("delete: %d, want 303 both times", rec.Code)
		}
	}
}
