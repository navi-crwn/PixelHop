package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/navi-crwn/pixelhop/internal/db"
)

// Albums of more than 200 files used to end at 200 on the page, in the editor and in the API.
func TestBigAlbumIsShownInParts(t *testing.T) {
	a, h := ssoApp(t)
	u, key := member(t, a, "big@example.com")
	c := sessionFor(t, a, u.ID)
	ims := bigAlbum(t, a, u, "big", 450)
	tiles := func(path, mark string) (int, string) {
		t.Helper()
		rec := fetch(h, path, c)
		if rec.Code != 200 {
			t.Fatalf("%s: %d", path, rec.Code)
		}
		return strings.Count(rec.Body.String(), mark), rec.Body.String()
	}
	for _, x := range []struct {
		path string
		n    int
		next string
	}{
		{"/a/big", 200, "?show=400"},
		{"/a/big?show=400", 400, "?show=450"},
		{"/a/big?show=400&from=200", 200, "?show=450"},
		{"/a/big?show=450&from=400", 50, ""},
		{"/a/big?show=99999", 450, ""},
		{"/a/big?show=-5&from=junk", 200, "?show=400"},
	} {
		n, page := tiles(x.path, "data-link ")
		if n != x.n {
			t.Errorf("%s shows %d files, want %d", x.path, n, x.n)
		}
		if x.next == "" && strings.Contains(page, "data-more ") || x.next != "" && !strings.Contains(page, `href="`+x.next+`"`) {
			t.Errorf("%s: wrong Show more link, want %q", x.path, x.next)
		}
		if !strings.Contains(page, "the 450 files") {
			t.Errorf("%s does not say the ZIP holds 450 files", x.path)
		}
	}
	n, page := tiles("/a/big/edit?tab=files", `class="order-item`)
	if n != 200 || !strings.Contains(page, "Files in this album (450)") || !strings.Contains(page, `href="?show=400&amp;tab=files"`) {
		t.Errorf("editor: %d files", n)
	}
	if n, _ := tiles("/a/big/edit?tab=files&show=400", `class="order-item`); n != 400 {
		t.Errorf("editor, second part: %d files", n)
	}

	order := func() (ids []string) {
		t.Helper()
		_, r := call(t, h, "GET", "/api/v1/albums/big", key, nil)
		var d struct {
			Images []struct {
				ID string `json:"id"`
			} `json:"images"`
		}
		json.Unmarshal(r.Data, &d)
		for _, im := range d.Images {
			ids = append(ids, im.ID)
		}
		return ids
	}
	if got := order(); len(got) != 450 || got[0] != ims[0].ID || got[449] != ims[449].ID {
		t.Fatalf("API lists %d files", len(got))
	}
	// Save from the editor with only the first part on screen, the first two swapped: the rest stays behind them.
	var ids []string
	for _, im := range ims[:200] {
		ids = append(ids, im.ID)
	}
	ids[0], ids[1] = ids[1], ids[0]
	extra := addImage(t, a, u, "extra1")
	if _, r := call(t, h, "PATCH", "/api/v1/albums/big", key, map[string]any{"order": ids, "remove": []string{}}); !r.Success {
		t.Fatal(r.Error)
	}
	got := order()
	if len(got) != 450 || got[0] != ims[1].ID || got[1] != ims[0].ID || got[199] != ims[199].ID || got[200] != ims[200].ID || got[449] != ims[449].ID {
		t.Fatalf("order after saving the first part: %v … %v", got[:3], got[198:202])
	}
	// A file that is added goes to the end, not somewhere after the 200th.
	if _, r := call(t, h, "PATCH", "/api/v1/albums/big", key, map[string]any{"add": []string{extra.ID}}); !r.Success {
		t.Fatal(r.Error)
	}
	if got := order(); len(got) != 451 || got[450] != extra.ID {
		t.Fatalf("the added file is not at the end of %d files", len(got))
	}
	if _, r := call(t, h, "PATCH", "/api/v1/albums/big", key, map[string]any{"add": make([]string, albumMaxIDs+1)}); r.Success {
		t.Error("too many ids were accepted without a word")
	}

	// The strip under a picture shows its neighbours, also past the 50th.
	if _, page := tiles("/"+ims[300].ID, "x"); !strings.Contains(page, `href="/`+ims[301].ID+`"`) || !strings.Contains(page, `href="/`+ims[299].ID+`"`) {
		t.Error("the strip of file 300 does not hold its neighbours")
	}

	// One request can make an album of more than 200 files.
	all := []string{}
	for _, im := range ims {
		all = append(all, im.ID)
	}
	if _, r := call(t, h, "POST", "/api/v1/albums", key, map[string]any{"title": "All", "ids": all}); !r.Success || strings.Count(string(r.Data), `"view_url"`) != 450 {
		t.Errorf("new album from 450 files: %.200s", r.Error)
	}
}

// The trash and the public profile say how many files there are and used to show only the first ones.
func TestTrashAndProfileAreShownInParts(t *testing.T) {
	a, h := ssoApp(t)
	u, _ := member(t, a, "parts@example.com")
	a.db.ExecContext(t.Context(), `UPDATE users SET username='parts', show_owner=1 WHERE id=?`, u.ID)
	c := sessionFor(t, a, u.ID)
	for i := range 260 {
		im := addImage(t, a, u, fmt.Sprintf("p%04d", i))
		a.db.SetImageListed(t.Context(), im.ID, true)
	}
	if n := strings.Count(fetch(h, "/u/parts").Body.String(), "/t/p0"); n != 120 {
		t.Errorf("profile: %d files, want 120", n)
	}
	if n := strings.Count(fetch(h, "/u/parts?show=260&from=240").Body.String(), "/t/p0"); n != 20 {
		t.Errorf("profile, last part: %d files, want 20", n)
	}
	a.db.ExecContext(t.Context(), `UPDATE images SET deleted_at=?, hidden=1, hidden_reason='trash'`, time.Now().Unix())
	// "Show more" in the browser tells the files it has from the new ones by data-id.
	if n := strings.Count(fetch(h, "/dashboard/trash", c).Body.String(), `class="album-card" data-id="p0`); n != 200 {
		t.Errorf("trash: %d files, want 200", n)
	}
	if n := strings.Count(fetch(h, "/dashboard/trash?show=400", c).Body.String(), `class="album-card" data-id="p0`); n != 260 {
		t.Errorf("trash, all: %d files, want 260", n)
	}
	if rec := post(h, "/dashboard/trash/empty", nil, c); rec.Code != 303 {
		t.Fatal(rec.Code)
	}
	if n := a.db.CountTrash(t.Context(), u.ID); n != 0 {
		t.Errorf("%d files left after emptying the trash", n)
	}
}

// Taking an album down removes all of it. The files past the first 200 used to stay online.
func TestAlbumTakedownRemovesEveryFile(t *testing.T) {
	a, h := ssoApp(t)
	u := linked(t, a, "takedown-big", "takedown-big@example.com")
	bigAlbum(t, a, u, "bad", 230)
	_, out := hopCall(t, h, "imperium", "GET", "/hop/content/album/bad", nil)
	if s := string(out.Data); !strings.Contains(s, `"size":23000`) {
		t.Errorf("the album's size counts only part of it: %.300s", s)
	}
	hopPost(t, h, "/hop/content/album/bad/actions", map[string]any{"action": "delete", "reason": "x"})
	if _, left, _ := a.db.Images(t.Context(), db.ImageQuery{UserID: u.ID, Limit: 1}); left != 0 {
		t.Errorf("%d files stayed online", left)
	}
}
