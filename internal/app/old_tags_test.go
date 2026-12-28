package app

import (
	"io"
	"log/slog"
	"net/url"
	"strings"
	"testing"

	"github.com/navi-crwn/pixelhop/internal/db"
)

// Before 3.15.0 a long tag cut at a space kept its dash. Such a file did not match the same tag in the
// filter, the chips or the search; a start of the server tidies the stored text.
func TestTagsSavedWithATrailingDashMatch(t *testing.T) {
	a, _ := ssoApp(t)
	u, _ := member(t, a, "oldtags@example.com")
	const tidy, untidy = "holiday-photos-of-the", "holiday-photos-of-the---"
	for id, tags := range map[string]string{
		"old": ",beach," + untidy + ",", "both": "," + tidy + "," + untidy + ",", "new": "," + tidy + ",", "none": ",holiday,",
	} {
		addImage(t, a, u, id)
		if _, err := a.db.ExecContext(t.Context(), `UPDATE images SET tags=? WHERE id=?`, tags, id); err != nil {
			t.Fatal(err)
		}
	}
	a, err := New(a.cfg, a.db, slog.New(slog.NewTextHandler(io.Discard, nil))) // the server starts again
	if err != nil {
		t.Fatal(err)
	}
	h := a.Handler()

	for _, q := range []db.ImageQuery{{Tag: tidy}, {Tag: untidy}, {Tag: tidy + "-"}, {Search: tidy}, {Search: untidy}, {Search: "photos-of-the-"}} {
		q.UserID = u.ID
		if _, n, err := a.db.Images(t.Context(), q); err != nil || n != 3 {
			t.Errorf("tag %q search %q: %d files (%v), want 3", q.Tag, q.Search, n, err)
		}
	}
	if _, n, _ := a.db.Images(t.Context(), db.ImageQuery{UserID: u.ID, Search: "-"}); n != 3 {
		t.Errorf("searching a lone dash: %d files, want the 3 that have one", n)
	}
	if got := strings.Join(a.db.ImageTags(t.Context(), "old"), "|"); got != "beach|"+tidy {
		t.Errorf("tags of the old file: %s", got)
	}
	for _, tc := range a.db.UserTags(t.Context(), u.ID) {
		if strings.HasSuffix(tc.Tag, "-") || (tc.Tag == tidy && tc.Count != 3) {
			t.Errorf("tag row: %+v", tc)
		}
	}
	// A link saved with the old spelling opens the same list with its chip marked.
	body := fetch(h, "/dashboard?tag="+url.QueryEscape(untidy), sessionFor(t, a, u.ID)).Body.String()
	if !strings.Contains(body, `aria-current="page">`+tidy+` <span>3</span>`) {
		t.Error("the old ?tag= link does not mark the tag")
	}
}
