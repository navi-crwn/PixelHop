// Package app is PixelHop's web server: pages, the JSON API, image delivery
// and the signed admin API, all served from one process.
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/navi-crwn/pixelhop/internal/config"
	"github.com/navi-crwn/pixelhop/internal/db"
	"github.com/navi-crwn/pixelhop/internal/hop"
	"github.com/navi-crwn/pixelhop/internal/i18n"
	"github.com/navi-crwn/pixelhop/internal/imaging"
	"github.com/navi-crwn/pixelhop/internal/storage"
	"github.com/navi-crwn/pixelhop/web"
)

// Version is set by the build (see the Makefile and the Dockerfile).
var Version = "dev"

type App struct {
	hotlinks hotlinkCache
	cfg      *config.Config
	db       *db.DB
	store    storage.Backend // where new uploads go
	backends map[string]storage.Backend
	pages    *pages
	limits   *limiter
	views    *seen
	log      *slog.Logger
	static   http.Handler
	bans     banList

	mediaQueue chan string // videos waiting to be optimised
	chunks     *chunkStore // uploads that arrive in pieces

	hopNonces hop.Nonces // signed admin API: each request works once
	started   time.Time
	// What one person's uploads may take at once, so that nobody holds up the others (storage_pressure.go).
	sending    turns[string]   // requests with a file in progress
	guests     turns[string]   // from "how many files today" to "this one is counted"
	quota      turns[int64]    // from "how much is used" to "this file is stored"
	files      *imaging.Budget // bytes of files held in memory
	converting *imaging.Budget // photos the AI service is turning into JPEG
	tooling    turns[string]   // one server tool at a time for each member
	toolFiles  *imaging.Budget // bytes of pictures on their way to the server tools
	// shareMu orders "find the picture to share, then add the row that points at it" (an upload) against
	// "count who points at a file, delete it, delete the row" (a removal), so a file is never deleted under a
	// row that has just been given its address.
	shareMu sync.Mutex
	// hopMediaSlots bounds the /hop/media bodies held in memory before their signature is checked.
	hopMediaSlots hopSlots
	space         func(string) (int64, int64)
	famAnn        famAnnCache  // the hub's family announcement, kept five minutes
	famReg        famRegCache  // the hub's app registry, for the family menus (family_registry.go)
	annClient     *http.Client // replaced in tests
	hubKeys       *hubKeys     // what the hub said about HOP ID keys (hopkeys.go)
	hubUp         func() bool  // is HEL.ink reachable (cached); replaced in tests
}

func New(cfg *config.Config, d *db.DB, log *slog.Logger) (*App, error) {
	a := &App{cfg: cfg, db: d, log: log, limits: newLimiter(), views: newSeen(time.Hour),
		mediaQueue: make(chan string, 256), chunks: openChunks(filepath.Join(cfg.DataDir, "uploads")), hubKeys: newHubKeys(), started: time.Now()}
	a.space = diskSpace
	a.sending.atOnce = sendingAtOnce
	a.files = imaging.NewBudget(fileMemory)
	a.converting = imaging.NewBudget(2)
	a.toolFiles = imaging.NewBudget(toolMemory)
	if cfg.SSOEnabled() {
		a.hubUp = newHubProbe(cfg.HelinkURL).Up
	}

	var err error
	if a.backends, a.store, err = openBackends(cfg); err != nil {
		return nil, err
	}

	a.backfillUsernames(context.Background())
	if err := d.TidyTags(context.Background()); err != nil {
		return nil, fmt.Errorf("tidy tags: %w", err)
	}
	if a.pages, err = loadPages(a); err != nil {
		return nil, err
	}
	static, _ := fs.Sub(web.Static, "static")
	a.static = http.StripPrefix("/static/", cacheForever(http.FileServerFS(static)))
	return a, nil
}

// openBackends returns the places files can be in, and the one new files go to.
func openBackends(cfg *config.Config) (map[string]storage.Backend, storage.Backend, error) {
	local, err := storage.NewLocal(cfg.DataDir + "/images")
	if err != nil {
		return nil, nil, err
	}
	backends := map[string]storage.Backend{"local": local, "remote": storage.NewRemote()}
	if cfg.Storage != "s3" {
		return backends, local, nil
	}
	s3 := storage.NewS3(cfg.S3)
	backends["s3"] = s3
	return backends, s3, nil
}

func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()

	// pages
	mux.HandleFunc("GET /{$}", a.home)
	mux.HandleFunc("GET /tools", a.tools)
	mux.HandleFunc("GET /tools/batch", a.batch)
	mux.HandleFunc("GET /docs", a.docs)
	mux.HandleFunc("GET /help", a.help)
	mux.HandleFunc("GET /legal", a.legal)
	mux.HandleFunc("GET /about", a.about)
	mux.HandleFunc("GET /changelog", a.changelog)
	mux.HandleFunc("GET /features", a.features)
	mux.HandleFunc("GET /faq", a.faq)
	mux.HandleFunc("GET /contact", a.contact)
	mux.HandleFunc("GET /status", a.status)
	mux.HandleFunc("GET /a/{id}", a.album)
	mux.HandleFunc("GET /a/{id}/embed", a.albumEmbed)
	mux.HandleFunc("GET /a/{id}/download.zip", a.albumZip)
	mux.HandleFunc("GET /u/{username}", a.profile)
	mux.HandleFunc("GET /sitemap.xml", a.sitemap)
	mux.HandleFunc("GET /avatar/{id}", a.serveAvatar)
	mux.HandleFunc("GET /{id}", a.view)
	mux.HandleFunc("GET /result", a.legacyResult) // PixelHop 2 upload results: /result?id=a,b
	mux.HandleFunc("GET /delete/{id}/{token}", a.deleteConfirm)
	mux.HandleFunc("POST /delete/{id}/{token}", a.deleteWithToken)
	mux.HandleFunc("POST /report/{id}", a.report)
	mux.HandleFunc("POST /unlock/{id}", a.unlock)
	mux.HandleFunc("POST /gate/{id}", a.gateConfirm)
	mux.HandleFunc("POST /gate/a/{id}", a.albumGateConfirm)

	// image bytes
	mux.HandleFunc("GET /i/{file}", a.serveFull)
	mux.HandleFunc("GET /i/{y}/{m}/{d}/{file}", a.serveLegacy) // PixelHop 2 links
	mux.HandleFunc("GET /t/{file}", a.serveThumb)
	mux.HandleFunc("GET /qr/{id}", a.qr)
	mux.Handle("GET /static/", a.static)
	mux.HandleFunc("GET /tessdata/{file}", a.tessdata)
	mux.HandleFunc("GET /favicon.ico", a.favicon)
	mux.HandleFunc("GET /manifest.webmanifest", a.manifest)
	mux.HandleFunc("GET /sw.js", a.serviceWorker)
	mux.HandleFunc("GET /i18n/{lang}", a.catalogJS)
	mux.HandleFunc("POST /share", a.share)
	mux.HandleFunc("GET /uploaded", a.uploadedPage)
	mux.HandleFunc("GET /robots.txt", a.robots)
	mux.HandleFunc("GET /metrics", a.metrics)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })

	// accounts
	mux.HandleFunc("GET /login", a.loginPage)
	mux.HandleFunc("POST /login", a.login)
	mux.HandleFunc("GET /register", a.registerPage)
	mux.HandleFunc("POST /register", a.register)
	mux.HandleFunc("POST /logout", a.logout)
	mux.HandleFunc("GET /auth/helink", a.helinkStart)
	mux.HandleFunc("GET /auth/helink/callback", a.helinkCallback)
	mux.HandleFunc("GET /auth/helink/logout", a.helinkLogout)
	mux.HandleFunc("GET /auth/google", a.googleStart)
	mux.HandleFunc("GET /auth/google/callback", a.googleCallback)
	mux.HandleFunc("GET /auth/google-callback", a.googleCallback) // redirect URI used by PixelHop 2
	mux.HandleFunc("GET /auth/google-callback.php", a.googleCallback)

	// member area
	mux.HandleFunc("GET /dashboard", a.member(a.dashboard))
	mux.HandleFunc("POST /dashboard/download", a.member(a.downloadZip))
	mux.HandleFunc("POST /dashboard/claim", a.member(a.claimUploads))
	mux.HandleFunc("GET /dashboard/albums", a.member(a.myAlbums))
	mux.HandleFunc("GET /dashboard/trash", a.member(a.trashPage))
	mux.HandleFunc("POST /dashboard/trash/{id}/restore", a.member(a.trashRestore))
	mux.HandleFunc("POST /dashboard/trash/{id}/delete", a.member(a.trashDelete))
	mux.HandleFunc("POST /dashboard/trash/empty", a.member(a.trashEmpty))
	mux.HandleFunc("POST /dashboard/trash/restore-all", a.member(a.trashRestoreAll))
	mux.HandleFunc("GET /a/{id}/edit", a.member(a.editAlbum))
	mux.HandleFunc("POST /settings/webhooks", a.member(a.createWebhook))
	mux.HandleFunc("POST /settings/webhooks/{id}/delete", a.member(a.deleteWebhook))
	mux.HandleFunc("POST /settings/webhooks/test", a.member(a.testWebhook))
	mux.HandleFunc("GET /settings", a.member(a.settingsPage))
	mux.HandleFunc("POST /settings/profile", a.member(a.saveProfile))
	mux.HandleFunc("POST /settings/hotlinks", a.member(a.saveHotlinks))
	mux.HandleFunc("POST /settings/avatar", a.member(a.saveAvatar))
	mux.HandleFunc("POST /settings/avatar/delete", a.member(a.deleteAvatar))
	mux.HandleFunc("POST /settings/password", a.member(a.savePassword))
	mux.HandleFunc("POST /settings/sessions/revoke", a.member(a.revokeSessions))
	mux.HandleFunc("POST /settings/export", a.member(a.exportData))
	mux.HandleFunc("POST /settings/keys", a.member(a.createKey))
	mux.HandleFunc("POST /settings/keys/{id}/delete", a.member(a.deleteKey))
	mux.HandleFunc("GET /settings/sharex/{prefix}", a.member(a.sharexConfig))
	mux.HandleFunc("POST /settings/delete-account", a.member(a.deleteAccount))
	mux.HandleFunc("POST /settings/ack-warning", a.member(a.ackWarning))

	// The built-in admin pages are retired: moderation and settings happen
	// in the HOP control center through /hop/*. Admins who still open /admin
	// are sent there (or told where to go).
	mux.HandleFunc("GET /admin", a.admin(a.adminRetired))
	mux.HandleFunc("GET /admin/{rest...}", a.admin(a.adminRetired))

	// HOP App Protocol: signed calls from the control center and HOP ID
	a.hopRoutes(mux)

	// JSON API (session cookie or API key)
	mux.HandleFunc("POST /api/v1/upload", a.apiUpload)
	mux.HandleFunc("POST /api/v1/uploads", a.apiStartUpload)
	mux.HandleFunc("PUT /api/v1/uploads/{id}", a.apiPutChunk)
	mux.HandleFunc("POST /api/v1/uploads/{id}/finish", a.apiFinishUpload)
	mux.HandleFunc("POST /api/upload.php", a.apiUpload) // ShareX configs made for PixelHop 2
	mux.HandleFunc("GET /api/v1/images", a.apiImages)
	mux.HandleFunc("GET /api/v1/upload-status", a.uploadStatus)
	mux.HandleFunc("GET /api/v1/images/{id}", a.apiImage)
	mux.HandleFunc("PATCH /api/v1/images/{id}", a.apiUpdateImage)
	mux.HandleFunc("GET /api/v1/images/{id}/stats", a.apiImageStats)
	mux.HandleFunc("DELETE /api/v1/images/{id}", a.apiDeleteImage)
	mux.HandleFunc("POST /api/v1/images/{id}/restore", a.apiRestoreImage)
	mux.HandleFunc("GET /api/v1/me", a.apiMe)
	mux.HandleFunc("GET /api/v1/me/media", a.apiMyMedia)
	mux.HandleFunc("POST /api/me/reminders/dismiss", a.apiDismissReminder) // reminder cards (reminders.go)
	mux.HandleFunc("GET /api/v1/stats", a.apiStats)
	mux.HandleFunc("GET /api/v1/albums", a.apiAlbums)
	mux.HandleFunc("POST /api/v1/albums", a.apiCreateAlbum)
	mux.HandleFunc("GET /api/v1/albums/{id}", a.apiAlbum)
	mux.HandleFunc("PATCH /api/v1/albums/{id}", a.apiUpdateAlbum)
	mux.HandleFunc("DELETE /api/v1/albums/{id}", a.apiDeleteAlbum)
	mux.HandleFunc("GET /api/v1/users/{username}/images", a.apiPublicGallery)
	mux.HandleFunc("GET /oembed", a.oembed)
	mux.HandleFunc("POST /api/v1/tools/{tool}", a.apiAITool)

	// Pages and tool URLs from PixelHop 2.
	for from, to := range legacyPages {
		mux.Handle("GET "+from, http.RedirectHandler(to, http.StatusMovedPermanently))
	}

	mux.HandleFunc("GET /qr", a.qrMoved)

	mux.HandleFunc("/", a.notFound)

	var h http.Handler = mux
	h = a.storageGate(h)
	h = a.withUser(mux, h)
	h = a.withLinkHost(mux, h) // before withUser reads the session
	h = a.checkBan(h)
	h = csrf(h)
	h = securityHeaders(h)
	h = a.withIP(h)
	h = a.recoverer(h)
	h = compress(h)
	h = a.accessLog(h)
	return h
}

func (a *App) ctx() context.Context { return context.Background() }

// Run serves until ctx is cancelled, then drains in-flight requests.
func (a *App) Run(ctx context.Context) error {
	if os.Getenv("GOMEMLIMIT") == "" { // set, Go reads it by itself
		debug.SetMemoryLimit(imaging.GoLimit(a.cfg.MaxPixels))
	}
	if !videoTools() {
		a.log.Info("ffmpeg and ffprobe are not both installed: videos get no preview picture and are not made smaller")
	}
	if !have("gs") {
		a.log.Info("Ghostscript is not installed: PDFs get no preview picture and are not made smaller")
	}
	srv := &http.Server{
		Addr:              a.cfg.Addr,
		Handler:           a.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       5 * time.Minute, // big uploads on slow links
		WriteTimeout:      5 * time.Minute,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
	}
	go a.janitor(ctx)
	go a.flushViews(ctx)
	go a.mediaWorker(ctx)
	a.cleanTmp(true)
	go a.sweepTmp(ctx)
	go a.chunks.sweep(ctx)
	go func() {
		for range time.Tick(5 * time.Minute) {
			a.hubKeys.sweep()
		}
	}()
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	a.log.Info("PixelHop is running", "addr", a.cfg.Addr, "url", a.cfg.BaseURL, "storage", a.store.Name(), "version", Version)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		shut, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		err := srv.Shutdown(shut)
		a.db.FlushViews(shut)
		return err
	}
}

func cacheForever(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" { // versioned (?v=...) assets never change
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=3600")
		}
		h.ServeHTTP(w, r)
	})
}

// langCookie is the HOP family's language cookie: one choice for every app on
// *.hel.ink. oldLangCookie is where PixelHop kept it before; it is still read
// when hop_lang is absent.
const (
	langCookie    = "hop_lang"
	oldLangCookie = "pixel_lang"
)

// familyCookieDomain is the Domain for the family's preference cookies: hel.ink
// on hel.ink and its subdomains, none (host-only) anywhere else, so
// self-hosted copies and localhost keep working without any setting.
func familyCookieDomain(r *http.Request) string {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "hel.ink" || strings.HasSuffix(host, ".hel.ink") {
		return "hel.ink"
	}
	return ""
}

// setLangCookie remembers a language choice in hop_lang for the whole family:
// plain text, readable by scripts, a year long.
func (a *App) setLangCookie(w http.ResponseWriter, r *http.Request, code string) {
	domain := familyCookieDomain(r)
	http.SetCookie(w, &http.Cookie{
		Name:     langCookie,
		Value:    code,
		Path:     "/",
		Domain:   domain,
		MaxAge:   365 * 24 * 3600,
		Secure:   domain != "" || strings.HasPrefix(a.cfg.BaseURL, "https://"),
		SameSite: http.SameSiteLaxMode,
	})
}

// requestLang is the language a request asks for, in the family's order:
// ?lang= → hop_lang → PixelHop's old pixel_lang → English (Accept-Language is
// not used per owner decision). old reports that pixel_lang decided and hop_lang is absent.
func requestLang(r *http.Request) (code string, fromQuery, old bool) {
	if q, ok := i18n.Resolve(r.URL.Query().Get("lang")); ok {
		return q, true, false
	}
	family, err := r.Cookie(langCookie)
	if err == nil {
		if resolved, ok := i18n.Resolve(family.Value); ok {
			return resolved, false, false
		}
	}
	if c, err := r.Cookie(oldLangCookie); err == nil {
		if resolved, ok := i18n.Resolve(c.Value); ok {
			// Copied into hop_lang only when the family cookie is absent: one this app cannot read
			// (another app's newer value) is never overwritten from PixelHop's old store.
			return resolved, false, family == nil
		}
	}
	return i18n.Default, false, false
}

// locale determines the visitor's language (requestLang) and writes hop_lang
// when the choice is new: picked with ?lang=, or still only in pixel_lang.
func (a *App) locale(w http.ResponseWriter, r *http.Request) i18n.Locale {
	code, fromQuery, old := requestLang(r)
	if fromQuery || old {
		a.setLangCookie(w, r, code)
	}
	if !fromQuery {
		w.Header().Add("Vary", "Cookie")
	}
	return i18n.Locale{Lang: i18n.Get(code)}
}

// tr translates a message for the language of this request. The English text
// is its own key, so a message nobody translated yet still reads in English.
// It only reads the cookies and the ?lang= choice; render writes them.
// ctxLang carries the visitor's language in a request's context, for the code that stores an upload and has
// no *http.Request in hand but still words messages for the person.
type ctxLang struct{}

func withLang(r *http.Request) context.Context {
	code, _, _ := requestLang(r)
	return context.WithValue(r.Context(), ctxLang{}, code)
}

// trc is tr for code that only has the request's context (made with withLang).
func (a *App) trc(ctx context.Context, key string, kv ...any) string {
	code, _ := ctx.Value(ctxLang{}).(string)
	if code == "" {
		code = i18n.Default
	}
	return i18n.T(code, key, kv...)
}

func (a *App) tr(r *http.Request, key string, kv ...any) string {
	code, _, _ := requestLang(r)
	return i18n.T(code, key, kv...)
}

// browserKeys are the catalog keys the browser scripts use: every quoted
// string in web/static/js that is also a key of the English catalog. The
// pages send only these, not the whole catalog.
var browserKeys = sync.OnceValue(func() map[string]bool {
	lit := regexp.MustCompile(`'((?:[^'\\\n]|\\.)*)'`)
	keys := map[string]bool{}
	files, _ := fs.Glob(web.Static, "static/js/*.js")
	for _, f := range files {
		src, err := fs.ReadFile(web.Static, f)
		if err != nil {
			continue
		}
		for _, m := range lit.FindAllSubmatch(src, -1) {
			k := strings.NewReplacer(`\'`, `'`, `\\`, `\`).Replace(string(m[1]))
			for _, k := range []string{k, k + ".one"} { // the text for n = 1, see i18n.T
				if i18n.Known(k) {
					keys[k] = true
				}
			}
		}
	}
	return keys
})

func (a *App) catalogJS(w http.ResponseWriter, r *http.Request) {
	code, ok := i18n.Resolve(strings.TrimSuffix(r.PathValue("lang"), ".js"))
	if !ok {
		code = i18n.Default
	}
	cat := map[string]string{}
	for k, v := range i18n.Catalog(code) {
		if browserKeys()[k] {
			cat[k] = v
		}
	}
	b, _ := json.Marshal(cat)
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	fmt.Fprintf(w, "window.PIXEL_I18N = %s;\n", b)
}
