package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type hopBan struct {
	IP      string
	Expires *string `json:"expires_at"`
}

func hopBans(t *testing.T, h http.Handler) map[string]string {
	t.Helper()
	var out struct{ Bans []hopBan }
	decode(t, hopGet(t, h, "/hop/x/ip").Data, &out)
	m := map[string]string{}
	for _, b := range out.Bans {
		m[b.IP] = "none"
		if b.Expires != nil {
			m[b.IP] = *b.Expires
		}
	}
	return m
}

// A ban may have an end: the list says when, and it stops by itself.
func TestBanWithAnEndDate(t *testing.T) {
	a, h := ssoApp(t)
	blocked := func(ip string) bool {
		req := httptest.NewRequest("POST", "/api/v1/uploads", nil)
		req.RemoteAddr = ip + ":1"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code == http.StatusForbidden
	}
	ban := func(ip string, until any) {
		t.Helper()
		hopPost(t, h, "/hop/x/ip/actions", map[string]any{"action": "ban", "reason": "spam", "params": map[string]any{"ip": ip, "expires_at": until}})
	}
	day := time.Now().UTC().AddDate(0, 0, 5)
	ban("203.0.113.1", day.Format("2006-01-02")) // what the date field of the control center sends
	ban("203.0.113.2", day.Truncate(time.Second).Format(time.RFC3339))
	ban("203.0.113.3", "")
	ban("203.0.113.4", nil)
	want := map[string]string{"203.0.113.1": day.Format("2006-01-02") + "T00:00:00Z", "203.0.113.2": day.Truncate(time.Second).Format(time.RFC3339),
		"203.0.113.3": "none", "203.0.113.4": "none"}
	got := hopBans(t, h)
	for ip, end := range want {
		if got[ip] != end {
			t.Errorf("%s ends %q, want %q", ip, got[ip], end)
		}
		if !blocked(ip) {
			t.Errorf("%s is not blocked", ip)
		}
	}
	for _, bad := range []any{"tomorrow", "2020-01-01", time.Now().UTC().Format("2006-01-02"), "2040-01-01", "2027-02-31", true} {
		rec, out := hopCall(t, h, "imperium", "POST", "/hop/x/ip/actions", map[string]any{"action": "ban", "params": map[string]any{"ip": "203.0.113.9", "expires_at": bad}})
		if rec.Code != 400 || out.Error != "bad_params" {
			t.Errorf("end %v: %d %s", bad, rec.Code, out.Error)
		}
	}
	// The end has come: the address may upload again, is not listed or counted, and the row goes.
	if _, err := a.db.Exec(`UPDATE bans SET until=? WHERE ip IN ('203.0.113.1','203.0.113.2')`, time.Now().Unix()-1); err != nil {
		t.Fatal(err)
	}
	a.invalidateBans()
	if blocked("203.0.113.1") || !blocked("203.0.113.3") {
		t.Error("a ban that is over still holds, or one without an end stopped")
	}
	if got := hopBans(t, h); len(got) != 2 || a.db.Stats(t.Context()).Bans != 2 {
		t.Errorf("listed after the end: %v", got)
	}
	a.sweep(t.Context())
	var rows int
	a.db.QueryRow(`SELECT COUNT(*) FROM bans`).Scan(&rows)
	if rows != 2 {
		t.Errorf("%d rows after the clean-up, want 2", rows)
	}
	// Banning again replaces the end, both ways.
	ban("203.0.113.3", day.Format("2006-01-02"))
	ban("203.0.113.4", nil)
	if got := hopBans(t, h); got["203.0.113.3"] == "none" || got["203.0.113.4"] != "none" {
		t.Errorf("after banning again: %v", got)
	}
}

// A visitor who hangs up while the list of bans is read must not switch the bans off for everybody.
func TestBansSurviveACutConnection(t *testing.T) {
	a, h := ssoApp(t)
	hopPost(t, h, "/hop/x/ip/actions", map[string]any{"action": "ban", "reason": "spam", "params": map[string]any{"ip": "203.0.113.1"}})
	post := func(ctx context.Context) int {
		req := httptest.NewRequest("POST", "/api/v1/uploads", nil).WithContext(ctx)
		req.RemoteAddr = "203.0.113.1:1"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	a.invalidateBans()
	post(gone)
	if code := post(t.Context()); code != http.StatusForbidden {
		t.Errorf("the banned address gets %d", code)
	}
}
