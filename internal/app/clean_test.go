package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/navi-crwn/pixelhop/internal/db"
	"github.com/navi-crwn/pixelhop/internal/storage"
)

// dirty is a picture as an older version stored it: a second one behind it, with a camera and a place of its own.
func dirty(t *testing.T, width int) (stored, clean []byte) {
	t.Helper()
	var plain bytes.Buffer
	if err := jpeg.Encode(&plain, image.NewGray(image.Rect(0, 0, width, 30)), nil); err != nil {
		t.Fatal(err)
	}
	exif := "Exif\x00\x00II*\x00\x08\x00\x00\x00\x02\x00\x0f\x01\x02\x00\x01\x00\x00\x00A\x00\x00\x00\x25\x88\x04\x00\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00"
	second := slices.Concat([]byte{0xff, 0xd8, 0xff, 0xe1, 0, byte(len(exif) + 2)}, []byte(exif), plain.Bytes()[2:])
	return slices.Concat(plain.Bytes(), second), plain.Bytes()
}

func TestCleanMedia(t *testing.T) {
	a, h := guestApp(t)
	ctx := t.Context()
	_, key := member(t, a, "clean@example.com")
	ids := upload(t, h, key, 6)
	bytesAt := func(k string) []byte {
		obj, err := a.store.Get(ctx, k, "")
		if errors.Is(err, storage.ErrNotFound) {
			return nil
		} else if err != nil {
			t.Fatal(err)
		}
		defer obj.Body.Close()
		b, _ := io.ReadAll(obj.Body)
		return b
	}
	image := func(id string) *db.Image {
		im, err := a.db.Image(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return im
	}
	clean := map[string][]byte{}
	before := map[string]*db.Image{}
	for i, id := range ids[:4] { // the fifth stays as it is, the sixth has lost its file
		old, want := dirty(t, 40+i)
		im := image(id)
		if err := a.store.Put(ctx, im.KeyFull, bytes.NewReader(old), int64(len(old)), "image/jpeg"); err != nil {
			t.Fatal(err)
		}
		a.db.Exec(`UPDATE images SET mime='image/jpeg', size=?, stripped='date' WHERE id=?`, len(old), id)
		clean[id], before[id] = want, image(id)
	}
	a.db.Exec(`UPDATE images SET key_full=(SELECT key_full FROM images WHERE id=?) WHERE id=?`, ids[0], ids[1]) // two uploads, one file
	before[ids[1]], clean[ids[1]] = image(ids[1]), clean[ids[0]]
	a.db.TrashImage(ctx, ids[2])
	a.store.Delete(ctx, image(ids[5]).KeyFull)
	address := fetch(h, "/i/"+ids[0]+".png")

	run := func(ctx context.Context, dry bool, step func()) (*cleaner, error) {
		c := &cleaner{db: a.db, tmp: t.TempDir(), backends: a.backends, grace: 50 * time.Millisecond, report: CleanReport{Kinds: map[string]int{}}}
		return c, c.run(ctx, dry, func(CleanReport) { step() })
	}
	c, err := run(ctx, true, func() {})
	if r := c.report; err != nil || r.Looked != 5 || r.Cleaned != 3 || r.Kinds["gps"] != 3 || r.Kinds["extra"] != 3 || len(r.Failed) != 1 || r.Saved <= 0 {
		t.Errorf("dry run: %v %+v", err, r)
	}
	if im := image(ids[0]); im.KeyFull != before[ids[0]].KeyFull || !bytes.Equal(bytesAt(im.KeyFull), fetch(h, "/i/"+ids[0]+".png").Body.Bytes()) || a.db.Setting(ctx, cleanDone, "-") != "-" {
		t.Error("the dry run changed something")
	}

	// Stopped before the old files could go; meanwhile one picture is deleted, and somebody uploads the shared file again.
	stop, cancel := context.WithCancel(ctx)
	_, err = run(stop, false, cancel)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("stopped: %v", err)
	}
	late := *before[ids[0]]
	late.ID = "late"
	if err := a.db.InsertImage(ctx, &late); err != nil {
		t.Fatal(err)
	}
	a.db.Exec(`DELETE FROM images WHERE id=?`, ids[3])
	if c, err = run(ctx, false, func() {}); err != nil || c.report.Cleaned > 1 { // only the late one
		t.Fatalf("second run: %v %+v", err, c.report)
	}

	for _, id := range append(ids[:3:3], "late") {
		im, was := image(id), before[id]
		if id == "late" {
			was, clean[id] = &late, clean[ids[0]]
		}
		if got := bytesAt(im.KeyFull); !bytes.Equal(got, clean[id]) || im.Size != int64(len(got)) {
			t.Errorf("%s: %d bytes in storage, %d in the list, want %d", id, len(got), im.Size, len(clean[id]))
		}
		if im.SHA256 != was.SHA256 || im.Ext != was.Ext || im.Width != was.Width || im.KeyThumb != was.KeyThumb || im.Stripped != "gps,camera,date,extra" {
			t.Errorf("%s: %+v", id, im)
		}
		if bytesAt(was.KeyFull) != nil {
			t.Errorf("%s: the old file is still there", id)
		}
	}
	if gone := before[ids[3]].KeyFull; bytesAt(gone) != nil || bytesAt(cleanKey(gone)) != nil {
		t.Error("a deleted picture left a file behind")
	}
	rec := fetch(h, "/i/"+ids[0]+".png")
	if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), clean[ids[0]]) || rec.Header().Get("ETag") == address.Header().Get("ETag") {
		t.Errorf("same address: %d, %d bytes, ETag %s (before %s)", rec.Code, rec.Body.Len(), rec.Header().Get("ETag"), address.Header().Get("ETag"))
	}
	if im := image(ids[4]); strings.Contains(im.KeyFull, "_c.") {
		t.Error("a clean picture was stored again")
	}
	if old, err := a.db.OldFiles(ctx); err != nil || len(old) != 0 {
		t.Errorf("still to be deleted: %v %v", old, err)
	}
	if c, err = run(ctx, false, func() {}); err != nil || c.report.Looked != 0 {
		t.Errorf("a third run looks at nothing again: %v %+v", err, c.report)
	}
}
