package app

import (
	"archive/zip"
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/navi-crwn/pixelhop/internal/db"
)

func zipNames(t *testing.T, body []byte) []string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("not a ZIP: %v", err)
	}
	var names []string
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		if len(b) == 0 {
			t.Fatalf("%s is empty in the ZIP", f.Name)
		}
		names = append(names, f.Name)
	}
	return names
}

// "Download all (ZIP)": the owner gets every file, a visitor only what anyone with the link can open, an
// album with a content warning only its owner, and an album over the size cap nobody.
func TestAlbumZip(t *testing.T) {
	a, h := ssoApp(t)
	u, key := member(t, a, "zip@example.com")
	ids := upload(t, h, key, 3)
	im, _ := a.db.Image(t.Context(), ids[0])
	albumID := im.AlbumID.String
	if _, r := call(t, h, "PATCH", "/api/v1/images/"+ids[2], key, map[string]any{"visibility": "private"}); !r.Success {
		t.Fatalf("make private: %s", r.Error)
	}
	owner := sessionFor(t, a, u.ID)
	zipURL := "/a/" + albumID + "/download.zip"

	rec := fetch(h, zipURL, owner)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/zip" || !strings.Contains(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("owner: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if n := zipNames(t, rec.Body.Bytes()); len(n) != 3 || n[0] == n[1] {
		t.Fatalf("owner ZIP holds %v, want 3 differently named files", n)
	}
	rec = fetch(h, zipURL)
	if rec.Code != 200 {
		t.Fatalf("visitor: %d", rec.Code)
	}
	if n := zipNames(t, rec.Body.Bytes()); len(n) != 2 {
		t.Fatalf("visitor ZIP holds %v, want the 2 files that are not private", n)
	}
	if page := fetch(h, "/a/"+albumID).Body.String(); !strings.Contains(page, `href="/a/`+albumID+`/download.zip"`) {
		t.Fatal("the album page has no Download all button")
	}

	al, _ := a.db.Album(t.Context(), albumID)
	a.db.SetAlbumWarning(t.Context(), al.ID, "adult", "")
	if rec := fetch(h, zipURL); rec.Code != 404 {
		t.Fatalf("visitor, album with a content warning: %d, want 404", rec.Code)
	}
	if page := fetch(h, "/a/"+albumID).Body.String(); strings.Contains(page, "download.zip") {
		t.Fatal("visitors of an album with a warning are offered the ZIP")
	}
	if rec := fetch(h, zipURL, owner); rec.Code != 200 {
		t.Fatalf("owner, album with a content warning: %d", rec.Code)
	}

	old := albumZipMax
	albumZipMax = 10
	defer func() { albumZipMax = old }()
	if rec := fetch(h, zipURL, owner); rec.Code != 413 || !strings.Contains(rec.Body.String(), "too big") {
		t.Fatalf("over the cap: %d", rec.Code)
	}
	if rec := fetch(h, "/a/nosuch1/download.zip"); rec.Code != 404 {
		t.Fatalf("unknown album: %d", rec.Code)
	}
}

func TestZipEntryNames(t *testing.T) {
	long := strings.Repeat("東京の海", 40) // 160 letters, 480 bytes
	used := map[string]bool{}
	got := []string{
		zipEntryName(&db.Image{ID: "a1", Title: "../../etc/passwd", Ext: "png"}, used),
		zipEntryName(&db.Image{ID: "a2", Title: "Beach", Ext: "jpg"}, used),
		zipEntryName(&db.Image{ID: "a3", Title: "beach", Ext: "jpg"}, used),
		zipEntryName(&db.Image{ID: "a4", OrigName: `C:\pics\cat.webp`, Ext: "webp"}, used),
		zipEntryName(&db.Image{ID: "a5", Title: "beach (2)", Ext: "jpg"}, used),
		zipEntryName(&db.Image{ID: "a6", Title: long, Ext: "jpg"}, used),
		zipEntryName(&db.Image{ID: "a7", Title: long, Ext: "jpg"}, used),
	}
	cut := string([]rune(long)[:66])
	want := []string{"_.._etc_passwd.png", "Beach.jpg", "beach (2).jpg", "cat.webp", "beach (2) (2).jpg", cut + ".jpg", cut + " (2).jpg"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("entry %d: %q, want %q", i, got[i], want[i])
		}
	}
	if n := zipName("Bali trip / 2026!", "x"); n != "Bali-trip-2026" {
		t.Fatalf("zip name %q", n)
	}
}
