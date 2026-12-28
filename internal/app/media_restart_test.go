package app

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/navi-crwn/pixelhop/internal/db"
	"github.com/navi-crwn/pixelhop/internal/storage"
)

// slowEncoder puts stand-ins for ffprobe ("HEVC in a MOV") and ffmpeg (half a second) first in PATH.
func slowEncoder(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	probe := `{"streams":[{"codec_type":"video","codec_name":"hevc","width":100,"height":80}],"format":{"format_name":"mov","duration":"2"}}`
	os.WriteFile(filepath.Join(bin, "ffprobe"), []byte("#!/bin/sh\necho '"+probe+"'\n"), 0o755)
	os.WriteFile(filepath.Join(bin, "ffmpeg"), []byte("#!/bin/sh\nfor x; do o=$x; done\nsleep 0.5\nprintf video > \"$o\"\n"), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
}

func movie(t *testing.T, a *App, u *db.User, id string) *db.Image {
	t.Helper()
	im := &db.Image{ID: id, Title: id, Mime: "video/quicktime", Ext: "mov", Size: 100, Width: 100, Height: 80, SHA256: id,
		Backend: "local", KeyFull: id + ".mov", KeyThumb: id + "_t.jpg", UserID: sql.NullInt64{Int64: u.ID, Valid: true}}
	if err := a.db.InsertImage(t.Context(), im); err != nil {
		t.Fatal(err)
	}
	a.store.Put(t.Context(), im.KeyFull, strings.NewReader("movdata"), 7, im.Mime)
	a.db.AddMediaJob(t.Context(), id)
	return im
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 100 {
		if ok() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("still waiting: " + what)
}

// A restart in the middle of making a video smaller: the video is done after the next start. The job used to
// be crossed off, and an iPhone video stayed in a format many browsers do not play.
func TestVideoIsOptimisedAfterARestart(t *testing.T) {
	slowEncoder(t)
	a, _ := ssoApp(t)
	u := linked(t, a, "restart", "restart@example.com")
	movie(t, a, u, "clip01")
	start := func() (stop func()) {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { a.mediaWorker(ctx); close(done) }()
		return func() { cancel(); <-done }
	}
	stop := start()
	time.Sleep(200 * time.Millisecond)
	stop()
	if im, _ := a.db.Image(t.Context(), "clip01"); im.Ext != "mov" || !hasObject(a, im.KeyFull) || !a.db.MediaJobPending(t.Context(), "clip01") {
		t.Fatalf("after the stop: %s, waiting %v", im.KeyFull, a.db.MediaJobPending(t.Context(), "clip01"))
	}
	stop = start()
	defer stop()
	waitFor(t, "the video after the restart", func() bool { return !a.db.MediaJobPending(t.Context(), "clip01") })
	if im, _ := a.db.Image(t.Context(), "clip01"); im.Mime != "video/mp4" || !hasObject(a, im.KeyFull) || hasObject(a, "clip01.mov") {
		t.Fatalf("after the restart: %s", im.KeyFull)
	}
}

// A video deleted for good while its smaller copy is being made leaves nothing behind.
func TestVideoDeletedWhileItIsOptimised(t *testing.T) {
	slowEncoder(t)
	a, _ := ssoApp(t)
	u := linked(t, a, "secret", "secret@example.com")
	im := movie(t, a, u, "secret1")
	res := make(chan error)
	go func() { res <- a.optimizeVideo(context.Background(), im.ID) }()
	time.Sleep(200 * time.Millisecond)
	if err := a.removeImage(context.Background(), im); err != nil {
		t.Fatal(err)
	}
	if err := <-res; err != nil {
		t.Errorf("a deleted video is not a failure: %v", err)
	}
	if hasObject(a, "secret1.mov") || hasObject(a, "secret1_v.mp4") {
		t.Error("a deleted video is still in storage")
	}

	// The same when the server was killed after storing the copy and before the row named it.
	im = movie(t, a, u, "secret2")
	a.store.Put(t.Context(), "secret2_v.mp4", strings.NewReader("small"), 5, "video/mp4")
	if err := a.removeImage(t.Context(), im); err != nil || hasObject(a, "secret2_v.mp4") {
		t.Errorf("the copy without a row stayed in storage (%v)", err)
	}
}

type failingGet struct {
	storage.Backend
	left int
}

func (f *failingGet) Get(ctx context.Context, key, rng string) (*storage.Object, error) {
	if f.left--; f.left >= 0 {
		return nil, errors.New("storage unavailable")
	}
	return f.Backend.Get(ctx, key, rng)
}

// A failure is tried again later, but not for ever.
func TestVideoIsTriedAgainAfterAFailure(t *testing.T) {
	slowEncoder(t)
	old := mediaRetry
	mediaRetry = 50 * time.Millisecond
	defer func() { mediaRetry = old }()
	for _, x := range []struct {
		fails int
		ext   string
	}{{2, "mp4"}, {99, "mov"}} {
		a, _ := ssoApp(t)
		u := linked(t, a, "flaky", "flaky@example.com")
		movie(t, a, u, "clip02")
		plain := a.store
		a.backends["local"] = &failingGet{Backend: plain, left: x.fails}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { a.mediaWorker(ctx); close(done) }()
		waitFor(t, "the end of the job", func() bool { return !a.db.MediaJobPending(t.Context(), "clip02") })
		cancel()
		<-done
		if im, _ := a.db.Image(t.Context(), "clip02"); im.Ext != x.ext {
			t.Errorf("after %d failures: %s, want %s", x.fails, im.Ext, x.ext)
		}
	}
}
