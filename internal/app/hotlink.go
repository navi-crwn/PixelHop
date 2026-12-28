package app

import (
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Owners can switch off embedding of their images on other websites. A page
// on this site (or the short-link host) may still show them. A link that
// somebody follows from another website opens too, and so does a request
// without a Referer, such as a typed address or a chat app fetching a preview.
type hotlinkCache struct {
	mu sync.Mutex
	m  map[int64]hotlinkEntry
}

type hotlinkEntry struct {
	block bool
	until time.Time
}

func (c *hotlinkCache) get(id int64) (bool, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[id]
	if !ok || time.Now().After(e.until) {
		return false, false
	}
	return e.block, true
}

func (c *hotlinkCache) set(id int64, block bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[int64]hotlinkEntry{}
	}
	if len(c.m) > 10000 {
		c.m = map[int64]hotlinkEntry{}
	}
	c.m[id] = hotlinkEntry{block: block, until: time.Now().Add(time.Minute)}
}

// followedLink tells whether the browser opens the address as a page of its own, not as part of another
// page. Browsers say so with Sec-Fetch-Dest, but only to https sites. Without it, a followed link asks for HTML
// first and a picture in a page does not; a frame does too, so for an address made for frames that proves nothing.
func followedLink(r *http.Request, frame bool) bool {
	if dest := r.Header.Get("Sec-Fetch-Dest"); dest != "" {
		return dest == "document"
	}
	return !frame && strings.HasPrefix(strings.TrimSpace(r.Header.Get("Accept")), "text/html")
}

// hotlinkRefused tells whether this request embeds the owner's file from a site they blocked. frame is for
// an address that other sites show in a frame.
func (a *App) hotlinkRefused(w http.ResponseWriter, r *http.Request, ownerID int64, frame bool) bool {
	block, ok := a.hotlinks.get(ownerID)
	if !ok {
		block = a.db.BlockHotlinks(r.Context(), ownerID)
		a.hotlinks.set(ownerID, block)
	}
	if !block {
		return false
	}
	w.Header().Add("Vary", "Referer, Sec-Fetch-Dest, Accept") // a CDN must not hand one answer to every site
	if followedLink(r, frame) {
		return false
	}
	ref := r.Referer()
	if ref == "" {
		return false
	}
	u, err := url.Parse(ref)
	if err != nil || u.Host == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, own := range []string{r.Host, a.cfg.BaseURL, a.cfg.LinkURL} {
		if own == "" {
			continue
		}
		if ou, err := url.Parse(own); err == nil && ou.Host != "" {
			own = ou.Host
		}
		if strings.EqualFold(strings.Split(own, ":")[0], host) {
			return false
		}
	}
	return true
}
