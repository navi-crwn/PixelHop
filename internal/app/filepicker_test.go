package app

import (
	"database/sql"
	"encoding/json"
	"strings"
	"testing"

	"github.com/navi-crwn/pixelhop/internal/db"
)

// The album editor's "add files" picker and the studio's "Open from My files" page through the owner's
// files with search: /api/v1/images takes not_album (leave out this album's files) and kind.
func TestFilePickerListsTheRestOfMyFiles(t *testing.T) {
	a, h := ssoApp(t)
	u, key := member(t, a, "picker@example.com")
	ids := upload(t, h, key, 3)
	al := &db.Album{ID: "PickA1", UserID: sql.NullInt64{Int64: u.ID, Valid: true}}
	if err := a.db.InsertAlbum(t.Context(), al); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.ExecContext(t.Context(), `UPDATE images SET album_id=? WHERE id=?`, al.ID, ids[0]); err != nil {
		t.Fatal(err)
	}
	c := sessionFor(t, a, u.ID)
	list := func(q string) (n int, got []string) {
		var r struct {
			Data struct {
				Images []struct{ ID string } `json:"images"`
				Total  int                   `json:"total"`
			} `json:"data"`
		}
		if err := json.Unmarshal(fetch(h, "/api/v1/images?"+q, c).Body.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		for _, im := range r.Data.Images {
			got = append(got, im.ID)
		}
		return r.Data.Total, got
	}
	if n, got := list("not_album=PickA1&limit=24"); n != 2 || strings.Contains(strings.Join(got, " "), ids[0]) {
		t.Errorf("not_album: %d %v, want the 2 files outside the album", n, got)
	}
	if n, _ := list("kind=pdf"); n != 0 {
		t.Errorf("kind=pdf: %d files, want 0", n)
	}
	if n, _ := list("kind=image"); n != 3 {
		t.Errorf("kind=image: %d files, want 3", n)
	}
	body := fetch(h, "/a/PickA1/edit", c).Body.String()
	if !strings.Contains(body, `id="ae-picker" data-fpick data-mode="check"`) || !strings.Contains(body, `data-not-album="PickA1"`) || !strings.Contains(body, `class="fpick-q"`) {
		t.Error("the album editor has no searchable, paged picker")
	}
	if tools := fetch(h, "/tools", c).Body.String(); !strings.Contains(tools, `id="st-open-mine"`) || !strings.Contains(tools, `data-mode="link"`) {
		t.Error("the studio has no Open from My files")
	}
	if tools := fetch(h, "/tools").Body.String(); strings.Contains(tools, `id="st-open-mine"`) {
		t.Error("a guest is offered Open from My files")
	}
}

// The selection bar can move ticked files into an album you already have and open one picture in the
// studio; the Details rows get the studio action the tiles already had.
func TestSelectionBarMoveAndStudio(t *testing.T) {
	a, h := ssoApp(t)
	u, key := member(t, a, "mover@example.com")
	upload(t, h, key, 1) // one at a time: several files in one upload make an album
	upload(t, h, key, 1)
	c := sessionFor(t, a, u.ID)
	if body := fetch(h, "/dashboard", c).Body.String(); strings.Contains(body, `id="move-selected"`) || !strings.Contains(body, `id="studio-selected"`) {
		t.Error("without albums there is nothing to move to; the studio action is always there")
	}
	al := &db.Album{ID: "MoveA1", Title: "Holiday", UserID: sql.NullInt64{Int64: u.ID, Valid: true}}
	if err := a.db.InsertAlbum(t.Context(), al); err != nil {
		t.Fatal(err)
	}
	body := fetch(h, "/dashboard?view=details", c).Body.String()
	for _, want := range []string{`id="move-selected"`, `id="move-dialog"`, `name="move-to" value="MoveA1"`, `data-kind="image"`, `title="Edit in studio"`} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard lacks %s", want)
		}
	}
}
