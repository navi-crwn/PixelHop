package app

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/navi-crwn/pixelhop/internal/db"
)

// The album editor is split into Details, Files and Add tabs. The server shows the tab named in ?tab=,
// so the tabs work as plain links without script, and every field stays on the page for Save.
func TestAlbumEditTabs(t *testing.T) {
	a, h := ssoApp(t)
	u := linked(t, a, "tabs", "tabs@example.com")
	al := &db.Album{ID: "TabsA1", Title: "Bali", UserID: sql.NullInt64{Int64: u.ID, Valid: true}, KeepEmpty: true}
	if err := a.db.InsertAlbum(t.Context(), al); err != nil {
		t.Fatal(err)
	}
	cookie := sessionFor(t, a, u.ID)
	shown := func(body string) string {
		for _, tab := range []string{"details", "files", "add"} {
			if strings.Contains(body, `data-aepanel="`+tab+`">`) {
				return tab
			}
		}
		return ""
	}
	page := func(q string) string {
		rec := fetch(h, "/a/TabsA1/edit"+q, cookie)
		if rec.Code != 200 {
			t.Fatalf("%s: %d", q, rec.Code)
		}
		return rec.Body.String()
	}
	if got := shown(page("")); got != "add" {
		t.Fatalf("an empty album opens on %q, want the Add tab", got)
	}
	im := addImage(t, a, u, "tabs01")
	im.AlbumID = sql.NullString{String: al.ID, Valid: true}
	if err := a.db.UpdateImageMeta(t.Context(), im); err != nil {
		t.Fatal(err)
	}
	body := page("")
	if got := shown(body); got != "details" {
		t.Fatalf("an album with files opens on %q, want Details", got)
	}
	for _, want := range []string{`href="?tab=details"`, `href="?tab=files"`, `href="?tab=add#add"`, "Files in this album (1)", `id="ae-title"`, `id="ae-order"`, `id="add"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("the editor lacks %q", want)
		}
	}
	for q, want := range map[string]string{"?tab=files": "files", "?tab=add": "add", "?tab=details": "details", "?tab=nope": "details"} {
		if got := shown(page(q)); got != want {
			t.Fatalf("%s shows %q, want %q", q, got, want)
		}
	}
}
