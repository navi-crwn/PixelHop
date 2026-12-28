package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLeftoverTemporaryFilesAreRemoved(t *testing.T) {
	a, _ := ssoApp(t)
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
}
