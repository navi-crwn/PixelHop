package app

import (
	"net/http"
	"net/url"
	"strings"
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

// The trash page shows no broken picture for a file the moderators hid: its thumbnail is refused,
// so the card says why instead.
func TestTrashPageModeratedCard(t *testing.T) {
	a, h := ssoApp(t)
	ctx := t.Context()
	u := linked(t, a, "hidcard", "hidcard@example.com")
	addImage(t, a, u, "hidc01")
	a.db.SetImageHidden(ctx, "hidc01", true)
	a.db.TrashImage(ctx, "hidc01")
	addImage(t, a, u, "hidc02")
	a.db.TrashImage(ctx, "hidc02")
	page := fetch(h, "/dashboard/trash", sessionFor(t, a, u.ID)).Body.String()
	if strings.Contains(page, "/t/hidc01") || !strings.Contains(page, "This image was removed by the moderators.") {
		t.Error("the moderated file's card still asks for its thumbnail or does not say it was removed")
	}
	if !strings.Contains(page, "/t/hidc02") {
		t.Error("an ordinary trashed file lost its thumbnail")
	}
}

// Restore clicked twice, or in a second tab after the first already restored the file, lands back
// in the trash instead of on a "not found" page. Someone else's file still gets a 404.
func TestTrashRestoreTwiceStaysInTrash(t *testing.T) {
	a, h := ssoApp(t)
	u := linked(t, a, "twice", "twice@example.com")
	other := linked(t, a, "twiceo", "twiceo@example.com")
	addImage(t, a, u, "twic01")
	a.db.TrashImage(t.Context(), "twic01")
	cookie := sessionFor(t, a, u.ID)
	for i := 0; i < 2; i++ {
		if rec := post(h, "/dashboard/trash/twic01/restore", url.Values{}, cookie); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/dashboard/trash" {
			t.Fatalf("restore #%d: %d → %q", i+1, rec.Code, rec.Header().Get("Location"))
		}
	}
	if rec := post(h, "/dashboard/trash/twic01/restore", url.Values{}, sessionFor(t, a, other.ID)); rec.Code != http.StatusNotFound {
		t.Fatalf("someone else restoring: %d", rec.Code)
	}
}

// The trash page's title (browser tab and top bar) was English in every language.
func TestTrashTitleTranslated(t *testing.T) {
	a, h := ssoApp(t)
	u := linked(t, a, "trtitle", "trtitle@example.com")
	page := fetch(h, "/dashboard/trash?lang=id", sessionFor(t, a, u.ID)).Body.String()
	if !strings.Contains(page, "<title>Sampah · ") || strings.Contains(page, ">Trash<") {
		t.Error("the Indonesian trash page still shows the English title")
	}
}
