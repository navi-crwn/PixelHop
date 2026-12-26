package app

import (
	"strings"
	"testing"
)

// My files works like a file explorer: four views, sortable Details columns, a numbered pager that keeps the
// filters, a page past the end shows the last page, and each file has Open, Copy link and Download.
func TestLibraryExplorerViews(t *testing.T) {
	a, h := ssoApp(t)
	u := linked(t, a, "81", "lib@example.com")
	for _, id := range []string{"aa1", "bb2", "cc3", "my_file", "myXfile"} {
		addImage(t, a, u, id)
	}
	a.db.Exec(`UPDATE images SET title=id, size=length(id)*1000`)
	c := sessionFor(t, a, u.ID)

	page := fetch(h, "/dashboard?view=details", c)
	body := page.Body.String()
	for _, want := range []string{`data-view="details"`, `<table class="files">`, `aria-sort="none"`, `href="?dir=asc&amp;sort=name&amp;view=details#files"`, `data-copy-link`, `?download"`, `target="_blank"`} {
		if !strings.Contains(body, want) {
			t.Errorf("details view is missing %s", want)
		}
	}
	remembered := false
	for _, ck := range page.Result().Cookies() {
		remembered = remembered || (ck.Name == libraryViewCookie && ck.Value == "details")
	}
	if !remembered {
		t.Error("the chosen view is not remembered")
	}
	for view, want := range map[string]string{"tiles": `class="gallery"`, "large": `class="gallery large"`, "small": `class="gallery small"`} {
		if b := fetch(h, "/dashboard?view="+view, c).Body.String(); !strings.Contains(b, want) || !strings.Contains(b, `class="tile-quick"`) {
			t.Errorf("%s view: want %s with quick actions", view, want)
		}
	}

	// Name A to Z, then Z to A.
	b := fetch(h, "/dashboard?view=details&sort=name&dir=asc", c).Body.String()
	if i, j := strings.Index(b, `data-id="aa1"`), strings.Index(b, `data-id="cc3"`); i < 0 || j < 0 || i > j {
		t.Error("name ascending is not A to Z")
	}
	if !strings.Contains(b, `aria-sort="ascending"`) || !strings.Contains(b, `href="?dir=desc&amp;sort=name&amp;view=details#files"`) {
		t.Error("the sorted header should say so and turn the order around")
	}
	b = fetch(h, "/dashboard?view=details&sort=name&dir=desc", c).Body.String()
	if i, j := strings.Index(b, `data-id="aa1"`), strings.Index(b, `data-id="cc3"`); i < j {
		t.Error("name descending is not Z to A")
	}

	// "_" in a search is a plain character.
	b = fetch(h, "/dashboard?q=my_file", c).Body.String()
	if !strings.Contains(b, `data-id="my_file"`) || strings.Contains(b, `data-id="myXfile"`) {
		t.Error("a search for my_file matched myXfile")
	}

	// Pager: 5 files at 24 per page is one page; past the end shows the files, not "no files yet".
	if b := fetch(h, "/dashboard?page=999", c).Body.String(); strings.Contains(b, `id="dash-empty"`) {
		t.Error("?page=999 shows the empty state")
	}
	// An album the owner does not have is ignored rather than showing nothing.
	if b := fetch(h, "/dashboard?album=nope", c).Body.String(); strings.Contains(b, `id="dash-empty"`) {
		t.Error("an unknown album filter hid every file")
	}
}

func TestLibraryPageListAndLinks(t *testing.T) {
	d := dashData{Page: 6, Pages: 20, Lib: libraryState{Kind: "image", Tag: "cat", Per: 96, Page: 6}}
	got := d.PageList()
	want := []int{1, 0, 4, 5, 6, 7, 8, 0, 20}
	if len(got) != len(want) {
		t.Fatalf("page list %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("page list %v, want %v", got, want)
		}
	}
	if u := d.URL("page", "7"); u != "?kind=image&page=7&per=96&tag=cat#files" {
		t.Errorf("page link drops the filters: %s", u)
	}
	if u := d.URL("kind", "video"); strings.Contains(u, "page=") {
		t.Errorf("a new filter should start at page 1: %s", u)
	}
	if u := d.SortURL("size"); u != "?dir=desc&kind=image&per=96&sort=size&tag=cat#files" {
		t.Errorf("size sorts largest first: %s", u)
	}
}
