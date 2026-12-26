package app

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/navi-crwn/pixelhop/web"
)

// Once there are files, "My files" comes right after a slim upload row, above the numbers, the
// getting-started card and the shortcuts; a new account keeps the welcoming order.
func TestDashboardMyFilesFirst(t *testing.T) {
	a, h := ssoApp(t)
	u, key := member(t, a, "order@example.com")
	c := sessionFor(t, a, u.ID)
	pos := func(body, s string) int {
		i := strings.Index(body, s)
		if i < 0 {
			t.Fatalf("dashboard lacks %s", s)
		}
		return i
	}
	body := fetch(h, "/dashboard", c).Body.String()
	if pos(body, `class="dash-files"`) < pos(body, `class="dash-stats"`) || strings.Contains(body, `dash-upload compact`) {
		t.Error("an empty dashboard should start with the numbers and the full drop zone")
	}
	upload(t, h, key, 1)
	body = fetch(h, "/dashboard", c).Body.String()
	if !(pos(body, `class="dash-upload compact"`) < pos(body, `class="dash-files"`) && pos(body, `class="dash-files"`) < pos(body, `class="dash-stats"`) && pos(body, `class="dash-files"`) < pos(body, `class="dash-shortcuts"`)) {
		t.Error("with files, My files must follow the slim upload row and precede the numbers and shortcuts")
	}
	css, _ := fs.ReadFile(web.Static, "static/css/app.css")
	for _, want := range []string{".gallery:not(.details) .tile .cap { opacity: 1; }", ".kind-tabs:not(.tag-tabs) { flex-wrap: wrap;"} {
		if !strings.Contains(string(css), want) {
			t.Errorf("app.css lacks %q (names on tiles, kind tabs on phones)", want)
		}
	}
}
