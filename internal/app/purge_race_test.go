package app

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/navi-crwn/pixelhop/internal/db"
	"github.com/navi-crwn/pixelhop/internal/storage"
)

// duringDelete calls hook once, while the first stored file is being deleted.
type duringDelete struct {
	storage.Backend
	hook func()
}

func (d *duringDelete) Delete(ctx context.Context, key string) error {
	if f := d.hook; f != nil {
		d.hook = nil
		f()
	}
	return d.Backend.Delete(ctx, key)
}

// A file restored while the trash is being emptied (by the weekly purge, by the owner, in another tab) is
// either back with its bytes or gone. It used to come back for a moment and then lose everything.
func TestRestoredFileKeepsItsBytes(t *testing.T) {
	week := time.Now().Add(-8 * 24 * time.Hour).Unix()
	for name, remove := range map[string]func(a *App, u *db.User){
		"purge": func(a *App, u *db.User) { a.purgeTrash(t.Context()) },
		"empty the trash": func(a *App, u *db.User) {
			if rec := post(a.Handler(), "/dashboard/trash/empty", url.Values{}, sessionFor(t, a, u.ID)); rec.Code != 303 {
				t.Fatalf("empty: %d", rec.Code)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			a, h := ssoApp(t)
			u := linked(t, a, "race", "race@example.com")
			c := sessionFor(t, a, u.ID)
			for i := range 30 {
				im := addImage(t, a, u, fmt.Sprintf("race%02d", i))
				a.store.Put(t.Context(), im.KeyFull, strings.NewReader("bytes"), 5, "image/jpeg")
				a.db.ExecContext(t.Context(), `UPDATE images SET deleted_at=?, hidden=1, hidden_reason='trash' WHERE id=?`, week, im.ID)
			}
			restored := make(chan int, 1)
			slow := &duringDelete{Backend: a.store}
			slow.hook = func() {
				go func() { restored <- post(h, "/dashboard/trash/restore-all", url.Values{}, c).Code }()
				time.Sleep(200 * time.Millisecond) // the restore arrives while the first file is being deleted
			}
			a.store, a.backends["local"] = slow, slow
			remove(a, u)
			if code := <-restored; code != 303 {
				t.Fatalf("restore: %d", code)
			}
			back, _, _ := a.db.Images(t.Context(), db.ImageQuery{UserID: u.ID, Limit: 50})
			for _, im := range back {
				if !hasObject(a, im.KeyFull) {
					t.Errorf("%s was restored without its file", im.ID)
				}
			}
			// The ones deleted before the restore got its turn are gone, the rest is back.
			if len(back) == 0 || a.db.CountTrash(t.Context(), u.ID) != 0 {
				t.Errorf("%d of 30 files came back", len(back))
			}
		})
	}
}

// Work that picked a file from a list looks at it again before it deletes anything.
func TestRemovalLooksAgain(t *testing.T) {
	a, h := ssoApp(t)
	ctx := t.Context()
	u, key := member(t, a, "again@example.com")
	add := func(id string) *db.Image {
		im := addImage(t, a, u, id)
		a.store.Put(ctx, im.KeyFull, strings.NewReader("bytes"), 5, "image/jpeg")
		return im
	}
	kept := func(im *db.Image) {
		t.Helper()
		if _, err := a.db.Image(ctx, im.ID); err != nil || !hasObject(a, im.KeyFull) {
			t.Errorf("%s is gone", im.ID)
		}
	}
	now := time.Now().Unix()

	restored := add("restored")
	a.db.TrashImage(ctx, restored.ID)
	a.restoreImage(ctx, restored.ID)
	if gone, err := a.removeTrashed(ctx, restored, now); gone || err != nil {
		t.Errorf("removed a restored file: %v", err)
	}
	kept(restored)

	// Restored and thrown away again: the week starts anew.
	again := add("again")
	a.db.TrashImage(ctx, again.ID)
	if gone, _ := a.removeTrashed(ctx, again, now-trashDays*86400); gone {
		t.Error("the purge removed a file that went to the trash just now")
	}
	kept(again)

	// The expiry date was lifted (a guest's file that was claimed) after the sweep read its list.
	claimed := add("claimed")
	a.db.ExecContext(ctx, `UPDATE images SET expires_at=1 WHERE id=?`, claimed.ID)
	list, _ := a.db.ExpiredImages(ctx, 0, 10)
	a.db.ExecContext(ctx, `UPDATE images SET expires_at=0 WHERE id=?`, claimed.ID)
	if len(list) != 1 {
		t.Fatal(len(list))
	}
	if gone, _ := a.removeImageIf(ctx, list[0], a.expired); gone {
		t.Error("the sweep removed a file that no longer expires")
	}
	kept(claimed)

	// A video whose file was replaced by its smaller copy: the new file goes, not only the old name.
	video := add("video")
	a.store.Put(ctx, "video_v.mp4", strings.NewReader("small"), 5, "video/mp4")
	if err := a.db.ReplaceFile(ctx, video.ID, video.KeyFull, "video_v.mp4", "video/mp4", "mp4", 5, 1, 1); err != nil {
		t.Fatal(err)
	}
	if err := a.removeImage(ctx, video); err != nil || hasObject(a, "video_v.mp4") {
		t.Errorf("the smaller copy stayed in storage (%v)", err)
	}

	// The API: a second DELETE leaves the file in the trash and its day as it was, ?permanent=1 removes any file.
	twice := add("twice")
	for range 2 {
		if _, r := call(t, h, "DELETE", "/api/v1/images/twice", key, nil); !r.Success {
			t.Fatal(r.Error)
		}
		a.db.ExecContext(ctx, `UPDATE images SET deleted_at=1000 WHERE id='twice' AND deleted_at>0`)
	}
	kept(twice)
	if at := a.db.DeletedAt(ctx, twice.ID); at != 1000 {
		t.Errorf("a second DELETE moved the day in the trash: %d", at)
	}
	if _, r := call(t, h, "DELETE", "/api/v1/images/twice?permanent=1", key, nil); !r.Success {
		t.Fatal(r.Error)
	}
	forGood := add("forgood")
	if _, r := call(t, h, "DELETE", "/api/v1/images/forgood?permanent=1", key, nil); !r.Success {
		t.Fatal(r.Error)
	}
	for _, im := range []*db.Image{twice, forGood} {
		if _, err := a.db.Image(ctx, im.ID); err == nil || hasObject(a, im.KeyFull) {
			t.Errorf("%s is still there", im.ID)
		}
	}
}

// When the picture's files cannot all be deleted the row stays, and so must the file itself: it can still be
// restored. The thumbnail used to go last.
func TestFailedRemovalKeepsTheOriginal(t *testing.T) {
	a, _ := ssoApp(t)
	u := linked(t, a, "half", "half@example.com")
	im := addImage(t, a, u, "half1")
	a.store.Put(t.Context(), im.KeyFull, strings.NewReader("bytes"), 5, "image/jpeg")
	broken := &refuseKey{Backend: a.store, prefix: im.KeyThumb}
	a.store, a.backends["local"] = broken, broken
	if err := a.removeImage(t.Context(), im); err == nil {
		t.Fatal("no error")
	}
	if !hasObject(a, im.KeyFull) {
		t.Error("the row stayed but its file is gone")
	}
}
