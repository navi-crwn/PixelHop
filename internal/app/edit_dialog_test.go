package app

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/navi-crwn/pixelhop/web"
)

// The Edit details dialog is taller than a laptop screen: its Save/Cancel row is pinned to the
// bottom of the dialog, so Save is always in view without scrolling (PX2-03).
func TestEditDetailsSaveAlwaysVisible(t *testing.T) {
	a, h := ssoApp(t)
	u, key := member(t, a, "editor@example.com")
	id := upload(t, h, key, 1)[0]
	body := fetch(h, "/"+id, sessionFor(t, a, u.ID)).Body.String()
	_, dlg, _ := strings.Cut(body, `id="edit-form"`)
	dlg, _, _ = strings.Cut(dlg, "</form>")
	if !strings.Contains(dlg, `class="btn-row dialog-actions"`) || !strings.Contains(dlg, `value="save"`) {
		t.Fatal("the Save row of Edit details is not the pinned dialog-actions row")
	}
	css, _ := fs.ReadFile(web.Static, "static/css/app.css")
	if !strings.Contains(string(css), "dialog .dialog-actions { position: sticky; bottom:") {
		t.Fatal("dialog-actions is not sticky")
	}
}

// The share tabs and the photo-info line on an image page use plain words, not format names and "Metadata: clean".
func TestViewPagePlainWords(t *testing.T) {
	a, h := ssoApp(t)
	_, key := member(t, a, "words@example.com")
	id := upload(t, h, key, 1)[0]
	body := fetch(h, "/"+id).Body.String()
	for _, want := range []string{`data-tab="direct">Link to file<`, `data-tab="md">For Markdown<`, `data-tab="html">For websites<`, `data-tab="bb">For forums<`, `data-tab="thumb">Small preview<`, "Location and camera info removed"} {
		if !strings.Contains(body, want) {
			t.Errorf("image page lacks %q", want)
		}
	}
	if strings.Contains(body, ">clean<") {
		t.Error(`the page still says "Metadata: clean"`)
	}
}
