package app

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// "Restore all" in the trash brings back every file of that account, and nobody else's.
func TestTrashRestoreAll(t *testing.T) {
	a, h := ssoApp(t)
	u := linked(t, a, "rall", "rall@example.com")
	other := linked(t, a, "rother", "rother@example.com")
	for _, id := range []string{"rall01", "rall02", "rall03"} {
		addImage(t, a, u, id)
		a.db.TrashImage(t.Context(), id)
	}
	addImage(t, a, other, "roth01")
	a.db.TrashImage(t.Context(), "roth01")

	cookie := sessionFor(t, a, u.ID)
	page := fetch(h, "/dashboard/trash", cookie).Body.String()
	if !strings.Contains(page, `action="/dashboard/trash/restore-all"`) || !strings.Contains(page, "Restore all 3") {
		t.Fatal("the trash has no Restore all button")
	}
	if rec := post(h, "/dashboard/trash/restore-all", url.Values{}, cookie); rec.Code != http.StatusSeeOther {
		t.Fatalf("restore all: %d", rec.Code)
	}
	for _, id := range []string{"rall01", "rall02", "rall03"} {
		if a.db.Trashed(t.Context(), id) {
			t.Fatalf("%s is still in the trash", id)
		}
		if im, _ := a.db.Image(t.Context(), id); im.Hidden {
			t.Fatalf("%s is still hidden", id)
		}
	}
	if !a.db.Trashed(t.Context(), "roth01") {
		t.Fatal("restore all brought back someone else's file")
	}
	if page := fetch(h, "/dashboard/trash", cookie).Body.String(); strings.Contains(page, "restore-all") {
		t.Fatal("an empty trash still offers Restore all")
	}
}
