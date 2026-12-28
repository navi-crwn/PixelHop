package app

import (
	"net/http"
	"net/url"
	"strconv"
)

// Long lists (an album, a profile, the trash) are sent in parts with a "Show more" link. ?show=400 asks for
// the first 400, so the link also works without the script and a reload keeps what was open. The script adds
// ?from=200 to get only the part that is new and puts it under what is already there (app.js).
const (
	albumPage   = 200
	profilePage = 120
	trashPageN  = 200
)

// moreLink is what the "more" partial needs; Next is "" when everything is shown.
type moreLink struct {
	Shown, Total int
	Next         string // address with the next part added
	All          string // address with every file
}

// showUpTo cuts a list to the part this request asks for, page items at a time.
func showUpTo[T any](r *http.Request, list []T, page int) ([]T, moreLink) {
	q := r.URL.Query()
	show, _ := strconv.Atoi(q.Get("show"))
	from, _ := strconv.Atoi(q.Get("from"))
	to := min(max(show, page), len(list))
	from = min(max(from, 0), to)
	m := moreLink{Shown: to, Total: len(list)}
	if to < len(list) {
		link := func(n int) string {
			v := url.Values{"show": {strconv.Itoa(n)}}
			if t := q.Get("tab"); t != "" { // the album editor's open tab
				v.Set("tab", t)
			}
			return "?" + v.Encode()
		}
		m.Next, m.All = link(min(to+page, len(list))), link(len(list))
	}
	return list[from:to], m
}
