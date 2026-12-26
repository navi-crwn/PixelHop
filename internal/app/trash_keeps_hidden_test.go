package app

import (
	"net/http"
	"net/url"
	"testing"
)

// An image the moderators hid must stay hidden after its owner puts it in the trash and takes it
// back out, one at a time or with "Restore all". Before, the trash overwrote the reason and a
// restore made the image public again.
func TestTrashRestoreKeepsModerationHide(t *testing.T) {
	a, h := ssoApp(t)
	ctx := t.Context()
	u := linked(t, a, "hidok", "hidok@example.com")
	cookie := sessionFor(t, a, u.ID)
	for _, id := range []string{"hidk01", "hidk02"} {
		addImage(t, a, u, id)
		if err := a.db.SetImageHidden(ctx, id, true); err != nil {
			t.Fatal(err)
		}
		a.db.TrashImage(ctx, id)
	}
	addImage(t, a, u, "hidk03")
	a.db.TrashImage(ctx, "hidk03")

	if rec := post(h, "/dashboard/trash/hidk01/restore", url.Values{}, cookie); rec.Code != http.StatusSeeOther {
		t.Fatalf("restore: %d", rec.Code)
	}
	if rec := post(h, "/dashboard/trash/restore-all", url.Values{}, cookie); rec.Code != http.StatusSeeOther {
		t.Fatalf("restore all: %d", rec.Code)
	}
	for _, id := range []string{"hidk01", "hidk02"} {
		im, _ := a.db.Image(ctx, id)
		if a.db.Trashed(ctx, id) {
			t.Errorf("%s is still in the trash", id)
		}
		if !im.Hidden || im.HiddenReason != "moderation" {
			t.Errorf("%s after restore: hidden=%v reason=%q, want hidden by moderation", id, im.Hidden, im.HiddenReason)
		}
		if rec := fetch(h, "/"+id); rec.Code != http.StatusUnavailableForLegalReasons {
			t.Errorf("visitor opening %s after restore: %d, want 451", id, rec.Code)
		}
	}
	if im, _ := a.db.Image(ctx, "hidk03"); im.Hidden {
		t.Error("an ordinary file stayed hidden after restore")
	}

	// Unhidden by an admin while it waits in the trash: still in the trash, not public.
	addImage(t, a, u, "hidk04")
	a.db.SetImageHidden(ctx, "hidk04", true)
	a.db.TrashImage(ctx, "hidk04")
	a.db.SetImageHidden(ctx, "hidk04", false)
	if im, _ := a.db.Image(ctx, "hidk04"); !im.Hidden || im.HiddenReason != "trash" {
		t.Errorf("unhidden while in the trash: hidden=%v reason=%q, want hidden as trash", im.Hidden, im.HiddenReason)
	}
	if rec := fetch(h, "/hidk04"); rec.Code != http.StatusNotFound {
		t.Errorf("visitor opening a trashed file after unhide: %d, want 404", rec.Code)
	}
}
