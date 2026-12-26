package app

import (
	"context"
	"encoding/json"
	"html/template"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/navi-crwn/pixelhop/internal/hop"
)

// The family menus (sidebar, footer, home page, studio's QR link) list the apps this installation's hub
// really has, at the addresses the hub gives for them, so a self-hosted family links to itself and never
// to the public hel.ink apps. The list is the hub's registry (GET {hub}/api/hop/apps, signed as pixelhop),
// read by the server in the background and kept five minutes; a hub that is slow or down never holds up a
// page. Without a hub there is no family to show, so the menus are left out.

const (
	famRegTTL     = 5 * time.Minute
	famRegRetry   = time.Minute
	famRegTimeout = 2 * time.Second
	famRegMaxBody = 256 << 10
)

// hubApp is one row of the hub's app registry.
type hubApp struct {
	Slug   string `json:"slug"`
	URL    string `json:"url"`
	Status string `json:"status"`
	Hidden bool   `json:"hidden"`
}

type famRegCache struct {
	mu         sync.Mutex
	apps       []hubApp // the last good answer
	loaded     bool
	freshUntil time.Time
	retryAfter time.Time
	busy       bool
}

// hubApps is the hub's registry as last read; an expired copy starts a refresh in the background.
func (a *App) hubApps() ([]hubApp, bool) {
	if !a.cfg.SSOEnabled() {
		return nil, false
	}
	c := &a.famReg
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if now.After(c.freshUntil) && now.After(c.retryAfter) && !c.busy {
		c.busy = true
		go a.refreshHubApps(a.hubRegTrip())
	}
	return c.apps, c.loaded
}

// setHubApps stores a registry answer (the refresh, and tests).
func (a *App) setHubApps(apps []hubApp) {
	c := &a.famReg
	c.mu.Lock()
	defer c.mu.Unlock()
	c.apps, c.loaded, c.freshUntil = apps, true, time.Now().Add(famRegTTL)
}

// regTrip is what the background refresh needs, copied on the caller's goroutine so the refresh never
// reads App fields that a test (or a reload) may change while it runs.
type regTrip struct {
	client       *http.Client
	base, secret string
}

func (a *App) hubRegTrip() regTrip {
	client := a.annClient
	if client == nil {
		client = &http.Client{Timeout: famRegTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	return regTrip{client: client, base: strings.TrimRight(a.cfg.HelinkURL, "/"), secret: a.cfg.HelinkSecret}
}

func (a *App) refreshHubApps(t regTrip) {
	apps, err := fetchHubApps(context.Background(), t)
	if err == nil {
		a.setHubApps(apps)
	}
	c := &a.famReg
	c.mu.Lock()
	defer c.mu.Unlock()
	c.busy = false
	if err != nil {
		c.retryAfter = time.Now().Add(famRegRetry)
	}
}

func (a *App) fetchHubApps(ctx context.Context) ([]hubApp, error) {
	return fetchHubApps(ctx, a.hubRegTrip())
}

func fetchHubApps(ctx context.Context, t regTrip) ([]hubApp, error) {
	ctx, cancel := context.WithTimeout(ctx, famRegTimeout)
	defer cancel()
	const path = "/api/hop/apps"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.base+path, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range hop.Headers("pixelhop", t.secret, "system", http.MethodGet, path, nil) {
		req.Header[k] = v
	}
	req.Header.Set("Accept", "application/json")
	resp, err := t.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, http.ErrNotSupported
	}
	var doc struct {
		Data []hubApp `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, famRegMaxBody)).Decode(&doc); err != nil {
		return nil, err
	}
	return doc.Data, nil
}

// familyApps is the HOP family as this installation has it: HOP ID (the hub) first, then every other
// app the hub lists as active and not hidden, in family order, at the hub's address for it. With self,
// PixelHop itself is included (the switcher marks it). Without a hub: nothing.
func (a *App) familyApps(self bool) []hopApp {
	if !a.cfg.SSOEnabled() {
		return nil
	}
	reg, _ := a.hubApps()
	urls := map[string]string{"hub": a.cfg.HelinkURL, "pixelhop": a.cfg.BaseURL}
	for _, r := range reg {
		if r.Hidden || (r.Status != "" && r.Status != "active") || r.Slug == "hub" || r.Slug == "pixelhop" {
			continue
		}
		if u := strings.TrimRight(r.URL, "/"); strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://") {
			urls[r.Slug] = u
		}
	}
	var out []hopApp
	for _, m := range hopManifestOnce().Apps {
		u, ok := urls[m.Slug]
		if !m.Public || !ok || (m.Slug == "pixelhop" && !self) {
			continue
		}
		m.URL = u
		out = append(out, m)
	}
	return out
}

// linkhopURL is this family's LinkHop, or "" when the hub has none.
func (a *App) linkhopURL() string {
	for _, m := range a.familyApps(false) {
		if m.Slug == "linkhop" {
			return m.URL
		}
	}
	return ""
}

var hubAnchor = regexp.MustCompile(`<a href="https://hel\.ink(/[a-z/]*)?"[^>]*>(.*?)</a>`)

// hubLinks points the hel.ink links inside a translated sentence ("part of the HOP family", "one free
// HOP ID") at this installation's hub, or drops the link (keeping its words) when there is no hub.
func (a *App) hubLinks(s template.HTML) template.HTML {
	return template.HTML(hubAnchor.ReplaceAllStringFunc(string(s), func(m string) string {
		sm := hubAnchor.FindStringSubmatch(m)
		if a.cfg.HelinkURL == "" {
			return sm[2]
		}
		return `<a href="` + template.HTMLEscapeString(a.cfg.HelinkURL+sm[1]) + `">` + sm[2] + `</a>`
	}))
}
