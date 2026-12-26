package app

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/navi-crwn/pixelhop/internal/db"
)

// The album editor's "Reason (optional)" is a normal styled text field (it had no type, so none of the
// form styles applied and it ran wider than the form) that follows the content warning picker (PX2-05).
func TestAlbumEditReasonField(t *testing.T) {
	a, h := ssoApp(t)
	u, _ := member(t, a, "reason@example.com")
	al := &db.Album{ID: "ReasonA1", Title: "Trip", UserID: sql.NullInt64{Int64: u.ID, Valid: true}}
	if err := a.db.InsertAlbum(t.Context(), al); err != nil {
		t.Fatal(err)
	}
	body := fetch(h, "/a/ReasonA1/edit", sessionFor(t, a, u.ID)).Body.String()
	if !strings.Contains(body, `<input type="text" id="ae-warning-reason"`) || !strings.Contains(body, `data-reason-for="ae-warning"`) {
		t.Fatal("the reason field is not a styled text input tied to the warning picker")
	}
}
