package app

import (
	"database/sql"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/navi-crwn/pixelhop/internal/db"
)

func googleApp(t *testing.T) (*App, http.Handler) {
	a, h := guestApp(t)
	a.cfg.GoogleID, a.cfg.GoogleKey, a.cfg.GoogleRedirect = "id", "key", "https://p.example.com/auth/google/callback"
	return a, h
}

// Somebody who signed up with another person's address must not stay in the account once its owner comes in with Google.
func TestGoogleEndsWhatAnUncheckedAddressHad(t *testing.T) {
	a, h := googleApp(t)
	ctx := t.Context()
	u, key := member(t, a, "victim@example.com")
	u.PassHash = HashPassword("stranger-knows-this")
	a.db.UpdateUser(ctx, u)
	signIn := func() (int, *http.Cookie) {
		rec := post(h, "/login", url.Values{"email": {"victim@example.com"}, "password": {"stranger-knows-this"}}, &http.Cookie{Name: "none"})
		for _, c := range rec.Result().Cookies() {
			if c.Name == sessionCookie {
				return rec.Code, c
			}
		}
		return rec.Code, nil
	}
	code, stranger := signIn()
	if code != 303 || stranger == nil {
		t.Fatalf("the stranger's own sign-in: %d", code)
	}

	fakeGoogle(t, "g-owner", "victim@example.com", true)
	rec := googleReturn(h)
	if rec.Code != 303 || rec.Header().Get("Location") != "/settings?ok=google" {
		t.Fatalf("%d %s", rec.Code, rec.Header().Get("Location"))
	}
	if got, _ := a.db.UserByGoogle(ctx, "g-owner"); got == nil || got.ID != u.ID {
		t.Fatal("the owner did not get the account")
	}
	if code, c := signIn(); code != http.StatusUnauthorized || c != nil {
		t.Errorf("the old password still works: %d", code)
	}
	if rec := fetch(h, "/settings", stranger); rec.Code == 200 {
		t.Error("the old session still works")
	}
	if rec, _ := call(t, h, "GET", "/api/v1/me", key, nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("the old API key still works: %d", rec.Code)
	}
	// The second time nothing is lost any more.
	u, _ = a.db.UserByGoogle(ctx, "g-owner")
	u.PassHash = HashPassword("the owner's own")
	a.db.UpdateUser(ctx, u)
	if rec = googleReturn(h); rec.Header().Get("Location") != "/dashboard" {
		t.Errorf("second time: %s", rec.Header().Get("Location"))
	}
	if u, _ = a.db.UserByGoogle(ctx, "g-owner"); u.PassHash == "" {
		t.Error("the owner's password was removed")
	}
}

// An address that moved to another Google account does not bring the old account with it.
func TestGoogleAddressWithANewOwner(t *testing.T) {
	a, h := googleApp(t)
	ctx := t.Context()
	first, _ := member(t, a, "desk@example.com")
	first.GoogleID = sql.NullString{String: "g-first", Valid: true}
	a.db.UpdateUser(ctx, first)

	fakeGoogle(t, "g-second", "desk@example.com", true)
	if rec := googleReturn(h); rec.Code != 303 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	second, err := a.db.UserByGoogle(ctx, "g-second")
	if err != nil || second.ID == first.ID || second.Email != "desk@example.com" {
		t.Fatalf("%v %+v", err, second)
	}
	old, err := a.db.UserByGoogle(ctx, "g-first")
	if err != nil || old.ID != first.ID || !strings.HasSuffix(old.Email, db.MovedEmail) {
		t.Fatalf("%v %+v", err, old)
	}
	fakeGoogle(t, "g-first", "first-again@example.com", true)
	googleReturn(h)
	if old, _ = a.db.UserByGoogle(ctx, "g-first"); old.Email != "first-again@example.com" {
		t.Errorf("the first person's new address: %s", old.Email)
	}
}

func TestGoogleAddressNotConfirmed(t *testing.T) {
	a, h := googleApp(t)
	member(t, a, "victim@example.com")
	n := a.db.CountUsers(t.Context())
	for _, email := range []string{"victim@example.com", "nobody-yet@example.com"} {
		fakeGoogle(t, "g-unsure", email, false)
		if rec := googleReturn(h); rec.Code != http.StatusForbidden || a.db.CountUsers(t.Context()) != n {
			t.Errorf("%s: %d", email, rec.Code)
		}
	}
}
