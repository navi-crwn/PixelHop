package app

import (
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/navi-crwn/pixelhop/internal/db"
)

// Files in the trash or taken down by moderators do not count in an album's number, are no cover, and are not
// drawn as broken pictures; the API says which files are hidden.
func TestHiddenFilesInOwnersLists(t *testing.T) {
	a, h := ssoApp(t)
	ctx := t.Context()
	u := linked(t, a, "7", "c@example.com")
	c := sessionFor(t, a, u.ID)
	a.db.InsertAlbum(ctx, &db.Album{ID: "album12345", Title: "Trip", UserID: sql.NullInt64{Int64: u.ID, Valid: true}, KeepEmpty: true})
	for i, id := range []string{"first", "second", "third"} {
		addImage(t, a, u, id)
		a.db.ExecContext(ctx, `UPDATE images SET album_id='album12345', position=? WHERE id=?`, i, id)
	}
	row := func() db.AlbumRow {
		t.Helper()
		rows, err := a.db.Albums(ctx, u.ID)
		if err != nil || len(rows) != 1 {
			t.Fatal(rows, err)
		}
		return rows[0]
	}
	a.db.ExecContext(ctx, `UPDATE albums SET cover_id='second'`)
	if r := row(); r.Count != 3 || r.CoverID != "second" {
		t.Fatalf("before: %+v", r)
	}
	a.db.TrashImage(ctx, "second")
	if r := row(); r.Count != 2 || r.CoverID != "first" {
		t.Errorf("the cover is in the trash: %+v", r)
	}
	a.db.SetImageHidden(ctx, "first", true)
	if r := row(); r.CoverID != "third" {
		t.Errorf("the next one was taken down: %+v", r)
	}
	a.db.RestoreImage(ctx, "second")
	if r := row(); r.Count != 3 || r.CoverID != "second" {
		t.Errorf("restored: %+v", r)
	}

	for _, p := range []string{"/dashboard", "/dashboard?view=details", "/a/album12345/edit"} {
		body := fetch(h, p, c).Body.String()
		if strings.Contains(body, `src="/t/first`) || !strings.Contains(body, `src="/t/third`) {
			t.Errorf("%s: a taken-down file is drawn as a picture, or a good one is not", p)
		}
	}
	var out struct {
		Data struct {
			Images []struct {
				ID, HiddenReason string
				Hidden           bool
			}
		}
	}
	json.Unmarshal(withKeyReq(h, "GET", "/api/v1/images", memberKey(t, a, u.ID), nil).Body.Bytes(), &out)
	for _, im := range out.Data.Images {
		if im.Hidden != (im.ID == "first") {
			t.Errorf("API: %s hidden=%v", im.ID, im.Hidden)
		}
	}
	if len(out.Data.Images) != 3 {
		t.Errorf("API lists %d files", len(out.Data.Images))
	}
}

// Taking down an album removes all its files, also past the first 200.
func TestAlbumTakedownRemovesEveryFile(t *testing.T) {
	a, h := ssoApp(t)
	ctx := t.Context()
	u := linked(t, a, "7", "c@example.com")
	a.db.InsertAlbum(ctx, &db.Album{ID: "album12345", UserID: sql.NullInt64{Int64: u.ID, Valid: true}})
	for i := range 230 {
		addImage(t, a, u, "f"+strconv.Itoa(i))
	}
	a.db.ExecContext(ctx, `UPDATE images SET album_id='album12345'`)
	hopPost(t, h, "/hop/content/album/album12345/actions", map[string]any{"action": "delete", "reason": "x"})
	if _, n, _ := a.db.Images(ctx, db.ImageQuery{UserID: u.ID}); n != 0 {
		t.Errorf("%d files of the album are still online", n)
	}
}
