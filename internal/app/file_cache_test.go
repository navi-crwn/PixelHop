package app

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/navi-crwn/pixelhop/internal/config"
	"github.com/navi-crwn/pixelhop/internal/storage"
)

// getFile asks for a file the way a visitor's browser does, with the headers given as name, value pairs.
func getFile(h http.Handler, path string, kv ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", path, nil)
	for i := 0; i+1 < len(kv); i += 2 {
		req.Header.Set(kv[i], kv[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// Copies of a file in browsers and CDNs must be checked before use, or a deleted picture lives on in them for
// a month. A file that is still there answers 304 without its bytes.
func TestCopiesOfFilesAreCheckedBeforeUse(t *testing.T) {
	for _, mode := range []string{"local", "s3"} {
		t.Run(mode, func(t *testing.T) {
			a, h := ssoApp(t)
			if mode == "s3" {
				fakeBucket(t, a)
			}
			u := linked(t, a, "7", "c@example.com")
			key := memberKey(t, a, u.ID)
			up := uploadFile(t, h, key, "pic.png", testPNG(300, 200))
			id := up["id"].(string)
			paths := []string{"/i/" + id + ".png", "/t/" + id + ".png", "/i/" + id + ".png?w=100", "/i/2026/08/27/" + id + "_original.png", "/i/2026/08/27/" + id + "_thumb.png"}
			etags := map[string]string{}
			for _, p := range paths {
				for i := range 2 { // a resized version is made on the first look and read from storage on the second
					rec := getFile(h, p)
					cc, tag := rec.Header().Get("Cache-Control"), rec.Header().Get("ETag")
					if rec.Code != 200 || tag == "" || !strings.Contains(cc, "no-cache") || strings.Contains(cc, "immutable") {
						t.Fatalf("%s look %d: %d Cache-Control=%q ETag=%q", p, i+1, rec.Code, cc, tag)
					}
					if etags[p] != "" && etags[p] != tag {
						t.Errorf("%s: the ETag changed: %s, %s", p, etags[p], tag)
					}
					etags[p] = tag
				}
				for _, tag := range []string{etags[p], "W/" + etags[p], `"other", ` + etags[p]} {
					rec := getFile(h, p, "If-None-Match", tag)
					if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 || !strings.Contains(rec.Header().Get("Cache-Control"), "no-cache") {
						t.Errorf("%s with If-None-Match %s: %d, %d bytes, %q", p, tag, rec.Code, rec.Body.Len(), rec.Header().Get("Cache-Control"))
					}
				}
				if rec := getFile(h, p, "If-None-Match", `"old"`); rec.Code != 200 {
					t.Errorf("%s with another ETag: %d", p, rec.Code)
				}
			}
			if etags[paths[0]] == etags[paths[2]] {
				t.Error("the original and a resized version have the same ETag")
			}
			// Parts of a file (video players): still answered, and only when the rest is of the same file.
			full := getFile(h, paths[0]).Body.String()
			if rec := getFile(h, paths[0], "Range", "bytes=0-9"); rec.Code != http.StatusPartialContent || rec.Body.String() != full[:10] {
				t.Errorf("a part: %d, %d bytes", rec.Code, rec.Body.Len())
			}
			if rec := getFile(h, paths[0], "Range", "bytes=0-9", "If-Range", etags[paths[0]]); rec.Code != http.StatusPartialContent {
				t.Errorf("a part of the same file: %d", rec.Code)
			}
			if rec := getFile(h, paths[0], "Range", "bytes=0-9", "If-Range", `"old"`); rec.Code != 200 || rec.Body.String() != full {
				t.Errorf("a part of another file: %d, %d bytes", rec.Code, rec.Body.Len())
			}

			// Whatever closes the file, the next look finds it closed, also for one who has a copy.
			ctx := t.Context()
			closed := func(what string, set func(), undo func()) {
				t.Helper()
				set()
				for _, p := range paths {
					rec := getFile(h, p, "If-None-Match", etags[p])
					if rec.Code == 200 || rec.Code == http.StatusNotModified || !strings.Contains(rec.Header().Get("Cache-Control"), "no-store") && !strings.Contains(rec.Header().Get("Cache-Control"), "no-cache") {
						t.Errorf("%s, %s: %d Cache-Control=%q", what, p, rec.Code, rec.Header().Get("Cache-Control"))
					}
				}
				undo()
				if rec := getFile(h, paths[0]); rec.Code != 200 {
					t.Errorf("%s undone: %d", what, rec.Code)
				}
			}
			sql := func(q string) func() {
				return func() {
					if _, err := a.db.ExecContext(ctx, q+" WHERE id=?", id); err != nil {
						t.Fatal(err)
					}
				}
			}
			closed("trash", sql(`UPDATE images SET hidden=1, hidden_reason='trash'`), sql(`UPDATE images SET hidden=0, hidden_reason=''`))
			closed("moderation", sql(`UPDATE images SET hidden=1, hidden_reason='moderation'`), sql(`UPDATE images SET hidden=0, hidden_reason=''`))
			closed("private", sql(`UPDATE images SET private=1`), sql(`UPDATE images SET private=0`))
			closed("password", sql(`UPDATE images SET pass_hash='x'`), sql(`UPDATE images SET pass_hash=''`))
			closed("expired", sql(`UPDATE images SET expires_at=1`), sql(`UPDATE images SET expires_at=0`))
			closed("marked adult", sql(`UPDATE images SET content_warning='adult'`), sql(`UPDATE images SET content_warning='none'`))
			sql(`DELETE FROM images`)()
			for _, p := range paths {
				if rec := getFile(h, p, "If-None-Match", etags[p]); rec.Code != http.StatusNotFound {
					t.Errorf("deleted, %s: %d", p, rec.Code)
				}
			}
		})
	}
	// The site's own files have the version in their address and stay cached for long.
	_, h := ssoApp(t)
	if cc := getFile(h, "/static/css/app.css?v=1").Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Errorf("site files: %q", cc)
	}
}

// memberKey gives a member an API key and returns it.
func memberKey(t *testing.T, a *App, userID int64) string {
	t.Helper()
	raw := "ph_" + randomToken(24)
	if err := a.db.InsertAPIKey(t.Context(), userID, "test", raw[:8], hashToken(raw)); err != nil {
		t.Fatal(err)
	}
	return raw
}

// fakeBucket makes the app store its files in an S3 server that lives in memory.
func fakeBucket(t *testing.T, a *App) {
	t.Helper()
	var mu sync.Mutex
	files := map[string][]byte{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case "PUT":
			files[r.URL.Path], _ = io.ReadAll(r.Body)
		case "DELETE":
			delete(files, r.URL.Path)
		default:
			b, ok := files[r.URL.Path]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
		}
	}))
	t.Cleanup(srv.Close)
	s3 := storage.NewS3(config.S3Config{Endpoint: srv.URL, Region: "auto", Bucket: "b", AccessKey: "k", SecretKey: "s", PathStyle: true})
	a.backends["s3"], a.store = s3, s3
}
