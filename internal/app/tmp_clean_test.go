package app

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLeftoverTemporaryFilesAreRemoved(t *testing.T) {
	a, h := ssoApp(t)
	key := memberKey(t, a, linked(t, a, "7", "c@example.com").ID)
	outside := filepath.Join(a.cfg.DataDir, "keep")
	os.MkdirAll(outside, 0o700)
	os.WriteFile(filepath.Join(outside, "chunk-1"), []byte("x"), 0o600)
	tmp := a.tmpDir()
	old := time.Now().Add(-7 * time.Hour)
	put := func(name string, at time.Time) string {
		p := filepath.Join(tmp, name)
		if strings.HasPrefix(name, "media-") {
			os.MkdirAll(p, 0o700)
			os.WriteFile(filepath.Join(p, "clean.mp4"), []byte("x"), 0o600)
		} else {
			os.WriteFile(p, []byte("x"), 0o600)
		}
		os.Chtimes(p, at, at)
		return p
	}
	there := func(p string, want bool) {
		t.Helper()
		if _, err := os.Lstat(p); (err == nil) != want {
			t.Errorf("%s there: %v, want %v", filepath.Base(p), err == nil, want)
		}
	}
	freshChunk, oldChunk := put("chunk-fresh", time.Now()), put("chunk-old", old)
	freshUp, oldUp, oldMedia, foreign := put("up-fresh", time.Now()), put("up-old", old), put("media-old", old), put("notes.txt", old)
	link := filepath.Join(tmp, "up-link")
	os.Symlink(outside, link)

	a.cleanTmp(false) // while running: by age only
	there(freshChunk, true)
	there(oldChunk, false)
	there(oldUp, false)
	there(oldMedia, false)
	there(freshUp, true)
	there(foreign, true)

	put("chunk-old2", old)
	a.cleanTmp(true) // at the start: pieces belong to nothing any more
	there(freshChunk, false)
	there(freshUp, true) // the import command may be at work
	there(foreign, true)
	there(filepath.Join(outside, "chunk-1"), true)

	// A big upload that is going on survives, and one nobody touched for six hours is told to start again.
	send := func(method, path, body string) int {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := send("POST", "/api/v1/uploads", `{"name":"v.mp4","size":100}`); code != 200 {
		t.Fatalf("start: %d", code)
	}
	var id, path string
	for k, c := range a.chunks.m {
		id, path = k, c.path
	}
	os.Chtimes(path, old, old)
	if code := send("PUT", "/api/v1/uploads/"+id+"?offset=0", "0123456789"); code != 200 {
		t.Fatalf("piece: %d", code)
	}
	a.cleanTmp(false)
	there(path, true)
	os.Chtimes(path, old, old)
	a.cleanTmp(false)
	there(path, false)
	if code := send("PUT", "/api/v1/uploads/"+id+"?offset=10", "0123456789"); code != 404 {
		t.Errorf("a piece for an upload that is gone: %d, want 404", code)
	}
}
