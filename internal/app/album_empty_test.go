package app

import (
	"database/sql"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/navi-crwn/pixelhop/internal/db"
)

// An album without files is not a dead link: its owner sees an empty state
// with "Add files", a visitor sees "no files yet", and neither gets the 404
// that talks about an expired image.
func TestEmptyAlbumIsNotA404(t *testing.T) {
	a, h := ssoApp(t)
	u := linked(t, a, "empty-owner", "empty-owner@example.com")
	al := &db.Album{ID: "EmptyA1", Title: "Bali trip", UserID: sql.NullInt64{Int64: u.ID, Valid: true}}
	if err := a.db.InsertAlbum(t.Context(), al); err != nil {
		t.Fatal(err)
	}
	get := func(owner bool) (int, string) {
		req := httptest.NewRequest("GET", a.cfg.BaseURL+"/a/"+al.ID, nil)
		if owner {
			req.AddCookie(sessionFor(t, a, u.ID))
		}
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		return res.Code, res.Body.String()
	}
	code, body := get(true)
	if code != 200 || !strings.Contains(body, "No files in this album yet") || !strings.Contains(body, `href="/a/EmptyA1/edit?tab=add#add"`) {
		t.Fatalf("owner: %d, empty state or Add files link missing", code)
	}
	if strings.Contains(body, "may have expired") {
		t.Fatal("owner sees the expired-image 404 text")
	}
	code, body = get(false)
	if code != 200 || !strings.Contains(body, "This album has no files yet") || strings.Contains(body, "/edit#add") {
		t.Fatalf("guest: %d, want the read-only empty state", code)
	}
	if strings.Contains(body, "may have expired") {
		t.Fatal("guest sees the expired-image 404 text")
	}
}
