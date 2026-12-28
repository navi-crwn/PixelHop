package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/navi-crwn/pixelhop/internal/storage"
)

type noPut struct {
	storage.Backend
	fail bool
}

func (n *noPut) Put(ctx context.Context, key string, r io.Reader, size int64, mime string) error {
	if n.fail {
		return errors.New("storage unavailable")
	}
	return n.Backend.Put(ctx, key, r, size, mime)
}

func startChunks(t *testing.T, h http.Handler, key, name string, size int) string {
	t.Helper()
	_, r := call(t, h, "POST", "/api/v1/uploads", key, map[string]any{"name": name, "size": size})
	var d struct {
		ID string `json:"id"`
	}
	json.Unmarshal(r.Data, &d)
	if d.ID == "" {
		t.Fatalf("start: %s", r.Error)
	}
	return d.ID
}

func sendChunk(h http.Handler, key, id string, off int, b []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest("PUT", "/api/v1/uploads/"+id+"?offset="+strconv.Itoa(off), bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+key)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// reopened is the same server after a restart: a new App on the same data folder.
func reopened(t *testing.T, a *App) (*App, http.Handler) {
	t.Helper()
	b, err := New(a.cfg, a.db, a.log)
	if err != nil {
		t.Fatal(err)
	}
	return b, b.Handler()
}

func uploadsLeft(a *App) int {
	f, _ := filepath.Glob(filepath.Join(a.cfg.DataDir, "uploads", "*"))
	return len(f)
}

// An upload in pieces goes on after a restart, from the last byte that arrived.
func TestChunkedUploadGoesOnAfterARestart(t *testing.T) {
	a, h := ssoApp(t)
	_, key := member(t, a, "resume@example.com")
	_, other := member(t, a, "other@example.com")
	data := testPNG(64, 48)
	half := len(data) / 2
	id := startChunks(t, h, key, "trip.png", len(data))
	empty := startChunks(t, h, key, "later.png", len(data))
	if rec := sendChunk(h, key, id, 0, data[:half]); rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body)
	}
	// The restart came in the middle of the next piece: some of its bytes are on disk.
	f, err := os.OpenFile(filepath.Join(a.cfg.DataDir, "uploads", id), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.Write(data[half : half+3])
	f.Close()

	a, h = reopened(t, a)
	if rec := sendChunk(h, other, id, half+3, data[half+3:]); rec.Code != 404 {
		t.Errorf("somebody else's piece: %d", rec.Code)
	}
	rec := sendChunk(h, key, id, half, data[half:])
	var at struct{ Received int }
	json.Unmarshal(rec.Body.Bytes(), &at)
	if rec.Code != 409 || at.Received != half+3 {
		t.Fatalf("after the restart: %d %s", rec.Code, rec.Body)
	}
	if rec := sendChunk(h, key, id, at.Received, data[at.Received:]); rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body)
	}
	a, h = reopened(t, a) // and once more before the end
	_, r := call(t, h, "POST", "/api/v1/uploads/"+id+"/finish", key, nil)
	if !r.Success {
		t.Fatalf("finish: %s", r.Error)
	}
	var im struct{ ID, Title string }
	json.Unmarshal(r.Data, &im)
	if im.Title != "trip" {
		t.Errorf("title %q", im.Title)
	}
	if n := uploadsLeft(a); n != 2 { // the other upload's file and note
		t.Errorf("%d files left in uploads", n)
	}
	if rec := sendChunk(h, key, empty, 0, data); rec.Code != 200 {
		t.Errorf("the upload that had not begun: %d", rec.Code)
	}
}

// The file has arrived but cannot be stored now: it is not thrown away, and "try again" is only the last step.
func TestFinishCanBeTriedAgain(t *testing.T) {
	a, h := ssoApp(t)
	_, key := member(t, a, "finish@example.com")
	data := testPNG(50, 40)
	id := startChunks(t, h, key, "again.png", len(data))
	sendChunk(h, key, id, 0, data)
	broken := &noPut{Backend: a.store, fail: true}
	a.store, a.backends["local"] = broken, broken
	finish := func(h http.Handler) (int, apiResp) {
		rec, r := call(t, h, "POST", "/api/v1/uploads/"+id+"/finish", key, nil)
		return rec.Code, r
	}
	if code, r := finish(h); code != 500 || r.Success {
		t.Fatalf("storage down: %d", code)
	}
	a, h = reopened(t, a) // storage is back, and so is the server
	code, r := finish(h)
	if code != 200 {
		t.Fatalf("second try: %d %s", code, r.Error)
	}
	// The answer got lost on the way: asking again gives the same file, not a second one.
	if code, again := finish(h); code != 200 || string(again.Data) != string(r.Data) {
		t.Errorf("third try: %d %s", code, again.Data)
	}
	if n := uploadsLeft(a); n != 0 {
		t.Errorf("%d files left in uploads", n)
	}
	if n := a.chunks.open(""); n != 0 {
		t.Error(n)
	}
}

// A file that is refused is refused every time, so its pieces go at once and do not fill the ten places.
func TestRefusedUploadIsNotKept(t *testing.T) {
	a, h := ssoApp(t)
	_, key := member(t, a, "refused@example.com")
	for range 12 {
		id := startChunks(t, h, key, "note.png", 5)
		sendChunk(h, key, id, 0, []byte("hello"))
		if rec, _ := call(t, h, "POST", "/api/v1/uploads/"+id+"/finish", key, nil); rec.Code != 400 {
			t.Fatalf("finish: %d %s", rec.Code, rec.Body)
		}
	}
	if n := uploadsLeft(a); n != 0 {
		t.Errorf("%d files left in uploads", n)
	}
}

func TestOldPiecesAreCleanedAtStart(t *testing.T) {
	a, h := ssoApp(t)
	_, key := member(t, a, "old@example.com")
	fresh := startChunks(t, h, key, "fresh.png", 10)
	old := startChunks(t, h, key, "old.png", 10)
	dir := filepath.Join(a.cfg.DataDir, "uploads")
	long := time.Now().Add(-7 * time.Hour)
	os.Chtimes(filepath.Join(dir, old), long, long)
	os.WriteFile(filepath.Join(dir, "lonely"), []byte("x"), 0o600)
	os.Chtimes(filepath.Join(dir, "lonely"), long, long)
	os.WriteFile(filepath.Join(dir, "cut.json"), []byte(`{"name":`), 0o600)
	a, _ = reopened(t, a)
	if a.chunks.get(fresh) == nil || a.chunks.get(old) != nil || uploadsLeft(a) != 2 {
		t.Errorf("kept %d files; fresh %v, old %v", uploadsLeft(a), a.chunks.get(fresh) != nil, a.chunks.get(old) != nil)
	}
	// While running: what is stored keeps its answer, what got a piece lately goes on, the rest goes.
	a.chunks.done(a.chunks.get(fresh), map[string]any{"id": "x"})
	a.chunks.start("slow.png", 10, "u:1")
	quiet, _ := a.chunks.start("quiet.png", 10, "u:1")
	os.Chtimes(filepath.Join(dir, quiet), long, long)
	a.chunks.clean()
	if a.chunks.get(fresh) == nil || a.chunks.get(quiet) != nil || uploadsLeft(a) != 2 {
		t.Errorf("after cleaning: %d files", uploadsLeft(a))
	}
}
