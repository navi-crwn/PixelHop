package app

import (
	"strings"
	"testing"
)

// Every view of My files shows a file's tags as chips that filter the list by that tag.
func TestTagChipsInEveryView(t *testing.T) {
	a, h := ssoApp(t)
	u := linked(t, a, "chips", "chips@example.com")
	addImage(t, a, u, "chip01")
	addImage(t, a, u, "chip02")
	if err := a.db.SetImageTags(t.Context(), "chip01", []string{"beach", "sunset"}); err != nil {
		t.Fatal(err)
	}
	cookie := sessionFor(t, a, u.ID)
	for _, view := range []string{"details", "tiles", "large", "small"} {
		body := fetch(h, "/dashboard?view="+view, cookie).Body.String()
		for _, tag := range []string{"beach", "sunset"} {
			chip := `<a class="tag-chip" href="?tag=` + tag + `&amp;view=` + view + `#files">` + tag + `</a>`
			if !strings.Contains(body, chip) {
				t.Fatalf("%s view: no %q chip", view, tag)
			}
		}
		if n := strings.Count(body, `class="tile-tags"`); n != 1 {
			t.Fatalf("%s view: %d files show tags, want 1 (the untagged file shows none)", view, n)
		}
	}
}
