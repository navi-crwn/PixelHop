package app

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/navi-crwn/pixelhop/internal/db"
	"github.com/navi-crwn/pixelhop/internal/storage"
)

// bigAlbum makes an album of n files that are all in storage.
func bigAlbum(t *testing.T, a *App, u *db.User, id string, n int) []*db.Image {
	t.Helper()
	al := &db.Album{ID: id, Title: "Wedding", UserID: sql.NullInt64{Int64: u.ID, Valid: true}, KeepEmpty: true}
	if err := a.db.InsertAlbum(t.Context(), al); err != nil {
		t.Fatal(err)
	}
	var out []*db.Image
	for i := range n {
		im := addImage(t, a, u, fmt.Sprintf("%s%04d", id, i))
		im.AlbumID = sql.NullString{String: id, Valid: true}
		if err := a.db.UpdateImageMeta(t.Context(), im); err != nil {
			t.Fatal(err)
		}
		if err := a.store.Put(t.Context(), im.KeyFull, strings.NewReader("jpegdata"), 8, im.Mime); err != nil {
			t.Fatal(err)
		}
		out = append(out, im)
	}
	return out
}

func readZip(t *testing.T, body []byte) map[string]string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("not a ZIP: %v", err)
	}
	out := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		if err != nil {
			t.Fatalf("%s: %v", f.Name, err)
		}
		rc.Close()
		out[f.Name] = string(b)
	}
	return out
}

// "Download all" used to stop after 200 files and to leave out files it could not read, without a word.
func TestZipsHoldEveryFileOrSayWhatIsMissing(t *testing.T) {
	a, h := ssoApp(t)
	u := linked(t, a, "zip-all", "zip-all@example.com")
	c := sessionFor(t, a, u.ID)
	ims := bigAlbum(t, a, u, "wed", 350)
	for _, i := range []int{5, 300} {
		a.store.Delete(t.Context(), ims[i].KeyFull)
	}
	check := func(what string, rec *httptest.ResponseRecorder, total int, missing ...string) {
		t.Helper()
		files := readZip(t, rec.Body.Bytes())
		note, has := files["MISSING.txt"]
		delete(files, "MISSING.txt")
		delete(files, "account.json")
		if len(files) != total {
			t.Errorf("%s: %d files in the ZIP, want %d", what, len(files), total)
		}
		if has != (len(missing) > 0) {
			t.Errorf("%s: MISSING.txt present = %v", what, has)
		}
		for _, m := range missing {
			if !strings.Contains(note, m) {
				t.Errorf("%s: MISSING.txt does not name %s:\n%s", what, m, note)
			}
		}
	}
	check("album", fetch(h, "/a/wed/download.zip", c), 348, "Pic wed0005", "https://p.example.com/wed0300")
	check("ticked files", post(h, "/dashboard/download", url.Values{"id": {"wed0001", "wed0005", "gone99", "wed0002"}}, c), 2, "Pic wed0005", "/gone99")
	check("export", post(h, "/settings/export", nil, c), 348, "Pic wed0005", "Pic wed0300")

	for _, i := range []int{5, 300} {
		a.store.Put(t.Context(), ims[i].KeyFull, strings.NewReader("jpegdata"), 8, "image/jpeg")
	}
	check("complete album", fetch(h, "/a/wed/download.zip", c), 350)

	// A video that got its smaller copy after the list was read is under its new name.
	im := ims[0]
	stale := *im
	a.store.Put(t.Context(), "new.mp4", strings.NewReader("small"), 5, "video/mp4")
	if err := a.db.ReplaceFile(t.Context(), im.ID, im.KeyFull, "new.mp4", "video/mp4", "mp4", 5, 1, 1); err != nil {
		t.Fatal(err)
	}
	a.store.Delete(t.Context(), im.KeyFull)
	body, now, err := a.openStored(t.Context(), &stale)
	if err != nil || now.Ext != "mp4" {
		t.Fatalf("replaced file: %v", err)
	}
	body.Close()
}

// breaksOff gives one file's first bytes and then an error; slow makes every file bigger than the buffers.
type breaksOff struct {
	storage.Backend
	key  string
	size int
}

func (b breaksOff) Get(ctx context.Context, key, rng string) (*storage.Object, error) {
	if key == b.key {
		return &storage.Object{Body: io.NopCloser(io.MultiReader(strings.NewReader(strings.Repeat("x", 100<<10)), failingReader{})), Size: 1 << 20}, nil
	}
	if b.size > 0 {
		return &storage.Object{Body: io.NopCloser(io.LimitReader(zeros{}, int64(b.size))), Size: int64(b.size)}, nil
	}
	return b.Backend.Get(ctx, key, rng)
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("disk error") }

type zeros struct{}

func (zeros) Read(b []byte) (int, error) { return len(b), nil }

// An error in the middle of a file must reach the browser as a failed download, not as a ZIP that just ends.
func TestZipBreaksTheConnectionOnAnErrorHalfWay(t *testing.T) {
	a, h := ssoApp(t)
	u := linked(t, a, "zip-cut", "zip-cut@example.com")
	c := sessionFor(t, a, u.ID)
	ims := bigAlbum(t, a, u, "cut", 3)
	a.backends["local"] = breaksOff{Backend: a.store, key: ims[1].KeyFull}
	srv := httptest.NewServer(h)
	defer srv.Close()
	for _, x := range []struct{ method, path, body string }{
		{"GET", "/a/cut/download.zip", ""},
		{"POST", "/dashboard/download", "id=cut0000&id=cut0001&id=cut0002"},
		{"POST", "/settings/export", ""},
	} {
		req, _ := http.NewRequest(x.method, srv.URL+x.path, strings.NewReader(x.body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(c)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("%s: %d %.200s", x.path, resp.StatusCode, b)
		}
		if err == nil {
			t.Errorf("%s: the download ended as if it were complete (%d bytes)", x.path, len(b))
		}
	}
}

// The server gives a whole answer five minutes. A big ZIP on a slow line takes longer, and must go on for as
// long as bytes are moving.
func TestZipOutlivesTheServersTimeLimit(t *testing.T) {
	a, h := ssoApp(t)
	u := linked(t, a, "zip-slow", "zip-slow@example.com")
	c := sessionFor(t, a, u.ID)
	bigAlbum(t, a, u, "slow", 4)
	a.backends["local"] = breaksOff{Backend: a.store, size: 8 << 20}
	srv := httptest.NewUnstartedServer(h)
	srv.Config.ReadTimeout, srv.Config.WriteTimeout = 500*time.Millisecond, 500*time.Millisecond
	srv.Start()
	defer srv.Close()
	req, _ := http.NewRequest("GET", srv.URL+"/a/slow/download.zip", nil)
	req.AddCookie(c)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var got bytes.Buffer
	for start := time.Now(); time.Since(start) < 1500*time.Millisecond; {
		if _, err := io.CopyN(&got, resp.Body, 1<<20); err != nil {
			t.Fatalf("cut after %v and %d bytes: %v", time.Since(start), got.Len(), err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if _, err := io.Copy(&got, resp.Body); err != nil {
		t.Fatalf("cut after %d bytes: %v", got.Len(), err)
	}
	if n := len(readZip(t, got.Bytes())); n != 4 {
		t.Fatalf("%d files", n)
	}
}
