package app

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/navi-crwn/pixelhop/internal/db"
)

// A warning a moderator set stays until a moderator takes it off, whatever the owner tries.
func TestOwnerCannotRemoveAModeratorsWarning(t *testing.T) {
	a, h := ssoApp(t)
	ctx := t.Context()
	u := linked(t, a, "7", "c@example.com")
	owner := sessionFor(t, a, u.ID)
	key := memberKey(t, a, u.ID)
	png := testPNG(60, 40)
	id := uploadFile(t, h, key, "pic.png", png)["id"].(string)
	patch := func(path, body string, c *http.Cookie) (int, string) {
		req := httptest.NewRequest("PATCH", path, strings.NewReader(body))
		req.AddCookie(c)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	mark := func(typ, id, action string) {
		t.Helper()
		hopPost(t, h, "/hop/content/"+typ+"/"+id+"/actions", map[string]any{"action": action, "reason": "nudity"})
	}
	warning := func(id string) string {
		t.Helper()
		im, err := a.db.Image(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return im.ContentWarning
	}

	// Before: the owner's own choice.
	if code, _ := patch("/api/v1/images/"+id, `{"content_warning":"sensitive"}`, owner); code != 200 || warning(id) != "sensitive" {
		t.Fatalf("own mark: %d %s", code, warning(id))
	}
	mark("image", id, "mark_nsfw")
	if code, body := patch("/api/v1/images/"+id, `{"content_warning":"none","title":"New"}`, owner); code != 403 || !strings.Contains(body, "moderator") || warning(id) != "adult" {
		t.Errorf("owner takes the mark off: %d %s, now %s", code, body, warning(id))
	}
	// The edit form sends the mark as it was: the rest is saved.
	if code, body := patch("/api/v1/images/"+id, `{"content_warning":"adult","warning_reason":"nudity ","title":"New"}`, owner); code != 200 {
		t.Errorf("a new title: %d %s", code, body)
	}
	if im, _ := a.db.Image(ctx, id); im.Title != "New" || im.WarningReason != "nudity" {
		t.Errorf("after the edit: %q %q", im.Title, im.WarningReason)
	}
	page := fetch(h, "/"+id, owner).Body.String()
	if !strings.Contains(page, "A moderator set this warning") || !strings.Contains(page, `value="none" disabled`) {
		t.Error("the owner is not told why the mark is fixed")
	}
	// The same file again is marked too, in or out of an album.
	again := uploadFile(t, h, key, "pic.png", png)["id"].(string)
	if warning(again) != "adult" {
		t.Errorf("uploaded again: %s", warning(again))
	}

	// Albums: the mark covers what is in it, and goes along with a file that leaves.
	al := &db.Album{ID: "album12345", UserID: sql.NullInt64{Int64: u.ID, Valid: true}, KeepEmpty: true}
	a.db.InsertAlbum(ctx, al)
	var ids []string
	for i := range 3 {
		im := addImage(t, a, u, "inalbum"+string(rune('a'+i)))
		a.db.ExecContext(ctx, `UPDATE images SET album_id=? WHERE id=?`, al.ID, im.ID)
		ids = append(ids, im.ID)
	}
	mark("album", al.ID, "mark_nsfw")
	if code, _ := patch("/api/v1/albums/"+al.ID, `{"content_warning":"none"}`, owner); code != 403 {
		t.Errorf("owner takes the album's mark off: %d", code)
	}
	if code, body := patch("/api/v1/albums/"+al.ID, `{"title":"T","content_warning":"adult","remove":["`+ids[0]+`"]}`, owner); code != 200 {
		t.Errorf("album edit: %d %s", code, body)
	}
	if got, _ := a.db.Album(ctx, al.ID); got.Title != "T" || !got.WarningLocked {
		t.Errorf("album after the edit: %+v", got)
	}
	if !strings.Contains(fetch(h, "/a/"+al.ID+"/edit", owner).Body.String(), "A moderator set this warning") {
		t.Error("the album's owner is not told why the mark is fixed")
	}
	if warning(ids[0]) != "adult" {
		t.Error("a file taken out of a marked album lost the mark")
	}
	if warning(ids[1]) != "none" {
		t.Error("a file that stays needs no mark of its own")
	}
	a.db.DeleteAlbum(ctx, al.ID)
	if warning(ids[1]) != "adult" || warning(ids[2]) != "adult" {
		t.Error("files of a deleted, marked album lost the mark")
	}

	// Taken off by a moderator: the owner chooses again. An admin of this PixelHop may change it as well.
	mark("image", id, "unmark_nsfw")
	if code, _ := patch("/api/v1/images/"+id, `{"content_warning":"sensitive"}`, owner); code != 200 || warning(id) != "sensitive" {
		t.Errorf("own mark again: %d %s", code, warning(id))
	}
	mark("image", id, "mark_nsfw")
	adm := linked(t, a, "8", "d@example.com")
	adm.Role = "admin"
	a.db.UpdateUser(ctx, adm)
	if code, body := patch("/api/v1/images/"+id, `{"content_warning":"none"}`, sessionFor(t, a, adm.ID)); code != 200 || warning(id) != "none" {
		t.Errorf("an admin: %d %s %s", code, body, warning(id))
	}
}

// A file unhidden by moderation while its owner is suspended stays offline until the suspension ends.
func TestUnhideKeepsASuspendedOwnersFilesOffline(t *testing.T) {
	a, h := ssoApp(t)
	u := linked(t, a, "7", "c@example.com")
	im := addImage(t, a, u, "pic")
	hopPost(t, h, "/hop/content/image/pic/actions", map[string]any{"action": "hide", "reason": "x"})
	hopPost(t, h, "/hop/users/7/actions", map[string]any{"action": "suspend", "reason": "x"})
	hopPost(t, h, "/hop/content/image/pic/actions", map[string]any{"action": "unhide", "reason": "x"})
	if got, _ := a.db.Image(t.Context(), im.ID); !got.Hidden {
		t.Error("the file of a suspended account came back online")
	}
	hopPost(t, h, "/hop/users/7/actions", map[string]any{"action": "activate", "reason": "x"})
	if got, _ := a.db.Image(t.Context(), im.ID); got.Hidden {
		t.Error("the file stayed offline after the suspension ended")
	}
}
