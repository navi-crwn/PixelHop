package app

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// The "My files" list works like a file explorer: four views, column sorts, an album filter, a page size and a
// numbered pager. Everything is in the address, so a link or a reload shows the same list; the view is also
// remembered in a cookie.

var libraryViews = map[string]bool{"details": true, "tiles": true, "large": true, "small": true}
var libraryPerPage = map[int]bool{24: true, 48: true, 96: true, 200: true}
var librarySorts = map[string]bool{"": true, "old": true, "views": true, "size": true, "name": true, "type": true, "dims": true, "date": true}

const libraryViewCookie = "ph_view"

// libraryView is the view from ?view= (and remembers it), else the remembered one, else tiles.
func (a *App) libraryView(w http.ResponseWriter, r *http.Request) string {
	if v := r.URL.Query().Get("view"); libraryViews[v] {
		http.SetCookie(w, &http.Cookie{Name: libraryViewCookie, Value: v, Path: "/", MaxAge: 365 * 24 * 3600,
			HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: strings.HasPrefix(a.cfg.BaseURL, "https://")})
		return v
	}
	if c, err := r.Cookie(libraryViewCookie); err == nil && libraryViews[c.Value] {
		return c.Value
	}
	return "tiles"
}

func libraryPer(q url.Values) int {
	if n, _ := strconv.Atoi(q.Get("per")); libraryPerPage[n] {
		return n
	}
	return 48
}

// libraryState is what the list shows, kept so every link on the page (tabs, headers, pager) keeps the rest.
type libraryState struct {
	Kind, Query, Sort, Dir, Tag, Album, View string
	Per, Page                                int
}

func (s libraryState) values() url.Values {
	v := url.Values{}
	set := func(k, x string) {
		if x != "" {
			v.Set(k, x)
		}
	}
	set("kind", s.Kind)
	set("q", s.Query)
	set("sort", s.Sort)
	set("dir", s.Dir)
	set("tag", s.Tag)
	set("album", s.Album)
	set("view", s.View)
	if s.Per != 48 && s.Per != 0 {
		v.Set("per", strconv.Itoa(s.Per))
	}
	if s.Page > 1 {
		v.Set("page", strconv.Itoa(s.Page))
	}
	return v
}

// URL is this list with some fields changed, in pairs: URL "page" "3", URL "kind" "video" "page" "".
// An empty value removes the field. Changing anything but the page goes back to page 1.
func (d dashData) URL(kv ...string) string {
	v := d.Lib.values()
	pageSet := false
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i] == "page" {
			pageSet = true
		}
		if kv[i+1] == "" {
			v.Del(kv[i])
		} else {
			v.Set(kv[i], kv[i+1])
		}
	}
	if !pageSet {
		v.Del("page")
	}
	if v.Get("page") == "1" {
		v.Del("page")
	}
	return "?" + v.Encode() + "#files"
}

// SortURL is a column header's link: the first click sorts that column (name A to Z, the rest largest or newest
// first), the next click turns it around.
func (d dashData) SortURL(col string) string {
	dir := "desc"
	if col == "name" || col == "type" {
		dir = "asc"
	}
	if d.Lib.Sort == col {
		if d.Lib.Dir == "asc" {
			dir = "desc"
		} else {
			dir = "asc"
		}
	}
	return d.URL("sort", col, "dir", dir)
}

// SortMark is the arrow next to the sorted column's header, and SortState its aria-sort.
func (d dashData) SortMark(col string) string {
	if d.Lib.Sort != col {
		return ""
	}
	if d.Lib.Dir == "asc" {
		return "▲"
	}
	return "▼"
}

func (d dashData) SortState(col string) string {
	if d.Lib.Sort != col {
		return "none"
	}
	if d.Lib.Dir == "asc" {
		return "ascending"
	}
	return "descending"
}

// PageList is the numbered pager: the first and last page, and two on each side of this one; 0 is a gap (…).
func (d dashData) PageList() []int {
	var out []int
	last := 0
	for p := 1; p <= d.Pages; p++ {
		if p == 1 || p == d.Pages || (p >= d.Page-2 && p <= d.Page+2) {
			if last != 0 && p != last+1 {
				out = append(out, 0)
			}
			out = append(out, p)
			last = p
		}
	}
	return out
}

// AlbumTitle is the title of one of the owner's albums, for the Album column.
func (d dashData) AlbumTitle(id string) string {
	for _, al := range d.Albums {
		if al.ID == id {
			if al.Title != "" {
				return al.Title
			}
			return id
		}
	}
	return ""
}
