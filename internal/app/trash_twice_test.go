package app

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/navi-crwn/pixelhop/internal/db"
)

// "Delete forever" clicked twice (or in a second tab) ended in a 404: the file is gone, so go back to the trash.
func TestDeleteForeverTwiceReturnsToTheTrash(t *testing.T) {
	a, h := ssoApp(t)
	u, key := member(t, a, "twice@example.com")
	other, _ := member(t, a, "twice-other@example.com")
	ids := upload(t, h, key, 2)
	for _, id := range ids {
		if err := a.db.TrashImage(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
	me := sessionFor(t, a, u.ID)
	for _, form := range []string{"/delete", "/delete", "/restore"} {
		rec := post(h, "/dashboard/trash/"+ids[0]+form, url.Values{}, me)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/dashboard/trash" {
			t.Errorf("%s: %d → %q, want 303 → /dashboard/trash", form, rec.Code, rec.Header().Get("Location"))
		}
	}
	// Someone else's file is still "not found", and still there.
	if rec := post(h, "/dashboard/trash/"+ids[1]+"/delete", url.Values{}, sessionFor(t, a, other.ID)); rec.Code != http.StatusNotFound {
		t.Errorf("another account's file: %d, want 404", rec.Code)
	}
	if _, err := a.db.Image(t.Context(), ids[1]); err != nil {
		t.Errorf("another account's file is gone: %v", err)
	}
}

// "Empty the trash" deleted the first 200 files only, so a bigger trash was not empty afterwards.
func TestEmptyTheTrashDeletesEverything(t *testing.T) {
	a, h := ssoApp(t)
	u, _ := member(t, a, "bigtrash@example.com")
	for i := range 230 {
		im := addImage(t, a, u, fmt.Sprintf("big-%03d", i))
		if err := a.db.TrashImage(t.Context(), im.ID); err != nil {
			t.Fatal(err)
		}
	}
	if rec := post(h, "/dashboard/trash/empty", url.Values{}, sessionFor(t, a, u.ID)); rec.Code != http.StatusSeeOther {
		t.Fatalf("empty the trash: %d", rec.Code)
	}
	if _, left, _ := a.db.Images(t.Context(), db.ImageQuery{UserID: u.ID, Trash: true}); left != 0 {
		t.Errorf("%d files left in the trash", left)
	}
}
