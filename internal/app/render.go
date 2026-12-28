package app

import (
	"bytes"
	"fmt"
	"html/template"
	"io/fs"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/navi-crwn/pixelhop/internal/db"
	"github.com/navi-crwn/pixelhop/internal/i18n"
	"github.com/navi-crwn/pixelhop/web"
)

type pages struct{ t map[string]*template.Template }

// page is what every template receives as ".".
type page struct {
	Title, Desc     string
	OGImage, OGType string
	NoIndex         bool
	Status          int         // the HTTP status to answer with (0 = 200); written here, after the headers are set
	Alternates      []altLink   // the same page in each language (fixed public pages)
	JSONLD          template.JS // schema.org block of the home and tool pages
	Data            any

	User          *db.User
	Site          string
	Base          string
	Link          string // where shared links live (PIXELHOP_LINK_URL)
	Canon         string // the canonical address of a shared page
	OnLink        bool   // served through the link host
	Path          string
	UIClean       bool // optional "Clean" style: cookie hop_ui=clean puts data-ui="clean" on <html>
	Dash          bool // the signed-in dashboard shell (sidebar, settings-type top bar)
	Announcement  string
	FamAnn        *FamilyAnnouncement // the hub's family announcement (dashboard card)
	AnnounceID    string              // names this wording, so a closed card comes back when the text changes
	Version       string
	Feedback      string        // the Feedback link for this screen; empty without a hub address
	FeedbackNote  template.HTML // the Privacy sentence about that link; empty without a hub address
	Asset         string        // cache-busting query for /static files
	Google        bool
	SSO           bool   // accounts come from HEL.ink
	Helink        string // HEL.ink base URL
	Control       string // HOP control center, shown to admins when configured
	Turnstile     string // Turnstile site key, when forms are protected
	RembgServer   bool   // background removal can run on the server
	OCRLangs      string // reading languages this server has, comma separated (studio)
	GuestUploads  bool
	GuestTTLDays  int // lifetime of a new guest upload, shown to guests (0 = none)
	MaxMB         int64
	MaxMediaMB    int64
	MemberMediaMB int64 // what signing in would allow, for the guest hint
	MaxBatch      int
	L             i18n.Locale
	Langs         []i18n.Lang
}

var startedAt = fmt.Sprint(time.Now().Unix())

func loadPages(a *App) (*pages, error) {
	funcs := template.FuncMap{
		"bytes": humanBytes,
		"dims":  humanDims,
		"date":  func(t int64) string { return time.Unix(t, 0).UTC().Format("2 Jan 2006") },
		"iso":   func(t int64) string { return time.Unix(t, 0).UTC().Format(time.RFC3339) },
		// Pages load images by path, so they work under any host name;
		// the absolute links people copy come from linksFor.
		"direct": func(im *db.Image) string { return strings.TrimPrefix(a.directURL(im), a.cfg.LinkURL) },
		"thumb":  func(im *db.Image) string { return strings.TrimPrefix(a.thumbURL(im), a.cfg.LinkURL) },
		"add":    func(x, y int) int { return x + y },
		// withL hands a partial both the page's language and its own data.
		"withL": func(l i18n.Locale, v any) map[string]any { return map[string]any{"L": l, "O": v} },
		"mul":   func(x, y int) int { return x * y },
		"pct": func(n, of int) int {
			if of == 0 {
				return 0
			}
			return n * 100 / of
		},
		"list": func(items ...string) []string { return items },
		"wall": wallTiles,
		"seq": func(n int) []int {
			s := make([]int, n)
			for i := range s {
				s[i] = i + 1
			}
			return s
		},
		"usage":         func(m map[int64][2]int64, id int64) [2]int64 { return m[id] },
		"mb":            func(b int64) int64 { return b >> 20 },
		"gb":            func(b int64) string { return strconv.FormatFloat(math.Round(float64(b)/(1<<30)*100)/100, 'f', -1, 64) },
		"avatar":        a.avatarOf,
		"display":       displayName,
		"initial":       func(u *db.User) string { return strings.ToUpper(string([]rune(displayName(u))[:1])) },
		"hopFonts":      hopFonts,
		"hopUI":         hopUI,
		"hopFamily":     func() []hopApp { return a.familyApps(false) },
		"hostOf":        hostOf,
		"hubMark":       hubMark,
		"partOf":        partOf,
		"hopPublicApps": func() []hopApp { return a.familyApps(true) },
		"linkhopURL":    a.linkhopURL,
		"hubLinks":      a.hubLinks,
		"backable":      func(path string) bool { return backPaths[path] },
	}
	p := &pages{t: map[string]*template.Template{}}
	files, err := fs.Glob(web.Templates, "templates/*.html")
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		name := strings.TrimSuffix(strings.TrimPrefix(f, "templates/"), ".html")
		if name == "base" {
			continue
		}
		t, err := template.New("").Funcs(funcs).ParseFS(web.Templates, "templates/base.html", "templates/partials/*.html", f)
		if err != nil {
			return nil, fmt.Errorf("template %s: %w", name, err)
		}
		p.t[name] = t
	}
	return p, nil
}

func (a *App) base(r *http.Request, p page) page {
	ctx := r.Context()
	p.User = currentUser(r)
	p.Site = a.cfg.SiteName
	p.Base = a.cfg.BaseURL
	p.Link = a.cfg.LinkURL
	p.OnLink = onLinkHost(r)
	p.UIClean = uiClean(r)
	p.Path = r.URL.Path
	p.Version = Version
	p.Asset = Version + "-" + startedAt
	p.Google = a.cfg.GoogleEnabled()
	p.SSO = a.cfg.SSOEnabled()
	p.Helink = a.cfg.HelinkURL
	if p.User != nil && p.User.IsAdmin() {
		p.Control = a.cfg.ControlURL
	}
	if a.cfg.TurnstileEnabled() {
		p.Turnstile = a.cfg.TurnstileSiteKey
	}
	p.RembgServer = a.cfg.RembgURL != ""
	p.Announcement = a.db.Setting(ctx, "announcement", "")
	if p.Announcement != "" {
		p.AnnounceID = hashToken(p.Announcement)[:8]
	}
	p.GuestUploads = a.db.Setting(ctx, "guest_uploads", fmt.Sprint(a.cfg.GuestUploads)) == "true"
	if p.User == nil {
		p.GuestTTLDays = a.guestTTLDays(ctx)
	}
	p.MaxMB = a.imageLimit(p.User) >> 20
	p.MaxMediaMB = a.mediaLimit(p.User) >> 20
	p.MemberMediaMB = a.cfg.MaxMediaBytes >> 20
	p.MaxBatch = a.cfg.MaxBatch
	return p
}

func (a *App) render(w http.ResponseWriter, r *http.Request, name, title string, data any) {
	a.renderPage(w, r, name, page{Title: title, Data: data})
}

// renderStatus is render with a status other than 200. The status goes through page.Status, not a WriteHeader
// call before render: headers set after WriteHeader never reach the client, so such a page lost its
// Cache-Control, Content-Security-Policy and Content-Type.
func (a *App) renderStatus(w http.ResponseWriter, r *http.Request, code int, name, title string, data any) {
	a.renderPage(w, r, name, page{Title: title, Data: data, Status: code})
}

// siteImagePages are the fixed public pages that share the site's social image when a link to them
// is pasted somewhere (the home page sets its own; image and album pages use their picture).
var siteImagePages = map[string]bool{"changelog": true, "legal": true, "tools": true, "batch": true, "help": true,
	"features": true, "faq": true, "docs": true, "contact": true, "about": true, "status": true,
	"login": true, "register": true}

func (a *App) renderPage(w http.ResponseWriter, r *http.Request, name string, p page) {
	t := a.pages.t[name]
	if t == nil {
		a.serverError(w, r, fmt.Errorf("no template %q", name))
		return
	}
	p.L = a.locale(w, r)
	p.Langs = i18n.Langs
	if i18n.Known(p.Title) {
		p.Title = p.L.T(p.Title)
	}
	if i18n.Known(p.Desc) {
		p.Desc = p.L.T(p.Desc)
	}
	p = a.base(r, p)
	if p.OGImage == "" && siteImagePages[name] {
		p.OGImage = a.cfg.BaseURL + "/static/img/social.jpg"
	}
	p.Dash = p.User != nil && (p.Path == "/dashboard" || strings.HasPrefix(p.Path, "/dashboard/") || p.Path == "/settings" || strings.HasPrefix(p.Path, "/settings/") ||
		p.Path == "/tools" || p.Path == "/tools/batch") // the studio is part of the dashboard for a signed-in member
	p.Feedback = feedbackURL(a.cfg.HelinkURL, feedbackScreen(name), Version)
	if p.Feedback != "" {
		p.FeedbackNote = feedbackNote(p.L, a.cfg.HelinkURL)
	}
	if p.Dash {
		p.FamAnn = a.familyAnnouncement()
	}
	if strings.HasPrefix(name, "admin") || privatePages[name] || p.Dash {
		p.NoIndex = true
	}
	a.seo(r, name, &p)
	w.Header().Add("Vary", "Cookie") // the page differs with the hop_ui cookie
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "base", p); err != nil {
		a.log.Error("render", "page", name, "err", err)
		http.Error(w, "Something went wrong on our side.", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	if p.NoIndex {
		h.Set("X-Robots-Tag", "noindex")
	}
	formHelink := ""
	if a.cfg.HelinkURL != "" {
		formHelink = " " + a.cfg.HelinkURL
	}
	// https://hel.ink serves the HOP family fonts (style-src, font-src) and app marks (img-src https:), and one
	// script: the family's hop-ui.js (base.html), always with its SRI hash.
	h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: blob: https:; media-src 'self' blob: https:; style-src 'self' 'unsafe-inline' https://hel.ink; "+
		"script-src 'self' 'wasm-unsafe-eval' https://hel.ink https://challenges.cloudflare.com blob:; frame-src https://challenges.cloudflare.com; worker-src 'self' blob:; "+
		"connect-src 'self' blob: data:; "+
		"font-src 'self' https://hel.ink; frame-ancestors 'self'; base-uri 'none'; form-action 'self' https://accounts.google.com"+formHelink)
	if p.User != nil {
		h.Set("Cache-Control", "private, no-store")
	} else if h.Get("Cache-Control") == "" {
		// Rule 6 (SEO and language contract): the page follows the hop_lang cookie, so a shared cache must
		// not keep one visitor's version for the next. A page that chose its own policy (/status) keeps it.
		h.Set("Cache-Control", "private, no-cache")
	}
	if p.Status != 0 {
		w.WriteHeader(p.Status)
	}
	buf.WriteTo(w)
}

// ---- simple pages ----

func (a *App) home(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	n, views := a.db.PublicStats(ctx)
	a.renderPage(w, r, "home", page{
		Title: a.db.Setting(ctx, "seo_title", "Free image hosting with a built-in photo studio"),
		Desc: a.db.Setting(ctx, "seo_description", "Drop an image, get a link. Strips GPS data, makes albums, works with ShareX. "+
			"Edit, compress, convert and read text right in your browser."),
		OGImage: a.cfg.BaseURL + "/static/img/social.jpg",
		Data:    map[string]any{"Images": n, "Views": views},
	})
}

func (a *App) tools(w http.ResponseWriter, r *http.Request) {
	a.renderPage(w, r, "tools", page{Title: "Photo studio", OCRLangs: joinLangs(a.ocrLanguages()),
		Desc: "Compress, resize, crop, convert, read text (OCR), blur and pick colors in your browser. Members can also remove backgrounds and blur faces."})
}

func (a *App) batch(w http.ResponseWriter, r *http.Request) {
	a.renderPage(w, r, "batch", page{Title: "Batch editing",
		Desc: "Resize, convert, remove backgrounds, blur faces and upscale many images at once; download a ZIP or upload an album."})
}

func (a *App) help(w http.ResponseWriter, r *http.Request) {
	a.renderPage(w, r, "help", page{Title: "Help", Data: a.cfg.AdminEmail,
		Desc: a.tr(r, "Answers about uploading, links, albums, the studio, accounts and privacy on {site}.", "site", a.cfg.SiteName)})
}

func (a *App) docs(w http.ResponseWriter, r *http.Request) {
	a.renderPage(w, r, "docs", page{Title: "API & ShareX", Desc: a.tr(r, "Upload from scripts, apps and ShareX with the {site} API.", "site", a.cfg.SiteName),
		Data: map[string]any{"HopID": a.cfg.SSOEnabled(), "MaxKeys": a.cfg.APIMaxKeys, "Limits": a.apiLimits(), "MaxWebhooks": maxWebhooks, "TrashDays": trashDays,
			"ChunksPerMinute": chunksPerMinute, "ChunksPerHour": chunksPerHour, "RefusedPerMinute": refusedPerMinute,
			"MaxSizes": maxVariants, "EmbedMax": embedMax}})
}

func (a *App) legal(w http.ResponseWriter, r *http.Request) {
	a.renderPage(w, r, "legal", page{Title: "Terms, privacy & takedowns", Data: a.cfg.AdminEmail,
		Desc: a.tr(r, "The rules for using {site}: terms of use, how we handle your data and how to report or remove content.", "site", a.cfg.SiteName)})
}

func (a *App) notFound(w http.ResponseWriter, r *http.Request) {
	// PixelHop 2 trimmed slashes, so /{id}/ links exist in the wild.
	if id, ok := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/"), "/"); ok && r.Method == http.MethodGet && validID(id) {
		http.Redirect(w, r, "/"+id, http.StatusMovedPermanently)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		apiError(w, http.StatusNotFound, "not found")
		return
	}
	a.renderPage(w, r, "error", page{Title: "Not found", NoIndex: true, Status: http.StatusNotFound, Data: map[string]any{
		"Code": 404, "Message": a.tr(r, "This link doesn't lead anywhere. The image may have expired or been deleted.")}})
}

func (a *App) fail(w http.ResponseWriter, r *http.Request, code int, msg string) {
	if strings.HasPrefix(r.URL.Path, "/api/") || strings.Contains(r.Header.Get("Accept"), "application/json") {
		apiError(w, code, msg)
		return
	}
	a.renderPage(w, r, "error", page{Title: a.tr(r, http.StatusText(code)), NoIndex: true, Status: code, Data: map[string]any{"Code": code, "Message": msg}})
}

func (a *App) serverError(w http.ResponseWriter, r *http.Request, err error) {
	a.log.Error("server error", "path", r.URL.Path, "err", err)
	a.fail(w, r, http.StatusInternalServerError, a.tr(r, "Something went wrong on our side. Please try again in a moment."))
}

func (a *App) favicon(w http.ResponseWriter, r *http.Request) {
	r.URL.Path = "/static/img/logo.svg"
	w.Header().Set("Content-Type", "image/svg+xml")
	a.static.ServeHTTP(w, r)
}

// metrics serves Prometheus-style counters to the server itself only.
func (a *App) metrics(w http.ResponseWriter, r *http.Request) {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if ip, err := netip.ParseAddr(host); err != nil || !ip.IsLoopback() || r.Header.Get("X-Forwarded-For") != "" {
		a.notFound(w, r)
		return
	}
	a.writeMetrics(w, r)
}

func (a *App) writeMetrics(w http.ResponseWriter, r *http.Request) {
	s := a.db.Stats(r.Context())
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	fmt.Fprintf(w, "pixelhop_images %d\npixelhop_bytes %d\npixelhop_views %d\npixelhop_users %d\npixelhop_albums %d\npixelhop_open_reports %d\n",
		s.Images, s.Bytes, s.Views, s.Users, s.Albums, s.OpenReports)
	for tool, n := range a.db.Usage(r.Context(), 1) {
		fmt.Fprintf(w, "pixelhop_tool_runs_today{tool=%q} %d\n", tool, n)
	}
}

func (a *App) robots(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain")
	fmt.Fprintf(w, "User-agent: *\nDisallow: /admin\nDisallow: /dashboard\nDisallow: /settings\nDisallow: /delete/\nDisallow: /api/\n\nSitemap: %s/sitemap.xml\n", a.cfg.BaseURL)
}

// ---- formatting ----

func humanBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	v := float64(b) / float64(div)
	if v >= 100 {
		return fmt.Sprintf("%.0f %cB", v, "KMGTPE"[exp])
	}
	return fmt.Sprintf("%.1f %cB", v, "KMGTPE"[exp])
}

func humanDims(w, h int) string { return fmt.Sprintf("%d × %d", w, h) }

// wallTile is one square of the picture that comes apart on the home page: its
// column and row, and d in [0,1) which decides when it falls (a fixed
// permutation when 37 and cols*rows share no factor, the same on every visit).
type wallTile struct {
	C, R int
	D    float64
}

func wallTiles(cols, rows int) []wallTile {
	tiles := make([]wallTile, 0, cols*rows)
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			i := r*cols + c
			tiles = append(tiles, wallTile{C: c, R: r, D: float64((i*37+11)%(cols*rows)) / float64(cols*rows)})
		}
	}
	return tiles
}

// uiClean reports whether the visitor chose the optional "Clean" interface style.
// The cookie hop_ui is written by script and shared across *.hel.ink; any value but "clean" means the default HOP look.
func uiClean(r *http.Request) bool {
	c, err := r.Cookie("hop_ui")
	return err == nil && c.Value == "clean"
}
