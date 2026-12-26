package app

import (
	"encoding/json"
	"testing"
)

// An album the owner made on purpose stays when its last file is deleted (it shows "No files in this
// album yet"); albums made along the way, by an upload of several files or with "auto", go away.
func TestManualEmptyAlbumStays(t *testing.T) {
	a, h := ssoApp(t)
	u, key := member(t, a, "keep@example.com")
	ids := upload(t, h, key, 3) // several files in one upload: PixelHop makes an album for them
	first, err := a.db.Image(t.Context(), ids[0])
	if err != nil || !first.AlbumID.Valid {
		t.Fatalf("the upload made no album: %v", err)
	}
	uploadAlbum := first.AlbumID.String

	mk := func(body map[string]any) string {
		_, r := call(t, h, "POST", "/api/v1/albums", key, body)
		if !r.Success {
			t.Fatalf("create album: %s", r.Error)
		}
		var al struct{ ID string }
		json.Unmarshal(r.Data, &al)
		return al.ID
	}
	manual := mk(map[string]any{"title": "Kept", "ids": ids[:1]})
	auto := mk(map[string]any{"title": "Ticket", "ids": ids[1:2], "auto": true})
	empty := mk(map[string]any{"title": "Made empty"})

	for _, id := range ids {
		if _, r := call(t, h, "DELETE", "/api/v1/images/"+id+"?permanent=1", key, nil); !r.Success {
			t.Fatalf("delete %s: %s", id, r.Error)
		}
	}
	a.db.DeleteEmptyAlbums(t.Context()) // as the janitor does
	for _, id := range []string{manual, empty} {
		if al, err := a.db.Album(t.Context(), id); err != nil || al.UserID.Int64 != u.ID {
			t.Fatalf("album %s made on purpose was removed when it became empty: %v", id, err)
		}
	}
	for _, id := range []string{auto, uploadAlbum} {
		if _, err := a.db.Album(t.Context(), id); err == nil {
			t.Fatalf("album %s made along the way is still there with no files", id)
		}
	}
	if rec := fetch(h, "/a/"+manual); rec.Code != 200 {
		t.Fatalf("empty album page: %d", rec.Code)
	}
}
