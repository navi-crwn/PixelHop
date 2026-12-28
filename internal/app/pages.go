package app

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/navi-crwn/pixelhop/internal/i18n"
)

// Dedicated pages on PixelHop's own domain (U-07): about, features, FAQ,
// contact and a live status page. Terms and privacy stay on /legal.

func (a *App) about(w http.ResponseWriter, r *http.Request) {
	a.renderPage(w, r, "about", page{Title: "About", Desc: a.tr(r, "{site} is free, open-source image hosting from the HOP family: no ads, no trackers, location data removed.", "site", a.cfg.SiteName)})
}

func (a *App) features(w http.ResponseWriter, r *http.Request) {
	a.renderPage(w, r, "features", page{Title: "Features", Desc: a.tr(r, "Image, video and PDF hosting, albums, a photo studio and an API, all free on {site}.", "site", a.cfg.SiteName)})
}

func (a *App) faq(w http.ResponseWriter, r *http.Request) {
	a.renderPage(w, r, "faq", page{Title: "FAQ", Desc: a.tr(r, "Common questions about {site}: cost, accounts, privacy and self-hosting.", "site", a.cfg.SiteName)})
}

func (a *App) contact(w http.ResponseWriter, r *http.Request) {
	a.renderPage(w, r, "contact", page{Title: "Contact", Data: a.cfg.AdminEmail, Desc: a.tr(r, "Report a bug, suggest an idea or send a security report to {site}.", "site", a.cfg.SiteName)})
}

type statusData struct {
	Version string
	Since   string
	DBOK    bool
}

var processStart = time.Now()

func (a *App) status(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	lang, _, _ := requestLang(r)
	d := statusData{Version: Version, Since: i18n.Locale{Lang: i18n.Get(lang)}.Date(processStart.Unix()) + processStart.UTC().Format(", 15:04 UTC"), DBOK: a.db.PingContext(ctx) == nil}
	w.Header().Set("Cache-Control", "no-store")
	if !d.DBOK {
		w.Header().Set("Retry-After", strconv.Itoa(60))
	}
	a.renderPage(w, r, "status", page{Title: "Status", Data: d, Desc: a.tr(r, "Is {site} up and running? A live check of the site and its server, shown the moment you open this page.", "site", a.cfg.SiteName)})
}

// backPaths are the inner pages that get a "Back to PixelHop" link above their content.
var backPaths = map[string]bool{
	"/changelog": true,
	"/tools":     true, "/help": true, "/legal": true, "/docs": true,
	"/about": true, "/features": true, "/faq": true, "/contact": true, "/status": true,
}
