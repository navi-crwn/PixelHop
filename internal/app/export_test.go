package app

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/navi-crwn/pixelhop/internal/db"
)

// The export has everything the owner wrote about a file and an album.
func TestExportHasTheDetails(t *testing.T) {
	a, h := ssoApp(t)
	ctx := context.Background()
	u, key := member(t, a, "export@example.com")
	id := upload(t, h, key, 1)[0]
	req := httptest.NewRequest("POST", "/api/v1/albums", strings.NewReader(`{"title":"Trip","ids":["`+id+`"],"description":"By the sea","admin_note":"ticket 12","content_warning":"sensitive","warning_reason":"blood"}`))
	req.Header.Set("Authorization", "Bearer "+key)
	rec := httptest.NewRecorder()
	if h.ServeHTTP(rec, req); rec.Code != http.StatusCreated && rec.Code != 200 {
		t.Fatalf("album: %d %s", rec.Code, rec.Body)
	}
	albums, err := a.db.Albums(ctx, u.ID)
	if err != nil || len(albums) != 1 {
		t.Fatal(albums, err)
	}
	al, _ := a.db.Album(ctx, albums[0].ID)
	al.Description, al.AdminNote, al.ContentWarning, al.WarningReason, al.CoverID = "By the sea", "ticket 12", "sensitive", "blood", id
	if err := a.db.UpdateAlbum(ctx, al); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(48 * time.Hour).Unix()
	if _, err := a.db.Exec(`UPDATE images SET expires_at=?, listed=1, content_warning='adult', warning_reason='18+' WHERE id=?`, until, id); err != nil {
		t.Fatal(err)
	}
	if err := a.db.SetImageTags(ctx, id, []string{"beach", "sunset"}); err != nil {
		t.Fatal(err)
	}

	out := post(h, "/settings/export", url.Values{}, signedIn(t, a, u))
	zr, err := zip.NewReader(bytes.NewReader(out.Body.Bytes()), int64(out.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	f, err := zr.Open("account.json")
	if err != nil {
		t.Fatal(err)
	}
	var got struct{ Files, Albums []map[string]any }
	if err := json.NewDecoder(f).Decode(&got); err != nil || len(got.Files) != 1 || len(got.Albums) != 1 {
		t.Fatal(got, err)
	}
	for k, want := range map[string]string{"tags": `["beach","sunset"]`, "content_warning": `"adult"`, "content_warning_reason": `"18+"`, "on_profile": "true",
		"expires": `"` + time.Unix(until, 0).UTC().Format(time.RFC3339) + `"`} {
		if b, _ := json.Marshal(got.Files[0][k]); string(b) != want {
			t.Errorf("file, %s: %s, want %s", k, b, want)
		}
	}
	for k, want := range map[string]string{"title": "Trip", "description": "By the sea", "note": "ticket 12", "content_warning": "sensitive", "content_warning_reason": "blood", "cover": id} {
		if got.Albums[0][k] != want {
			t.Errorf("album, %s: %v, want %s", k, got.Albums[0][k], want)
		}
	}
}

// A guest's delete link works until the file is gone, so the log must not have it.
func TestDeleteLinkIsNotInTheLog(t *testing.T) {
	a, _ := ssoApp(t)
	var log bytes.Buffer
	a.log = slog.New(slog.NewTextHandler(&log, nil))
	h := a.Handler()
	for _, method := range []string{"GET", "POST"} {
		fetchMethod(h, method, "/delete/abc123/secretsecretsecret")
	}
	if s := log.String(); strings.Contains(s, "secretsecret") || strings.Count(s, "/delete/abc123/") != 2 {
		t.Fatalf("log: %s", s)
	}
	a.log = slog.New(slog.NewTextHandler(io.Discard, nil))
}

func fetchMethod(h http.Handler, method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

// ShareX gets the link of the file; a link to delete it does not exist for files of an account.
func TestShareXConfigAsksForWhatIsThere(t *testing.T) {
	a, h := ssoApp(t)
	u, key := member(t, a, "sharex@example.com")
	cfg := map[string]any{}
	path := "/settings/sharex/ph_"
	if err := json.Unmarshal(fetch(h, path, signedIn(t, a, u)).Body.Bytes(), &cfg); err != nil {
		t.Fatal(err)
	}
	id := upload(t, h, key, 1)[0]
	im, _ := a.db.Image(context.Background(), id)
	answer := a.imageJSON(im)
	for k, v := range cfg {
		if name, ok := strings.CutPrefix(strings.TrimSuffix(asString(v), "}"), "{json:data."); ok && answer[name] == nil {
			t.Errorf("%s asks for %q, which an upload does not answer", k, name)
		}
	}
}

func asString(v any) string { s, _ := v.(string); return s }

// Two pages of the album editor: the second does not write over what the first one saved without asking.
func TestAlbumEditorNoticesOtherChanges(t *testing.T) {
	a, h := ssoApp(t)
	ctx := context.Background()
	u, key := member(t, a, "tabs@example.com")
	ids := upload(t, h, key, 2)
	if err := a.db.InsertAlbum(ctx, &db.Album{ID: "tabs123", UserID: sql.NullInt64{Int64: u.ID, Valid: true}, Title: "Old"}); err != nil {
		t.Fatal(err)
	}
	send := func(body map[string]any) (int, map[string]any) {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest("PATCH", "/api/v1/albums/tabs123", bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer "+key)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	send(map[string]any{"add": ids})
	page := fetch(h, "/a/tabs123/edit", signedIn(t, a, u)).Body.String()
	_, rest, _ := strings.Cut(page, `data-was="`)
	mark, _, _ := strings.Cut(rest, `"`)
	was := map[string]string{}
	if err := json.Unmarshal([]byte(html.UnescapeString(mark)), &was); err != nil {
		t.Fatal(err, mark)
	}

	code, first := send(map[string]any{"title": "First tab", "was": was})
	if code != 200 {
		t.Fatal(code, first)
	}
	if code, out := send(map[string]any{"title": "Second tab", "was": was}); code != http.StatusConflict || out["changed"] != true {
		t.Fatalf("the later one won: %d %v", code, out)
	}
	if code, _ := send(map[string]any{"description": "Second tab", "order": []string{ids[1], ids[0]}, "was": was}); code != 200 {
		t.Fatalf("other fields can be saved: %d", code)
	}
	if code, _ := send(map[string]any{"order": ids, "was": was}); code != http.StatusConflict {
		t.Fatalf("the order was changed by the other tab: %d", code)
	}
	if code, out := send(map[string]any{"admin_note": "Second tab", "was": was}); code != 200 || out["data"].(map[string]any)["was"].(map[string]any)["title"] != was["title"] {
		t.Fatalf("the second tab still shows the old title, so its mark stays old: %d", code)
	}
	al, _ := a.db.Album(ctx, "tabs123")
	if al.Title != "First tab" || al.Description != "Second tab" {
		t.Fatalf("%q, %q", al.Title, al.Description)
	}
	if code, _ := send(map[string]any{"title": "Again", "was": first["data"].(map[string]any)["was"]}); code != 200 {
		t.Fatalf("the first tab goes on with the marks it got: %d", code)
	}
	if code, _ := send(map[string]any{"title": "Second tab", "was": was, "force": true}); code != 200 {
		t.Fatalf("saved over it on purpose: %d", code)
	}
	if code, _ := send(map[string]any{"title": "By a script"}); code != 200 {
		t.Fatalf("scripts send no marks: %d", code)
	}
}
