package app

import (
	"net/http"
	"testing"
	"time"

	"github.com/navi-crwn/pixelhop/internal/db"
)

// sendEvent delivers a hub event; at "" leaves the time out, like an older hub.
func sendEvent(t *testing.T, h http.Handler, id, typ, at string, data map[string]any) (code int, handled, duplicate bool) {
	t.Helper()
	body := map[string]any{"id": id, "type": typ, "data": data}
	if at != "" {
		body["at"] = at
	}
	rec, out := hopCall(t, h, "helink", "POST", "/hop/events", body)
	var d struct{ Handled, Duplicate bool }
	if len(out.Data) > 0 {
		decode(t, out.Data, &d)
	}
	return rec.Code, d.Handled, d.Duplicate
}

func hiddenNow(t *testing.T, a *App, sub, image string) (status string, hidden bool) {
	t.Helper()
	u, err := a.db.UserByHelink(t.Context(), sub)
	if err != nil {
		t.Fatal(err)
	}
	im, err := a.db.Image(t.Context(), image)
	if err != nil {
		t.Fatal(err)
	}
	return u.Status, im.Hidden
}

// A retry can arrive hours late: an older message never undoes a newer one, whichever comes first.
func TestOlderEventsChangeNothing(t *testing.T) {
	a, h := ssoApp(t)
	addImage(t, a, linked(t, a, "6", "b@example.com"), "pic")
	const t1, t2, t3 = "2026-12-28T12:00:00+00:00", "2026-12-28T12:10:00+00:00", "2026-12-28T12:20:00+00:00"
	want := func(what, status string, hidden bool) {
		t.Helper()
		if s, hid := hiddenNow(t, a, "6", "pic"); s != status || hid != hidden {
			t.Errorf("%s: %s hidden=%v, want %s hidden=%v", what, s, hid, status, hidden)
		}
	}
	status := func(id, at, s string) (int, bool, bool) {
		return sendEvent(t, h, id, "account.status", at, map[string]any{"sub": "6", "status": s})
	}
	status("s2", t2, "active")
	if code, handled, _ := status("s1", t1, "suspended"); code != 200 || handled {
		t.Errorf("an older suspend: %d handled=%v, want 200 and nothing done", code, handled)
	}
	want("active, then an older suspend", "active", false)
	status("s3", t3, "suspended")
	want("a newer suspend", "suspended", true)
	status("s2b", t2, "active")
	want("then an older activate", "suspended", true)
	// A profile that says "active", older or newer, does not lift it; its other fields count.
	sendEvent(t, h, "p3", "profile.updated", t3, map[string]any{"sub": "6", "status": "active", "name": "New name", "roles": []string{}})
	want("a profile with status active", "suspended", true)
	sendEvent(t, h, "p1", "profile.updated", t1, map[string]any{"sub": "6", "name": "Old name", "roles": []string{"admin"}})
	if u, _ := a.db.UserByHelink(t.Context(), "6"); u.Name != "New name" || u.Role != "user" {
		t.Errorf("an older profile was applied: %q %s", u.Name, u.Role)
	}
	// An older hub sends no time: applied, as before.
	status("s4", "", "active")
	want("no time given", "active", false)
	status("s5", t2, "suspended")
	want("and the last known time still counts", "active", false)
}

// Signing in repairs an "active" that never arrived; it never lifts what was decided here, or later.
func TestSignInRepairsTheHubsStatusOnly(t *testing.T) {
	a, h := ssoApp(t)
	u := linked(t, a, "6", "b@example.com")
	addImage(t, a, u, "pic")
	signIn := func() int {
		c, state := start(t, h)
		tk := ticketFor(state)
		tk.Sub, tk.Email, tk.Status, tk.V, tk.Roles = "6", "b@example.com", "active", 2, []string{}
		return callback(h, c, signTicket(tk, testSecret)).Code
	}
	ago := func(d time.Duration) string { return time.Now().Add(-d).UTC().Format(time.RFC3339) }

	sendEvent(t, h, "s1", "account.status", ago(time.Hour), map[string]any{"sub": "6", "status": "suspended"})
	if code := signIn(); code != http.StatusSeeOther {
		t.Errorf("sign-in after a missed activate: %d, want 303", code)
	}
	if s, hidden := hiddenNow(t, a, "6", "pic"); s != "active" || hidden {
		t.Errorf("after signing in: %s hidden=%v", s, hidden)
	}
	// A retried suspend from before the ticket does not lock them out again.
	sendEvent(t, h, "s0", "account.status", ago(2*time.Hour), map[string]any{"sub": "6", "status": "suspended"})
	if s, _ := hiddenNow(t, a, "6", "pic"); s != "active" {
		t.Errorf("a suspend older than the sign-in: %s", s)
	}
	// Suspended after the ticket was written: the ticket is the older of the two.
	sendEvent(t, h, "s2", "account.status", ago(-time.Minute), map[string]any{"sub": "6", "status": "suspended"})
	if code := signIn(); code != http.StatusForbidden {
		t.Errorf("sign-in with a ticket older than the suspension: %d, want 403", code)
	}
	sendEvent(t, h, "s3", "account.status", ago(-2*time.Minute), map[string]any{"sub": "6", "status": "active"})

	// Suspended in PixelHop itself: only PixelHop lifts it.
	hopPost(t, h, "/hop/users/6/actions", map[string]any{"action": "suspend", "reason": "spam"})
	sendEvent(t, h, "s4", "account.status", ago(-3*time.Minute), map[string]any{"sub": "6", "status": "active"})
	sendEvent(t, h, "p4", "profile.updated", ago(-3*time.Minute), map[string]any{"sub": "6", "status": "active", "bio": "x"})
	if code := signIn(); code != http.StatusForbidden {
		t.Errorf("sign-in while suspended here: %d, want 403", code)
	}
	if s, hidden := hiddenNow(t, a, "6", "pic"); s != "suspended" || !hidden {
		t.Errorf("a suspension made here was lifted by the hub: %s hidden=%v", s, hidden)
	}
	// The hub suspends as well; lifting the one here leaves the hub's.
	sendEvent(t, h, "s5", "account.status", ago(-4*time.Minute), map[string]any{"sub": "6", "status": "suspended"})
	var row struct {
		Status     string
		StatusHere string `json:"status_here"`
		StatusHub  string `json:"status_hub"`
	}
	decode(t, hopPost(t, h, "/hop/users/6/actions", map[string]any{"action": "activate"}).Data, &row)
	if row.Status != "suspended" || row.StatusHere != "active" || row.StatusHub != "suspended" {
		t.Errorf("activated here only: %+v", row)
	}
	sendEvent(t, h, "s6", "account.status", ago(-5*time.Minute), map[string]any{"sub": "6", "status": "active"})
	if s, hidden := hiddenNow(t, a, "6", "pic"); s != "active" || hidden {
		t.Errorf("both lifted: %s hidden=%v", s, hidden)
	}
}

// Accounts suspended by an earlier version have no record of who did it; the audit trail tells.
func TestSuspensionsFromBeforeKeepTheirOrigin(t *testing.T) {
	a, h := ssoApp(t)
	for sub, audits := range map[string][][2]string{
		"21": {{"event.account.status", `{"status":"suspended"}`}, {"event.profile.updated", `{"status":"suspended"}`}}, // by the hub
		"22": {{"event.account.status", `{"status":"active"}`}, {"user.suspend", `{}`}, {"event.profile.updated", `{"status":"suspended"}`}},
		"23": nil, // nobody knows
		"24": {{"user.lock", `{}`}, {"user.activate", `{}`}, {"event.account.status", `{"status":"suspended"}`}},
	} {
		u := linked(t, a, sub, "u"+sub+"@example.com")
		u.Status = "suspended"
		a.db.UpdateUser(t.Context(), u)
		for _, x := range audits {
			a.db.InsertAudit(t.Context(), &db.AuditEntry{Actor: "x", App: "x", Action: x[0], Target: sub, Detail: []byte(x[1])})
		}
	}
	for sub, want := range map[string]string{"21": "active", "22": "suspended", "23": "suspended", "24": "active"} {
		sendEvent(t, h, "a"+sub, "account.status", "2026-12-28T12:00:00Z", map[string]any{"sub": sub, "status": "active"})
		if u, _ := a.db.UserByHelink(t.Context(), sub); u.Status != want {
			t.Errorf("account %s after the hub's activate: %s, want %s", sub, u.Status, want)
		}
	}
}

// A database error is not "handled before": the hub must try again, and then it works.
func TestEventsSurviveADatabaseError(t *testing.T) {
	a, h := ssoApp(t)
	break1 := func(table string) func() {
		t.Helper()
		if _, err := a.db.Exec("ALTER TABLE " + table + " RENAME TO broken_x"); err != nil {
			t.Fatal(err)
		}
		return func() {
			if _, err := a.db.Exec("ALTER TABLE broken_x RENAME TO " + table); err != nil {
				t.Fatal(err)
			}
		}
	}
	for i, tc := range []struct {
		typ, table string
		data       map[string]any
	}{
		{"account.deleted", "hop_events_seen", map[string]any{}},
		{"account.status", "hop_events_seen", map[string]any{"status": "suspended"}},
		{"account.status", "account_state", map[string]any{"status": "suspended"}},
		{"session.revoked", "sessions", map[string]any{}},
		{"profile.updated", "account_state", map[string]any{"name": "Changed"}},
	} {
		sub := string(rune('A' + i))
		u := linked(t, a, sub, sub+"@example.com")
		cookie := sessionFor(t, a, u.ID)
		tc.data["sub"] = sub
		mend := break1(tc.table)
		if code, _, dup := sendEvent(t, h, "ev"+sub, tc.typ, "", tc.data); code < 500 || dup {
			t.Errorf("%s with %s broken: %d duplicate=%v, want 5xx", tc.typ, tc.table, code, dup)
		}
		mend()
		if code, handled, _ := sendEvent(t, h, "ev"+sub, tc.typ, "", tc.data); code != 200 || !handled {
			t.Errorf("%s again: %d handled=%v", tc.typ, code, handled)
		}
		if code, handled, dup := sendEvent(t, h, "ev"+sub, tc.typ, "", tc.data); code != 200 || handled || !dup {
			t.Errorf("%s a third time: %d handled=%v duplicate=%v", tc.typ, code, handled, dup)
		}
		got, err := a.db.UserByHelink(t.Context(), sub)
		switch tc.typ {
		case "account.deleted":
			if err == nil {
				t.Error("the account is still there")
			}
		case "account.status":
			if got.Status != "suspended" {
				t.Errorf("status %s", got.Status)
			}
		case "session.revoked":
			if fetch(h, "/dashboard", cookie).Code == 200 {
				t.Error("the session is still there")
			}
		case "profile.updated":
			if got.Name != "Changed" {
				t.Errorf("name %s", got.Name)
			}
		}
	}
}
