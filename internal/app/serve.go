package app

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"rsc.io/qr"

	"github.com/navi-crwn/pixelhop/internal/db"
	"github.com/navi-crwn/pixelhop/internal/netsafe"
	"github.com/navi-crwn/pixelhop/internal/storage"
)

// lookup finds a live image, or writes the right error page.
func (a *App) lookup(w http.ResponseWriter, r *http.Request, id string, page bool) *db.Image {
	if !validID(id) {
		a.notFound(w, r)
		return nil
	}
	im, err := a.db.Image(r.Context(), id)
	switch {
	case errors.Is(err, db.ErrNotFound) || (err == nil && im.ExpiresAt > 0 && im.ExpiresAt <= time.Now().Unix()):
		a.notFound(w, r)
		return nil
	case err != nil:
		a.serverError(w, r, err)
		return nil
	case im.Hidden && !(currentUser(r) != nil && currentUser(r).IsAdmin()):
		w.Header().Set("Cache-Control", "private, no-store") // it may come back
		if im.HiddenReason == "trash" {
			// Put in the trash by its owner, not taken down: a plain 404 for everyone else. The owner is sent
			// to the trash, where the file can be restored, and still gets the file itself (the trash page
			// shows its thumbnail).
			if u := currentUser(r); u != nil && im.UserID.Valid && im.UserID.Int64 == u.ID {
				if !page {
					return im
				}
				http.Redirect(w, r, "/dashboard/trash", http.StatusSeeOther)
				return nil
			}
			if page {
				a.notFound(w, r)
			} else {
				http.Error(w, a.tr(r, "not found"), http.StatusNotFound)
			}
			return nil
		}
		if page {
			a.fail(w, r, http.StatusUnavailableForLegalReasons, a.tr(r, "This image was removed by the moderators."))
		} else {
			http.Error(w, a.tr(r, "removed"), http.StatusUnavailableForLegalReasons)
		}
		return nil
	}
	return im
}

// serveFull sends /i/{id}.{ext}.
func (a *App) serveFull(w http.ResponseWriter, r *http.Request) {
	id, _, _ := strings.Cut(r.PathValue("file"), ".")
	im := a.lookup(w, r, id, false)
	if im == nil || !a.fileAllowed(w, r, im) {
		return
	}
	if a.transformRequested(r) && im.IsImage() {
		a.serveTransformed(w, r, im)
		return
	}
	if r.Header.Get("Range") == "" && r.Header.Get("Sec-Fetch-Dest") != "image" {
		// Direct hits (not <img> on our own pages) count as views too.
		a.countView(r, im)
	}
	a.sendObject(w, r, im, im.KeyFull, im.Mime)
}

func (a *App) serveThumb(w http.ResponseWriter, r *http.Request) {
	id, _, _ := strings.Cut(r.PathValue("file"), ".")
	im := a.lookup(w, r, id, false)
	if im == nil || !a.fileAllowed(w, r, im) {
		return
	}
	mime := "image/jpeg"
	if strings.HasSuffix(im.KeyThumb, ".png") {
		mime = "image/png"
	} else if strings.HasSuffix(im.KeyThumb, ".webp") {
		mime = "image/webp"
	}
	a.sendObject(w, r, im, im.KeyThumb, mime)
}

// serveLegacy keeps PixelHop 2 links (/i/2026/08/27/name_AbC123_original.webp) working.
func (a *App) serveLegacy(w http.ResponseWriter, r *http.Request) {
	file := r.PathValue("file")
	base, _, _ := strings.Cut(file, ".")
	i := strings.LastIndexByte(base, '_')
	if i < 0 {
		a.notFound(w, r)
		return
	}
	id, size := base[:i], base[i+1:]
	im := a.lookup(w, r, id, false)
	if im == nil || !a.fileAllowed(w, r, im) {
		return
	}
	if size == "thumb" || size == "medium" {
		a.sendObject(w, r, im, im.KeyThumb, "")
		return
	}
	a.sendObject(w, r, im, im.KeyFull, im.Mime)
}

// publicRedirectAllowed reports whether the file may be sent to its public CDN
// address. Anything that needs a password, is private, expires or carries a
// warning or is hidden stays behind the app: the CDN address has no such checks.
func (a *App) publicRedirectAllowed(r *http.Request, im *db.Image) bool {
	return !im.Hidden && !im.Locked() && im.ExpiresAt == 0 && !r.URL.Query().Has("download") && !a.mediaHasWarning(r, im)
}

// ownsItsObject reports whether no other row stores the same file. A file several uploads share has the
// public address of the first uploader's link id in its name; sending anyone else's visitors there would
// hand out that id, so those are served by the app. When it cannot be told, the app serves it too.
func (a *App) ownsItsObject(r *http.Request, im *db.Image) bool {
	n, err := a.db.CountKeyRefs(r.Context(), im.KeyFull)
	return err == nil && n <= 1
}

// setImageCache lets browsers and CDNs keep a copy of a public file but makes them ask before they use it: a
// file that is deleted, made private, locked, marked or taken down is gone at the next look, and one that is
// still there costs a 304. A file with a gate is not kept at all.
func (a *App) setImageCache(w http.ResponseWriter, r *http.Request, im *db.Image) {
	if im.Hidden || im.Locked() || a.mediaHasWarning(r, im) {
		w.Header().Set("Cache-Control", "private, no-store")
		return
	}
	w.Header().Set("Cache-Control", "public, no-cache")
}

// keyETag names the content under a storage key. What is stored under a key never changes (an optimised video
// gets a new one), so this is known without asking the storage.
func keyETag(key string) string {
	sum := sha256.Sum256([]byte(key))
	return `"` + hex.EncodeToString(sum[:12]) + `"`
}

// etagMatches reads an If-None-Match header (a list, possibly marked weak by a proxy that compresses).
func etagMatches(header, etag string) bool {
	for _, v := range strings.Split(header, ",") {
		if v = strings.TrimPrefix(strings.TrimSpace(v), "W/"); v == etag || v == "*" {
			return true
		}
	}
	return false
}

func (a *App) sendObject(w http.ResponseWriter, r *http.Request, im *db.Image, key, mime string) {
	b := a.backends[im.Backend]
	if b == nil {
		a.notFound(w, r)
		return
	}
	h := w.Header()
	// Images can never run script, even if someone smuggles markup in.
	if im.Kind() == "pdf" && key == im.KeyFull {
		// Browsers refuse to show PDFs inside a sandbox; their viewer runs apart from the page.
		h.Set("Content-Security-Policy", "default-src 'none'; object-src 'self'; plugin-types application/pdf")
		h.Set("X-Content-Type-Options", "nosniff")
	} else if im.Kind() == "video" && key == im.KeyFull {
		// Opened on its own, a video is played by the browser's media page, which
		// obeys this policy: default-src 'none' alone would block the video itself.
		h.Set("Content-Security-Policy", "default-src 'none'; media-src 'self'; style-src 'unsafe-inline'; sandbox")
	} else {
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	}
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	h.Set("Access-Control-Allow-Origin", "*")
	h.Del("X-Frame-Options")
	h.Set("X-Robots-Tag", "noindex") // no shared image is ever in a search index (Google Images reads files directly)
	a.setImageCache(w, r, im)
	if mime != "" {
		h.Set("Content-Type", mime)
	}
	if r.URL.Query().Has("download") {
		name := im.ID + "." + im.Ext
		h.Set("Content-Disposition", `attachment; filename="`+name+`"`)
	}

	if s3, ok := b.(*storage.S3); ok && a.publicRedirectAllowed(r, im) && a.ownsItsObject(r, im) {
		if pub := s3.PublicURL(key); pub != "" {
			http.Redirect(w, r, pub, http.StatusFound)
			return
		}
	}
	if fs, ok := b.(storage.FileServer); ok {
		if err := fs.ServeFile(w, r, key); err != nil {
			a.missingObject(w, r, im, err)
		}
		return
	}
	etag := keyETag(key)
	h.Set("ETag", etag)
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		h.Del("Content-Type")
		w.WriteHeader(http.StatusNotModified)
		return
	}
	rng := r.Header.Get("Range")
	if cond := r.Header.Get("If-Range"); cond != "" && cond != etag {
		rng = "" // the part they have is of something else: send the whole file
	}
	obj, err := b.Get(r.Context(), key, rng)
	if err != nil {
		h.Del("ETag")
		a.missingObject(w, r, im, err)
		return
	}
	defer obj.Body.Close()
	if mime == "" && obj.ContentType != "" {
		h.Set("Content-Type", obj.ContentType)
	}
	if obj.Size >= 0 {
		h.Set("Content-Length", strconv.FormatInt(obj.Size, 10))
	}
	if obj.LastModified != "" {
		h.Set("Last-Modified", obj.LastModified)
	}
	h.Set("Accept-Ranges", "bytes")
	if obj.Status == http.StatusPartialContent {
		h.Set("Content-Range", obj.ContentRange)
	}
	w.WriteHeader(obj.Status)
	if r.Method != http.MethodHead {
		io.Copy(w, obj.Body)
	}
}

func (a *App) missingObject(w http.ResponseWriter, r *http.Request, im *db.Image, err error) {
	if !errors.Is(err, storage.ErrNotFound) {
		a.log.Error("storage", "id", im.ID, "err", err)
		http.Error(w, a.tr(r, "storage unavailable"), http.StatusBadGateway)
		return
	}
	http.Error(w, a.tr(r, "not found"), http.StatusNotFound)
}

// ---- pages ----

type viewData struct {
	Removed    []string // what metadata was stripped, in words
	Owner      *owner
	Image      *db.Image
	Album      *db.Album
	Siblings   []*db.Image
	Mine       bool   // the viewer may rename/delete/list it
	Tags       string // the file's tags, for the edit form
	Optimizing bool   // a video still being shrunk in the background
	Links      links
	GatePassed bool
}

type links struct {
	Page, Direct, Thumb, Markdown, HTML, BBCode, Download string
}

func (a *App) linksFor(im *db.Image) links {
	page := a.pageURL(im.ID)
	direct := a.directURL(im)
	alt := im.Alt
	if alt == "" {
		alt = im.Title
	}
	return links{
		Page: page, Direct: direct, Thumb: a.thumbURL(im), Download: direct + "?download",
		Markdown: "![" + mdEscape(alt) + "](" + direct + ")",
		HTML:     `<a href="` + page + `"><img src="` + direct + `" alt="` + htmlAttr(alt) + `" width="` + strconv.Itoa(im.Width) + `" height="` + strconv.Itoa(im.Height) + `"></a>`,
		BBCode:   "[url=" + page + "][img]" + direct + "[/img][/url]",
	}
}

// previewURL is the picture for link previews: the image, or a video's poster / a PDF's first page.
func (a *App) previewURL(im *db.Image) string {
	if im.IsImage() {
		return a.directURL(im)
	}
	return a.thumbURL(im)
}

func (a *App) directURL(im *db.Image) string { return a.cfg.LinkURL + "/i/" + im.ID + "." + im.Ext }
func (a *App) thumbURL(im *db.Image) string {
	ext := im.KeyThumb[strings.LastIndexByte(im.KeyThumb, '.')+1:]
	if strings.Contains(ext, "/") || len(ext) > 5 {
		ext = "jpg"
	}
	return a.cfg.LinkURL + "/t/" + im.ID + "." + ext
}

func mdEscape(s string) string { return strings.NewReplacer("[", `\[`, "]", `\]`).Replace(s) }
func htmlAttr(s string) string {
	return strings.NewReplacer("&", "&amp;", `"`, "&quot;", "<", "&lt;", ">", "&gt;").Replace(s)
}

func (a *App) view(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	// PixelHop 2 page links sometimes carried an extension or size suffix.
	id = strings.TrimSuffix(id, ".php")
	im := a.lookup(w, r, id, true)
	if im == nil {
		return
	}
	if !im.Private && a.toLinkHost(w, r) {
		return
	}
	if !a.canSee(r, im) {
		if im.Private {
			if a.toApp(w, r) { // its owner may be signed in there
				return
			}
			a.notFound(w, r)
		} else {
			a.renderLocked(w, r, im, "")
		}
		return
	}
	u := currentUser(r)
	mine := u != nil && (im.UserID.Int64 == u.ID || u.IsAdmin())
	if im.AlbumID.Valid && !mine {
		if al, err := a.db.Album(r.Context(), im.AlbumID.String); err == nil && al.HasWarning() && !a.hasAlbumGatePassed(r, al.ID) {
			http.Redirect(w, r, a.albumURL(al.ID), http.StatusSeeOther)
			return
		}
	}
	a.countView(r, im)
	gatePassed := !im.HasWarning() || a.hasGatePassed(r, im.ID) || mine
	d := viewData{Image: im, Links: a.linksFor(im), Mine: mine, GatePassed: gatePassed,
		Owner: a.ownerOf(r.Context(), im.UserID), Optimizing: im.Kind() == "video" && a.db.MediaJobPending(r.Context(), im.ID)}
	if mine {
		d.Tags = strings.Join(a.db.ImageTags(r.Context(), im.ID), ", ")
	}
	for _, k := range removedList(im.Stripped) {
		d.Removed = append(d.Removed, a.tr(r, k))
	}
	if im.AlbumID.Valid {
		if al, err := a.db.Album(r.Context(), im.AlbumID.String); err == nil {
			d.Album = al
			// The strip holds 50 files; in a bigger album it is the part around this one.
			siblings, _, _ := a.db.Images(r.Context(), db.ImageQuery{AlbumID: al.ID, Sort: "album", Limit: 50, Offset: max(a.db.AlbumOffset(r.Context(), im)-25, 0)})
			for _, sibling := range siblings {
				if !sibling.Hidden && a.canSee(r, sibling) && (mine || !sibling.HasWarning()) && (sibling.ExpiresAt == 0 || sibling.ExpiresAt > time.Now().Unix()) {
					d.Siblings = append(d.Siblings, sibling)
				}
			}
		}
	}
	title := im.Title
	if title == "" {
		title = im.ID
	}
	sharedOn := " · " + a.tr(r, "og.shared_on", "site", a.cfg.SiteName)
	desc := humanDims(im.Width, im.Height) + " · " + humanBytes(im.Size) + sharedOn
	switch im.Kind() {
	case "video":
		desc = a.tr(r, "og.video") + " · " + desc
	case "pdf":
		desc = "PDF · " + humanBytes(im.Size) + sharedOn
	}
	if d.Owner != nil {
		desc = a.tr(r, "og.shared_by", "name", d.Owner.Name) + " · " + desc
	}
	og := a.directURL(im)
	if !im.IsImage() {
		og = a.thumbURL(im)
	}
	if im.Locked() || a.mediaHasWarning(r, im) {
		og = "" // previews of locked or adult images show no picture
	}
	if im.IsAdult() {
		desc = a.tr(r, "og.adult") + sharedOn
	}
	a.renderPage(w, r, "view", page{Title: title, Canon: a.pageURL(im.ID), Data: d, OGImage: og, OGType: "image", Desc: desc,
		// Shared images are never in a search index (owner decision, no opt-in); link previews (og tags) still work.
		NoIndex: true})
}

// legacyResult serves PixelHop 2's upload result links (/result?id=a,b,c):
// one image redirects to its page, several are shown like an album.
func (a *App) legacyResult(w http.ResponseWriter, r *http.Request) {
	var ims []*db.Image
	now := time.Now().Unix()
	for _, id := range strings.FieldsFunc(r.URL.Query().Get("id"), func(c rune) bool { return c == ',' || c == ' ' }) {
		if len(ims) >= 50 || !validID(id) {
			continue
		}
		if im, err := a.db.Image(r.Context(), id); err == nil && !im.Hidden && (im.ExpiresAt == 0 || im.ExpiresAt > now) && a.canSee(r, im) && !a.mediaHasWarning(r, im) {
			ims = append(ims, im)
		}
	}
	switch len(ims) {
	case 0:
		a.notFound(w, r)
	case 1:
		http.Redirect(w, r, "/"+ims[0].ID, http.StatusMovedPermanently)
	default:
		title := a.tr(r, "dash.n_files", "n", len(ims))
		a.renderPage(w, r, "album", page{Title: title, OGImage: a.previewURL(ims[0]), NoIndex: true,
			Desc: title + " · " + a.tr(r, "og.shared_on", "site", a.cfg.SiteName),
			Data: albumData{Album: &db.Album{Title: title, CreatedAt: ims[0].CreatedAt}, Images: ims, Total: len(ims), Link: a.cfg.BaseURL + r.URL.RequestURI(), GatePassed: true}})
	}
}

type albumData struct {
	By         *owner
	Album      *db.Album
	Images     []*db.Image // the part shown now
	Total      int         // how many files this person can see in the album
	More       moreLink
	Owner      bool
	Own        bool // the person looking is the album's owner (not just a moderator): they get a link back to My albums
	Link       string
	GatePassed bool
	NoEmbed    bool // the owner does not let other sites show their images: no embed code
	ZipFiles   int  // how many files "Download all (ZIP)" would hold for this person (0: no button)
}

func (a *App) album(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID(id) {
		a.notFound(w, r)
		return
	}
	al, err := a.db.Album(r.Context(), id)
	if err != nil {
		a.notFound(w, r)
		return
	}
	ims, _, err := a.db.Images(r.Context(), db.ImageQuery{AlbumID: id, Sort: "album", All: true})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	live := make([]*db.Image, 0, len(ims))
	now := time.Now().Unix()
	for _, im := range ims {
		if !im.Hidden && (im.ExpiresAt == 0 || im.ExpiresAt > now) && a.canSee(r, im) {
			live = append(live, im)
		}
	}
	// An album with nothing to show is still an album: its owner gets an empty
	// state with "Add files", everyone else a plain "no files yet" page (not
	// the 404 that talked about an expired image).
	if len(live) == 0 && a.toApp(w, r) {
		return
	}
	if a.toLinkHost(w, r) {
		return
	}
	u := currentUser(r)
	title := al.Title
	if title == "" {
		title = a.tr(r, "dash.n_files", "n", len(live))
	}
	by := a.ownerOf(r.Context(), al.UserID)
	mine := u != nil && (al.UserID.Int64 == u.ID || u.IsAdmin())
	gatePassed := !al.HasWarning() || a.hasAlbumGatePassed(r, al.ID) || mine
	og, desc := "", a.albumDesc(r, len(live), by)
	if len(live) > 0 {
		cover := live[0]
		for _, im := range live {
			if im.ID == al.CoverID {
				cover = im
			}
		}
		og = a.previewURL(cover)
		if cover.HasWarning() {
			og = ""
			desc = a.tr(r, "Content warning") + " · " + a.tr(r, "og.shared_on", "site", a.cfg.SiteName)
		}
	}
	if al.HasWarning() {
		og = ""
		desc = a.tr(r, "Content warning") + " · " + a.tr(r, "og.shared_on", "site", a.cfg.SiteName)
	}
	shown, more := showUpTo(r, live, albumPage)
	a.renderPage(w, r, "album", page{Title: title, Canon: a.albumURL(al.ID), OGImage: og,
		Desc: desc, NoIndex: true, // albums are never in a search index either
		Data: albumData{Album: al, Images: shown, Total: len(live), More: more, Link: a.albumURL(al.ID), Owner: mine, Own: u != nil && al.UserID.Valid && al.UserID.Int64 == u.ID, By: by, GatePassed: gatePassed,
			NoEmbed:  al.UserID.Valid && a.db.BlockHotlinks(r.Context(), al.UserID.Int64),
			ZipFiles: len(a.albumZipFiles(r, al, live))}})
}

// qr draws a QR code that opens the image page; ?a=1 points at an album.
func (a *App) qr(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSuffix(r.PathValue("id"), ".png")
	if !validID(id) {
		a.notFound(w, r)
		return
	}
	target := a.pageURL(id)
	if r.URL.Query().Has("a") {
		target = a.albumURL(id)
	}
	code, err := qr.Encode(target, qr.M)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	code.Scale = 8
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Write(code.PNG())
}

// ---- deleting with the guest's secret link ----

func (a *App) tokenImage(w http.ResponseWriter, r *http.Request) *db.Image {
	im := a.lookup(w, r, r.PathValue("id"), true)
	if im == nil {
		return nil
	}
	if im.OwnerToken == "" || hashToken(r.PathValue("token")) != im.OwnerToken {
		a.fail(w, r, http.StatusForbidden, a.tr(r, "This delete link isn't valid."))
		return nil
	}
	return im
}

func (a *App) deleteConfirm(w http.ResponseWriter, r *http.Request) {
	if im := a.tokenImage(w, r); im != nil {
		a.render(w, r, "delete", "Delete image", im)
	}
}

func (a *App) deleteWithToken(w http.ResponseWriter, r *http.Request) {
	im := a.tokenImage(w, r)
	if im == nil {
		return
	}
	if err := a.removeImage(r.Context(), im); err != nil {
		a.serverError(w, r, err)
		return
	}
	if strings.Contains(r.Header.Get("Accept"), "application/json") {
		apiOK(w, map[string]any{"deleted": im.ID})
		return
	}
	a.render(w, r, "deleted", "Deleted", nil)
}

var reportReasons = map[string]bool{"nsfw": true, "illegal": true, "privacy": true, "copyright": true, "spam": true, "other": true}

func (a *App) report(w http.ResponseWriter, r *http.Request) {
	im := a.lookup(w, r, r.PathValue("id"), true)
	if im == nil {
		return
	}
	reason := r.FormValue("reason")
	if !reportReasons[reason] {
		apiError(w, http.StatusBadRequest, a.tr(r, "pick a reason"))
		return
	}
	ip := clientIP(r)
	if !a.limits.allow("report:"+limitKey(ip), 10, time.Hour) || a.db.RecentReport(r.Context(), im.ID, ip) {
		apiOK(w, map[string]any{"reported": true}) // say thanks either way; don't help flooders
		return
	}
	if err := a.db.InsertReport(r.Context(), &db.Report{ImageID: im.ID, Reason: reason, Note: netsafe.ScrubNoteKeys(trim(r.FormValue("note"), 1000)), IP: ip}); err != nil {
		apiError(w, http.StatusInternalServerError, a.tr(r, "couldn't save the report"))
		return
	}
	apiOK(w, map[string]any{"reported": true})
}

func (a *App) albumDesc(r *http.Request, n int, by *owner) string {
	desc := a.tr(r, "og.album", "n", n, "site", a.cfg.SiteName)
	if by != nil {
		desc += " · " + a.tr(r, "og.shared_by", "name", by.Name)
	}
	return desc
}

// fileAllowed stops private and password-protected files for visitors who
// may not see them (404 for private, 403 for "needs a password").
func (a *App) fileAllowed(w http.ResponseWriter, r *http.Request, im *db.Image) bool {
	if im.UserID.Valid && a.hotlinkRefused(w, r, im.UserID.Int64, false) {
		http.Error(w, a.tr(r, "The owner does not allow this image to be shown on other websites."), http.StatusForbidden)
		return false
	}
	if a.canSee(r, im) {
		if u := currentUser(r); u != nil && (im.UserID.Int64 == u.ID || u.IsAdmin()) {
			return true
		}
		if im.AlbumID.Valid {
			al, err := a.db.Album(r.Context(), im.AlbumID.String)
			if err != nil {
				http.Error(w, a.tr(r, "album unavailable"), http.StatusForbidden)
				return false
			}
			if al.HasWarning() && !a.hasAlbumGatePassed(r, al.ID) {
				w.Header().Set("Cache-Control", "private, no-store")
				http.Redirect(w, r, a.albumURL(al.ID), http.StatusSeeOther)
				return false
			}
		}
		if im.HasWarning() && !a.hasGatePassed(r, im.ID) {
			w.Header().Set("Cache-Control", "private, no-store")
			http.Redirect(w, r, a.pageURL(im.ID), http.StatusSeeOther)
			return false
		}
		return true
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if im.Private {
		http.Error(w, a.tr(r, "not found"), http.StatusNotFound)
	} else {
		http.Error(w, a.tr(r, "this image is password protected"), http.StatusForbidden)
	}
	return false
}

func (a *App) mediaHasWarning(r *http.Request, im *db.Image) bool {
	if im.HasWarning() {
		return true
	}
	if im.AlbumID.Valid {
		al, err := a.db.Album(r.Context(), im.AlbumID.String)
		return err != nil || al.HasWarning()
	}
	return false
}

func gateCookieName(id string) string {
	return "hop_gate_ph_" + id
}

func validWarning(value string) bool {
	return value == "none" || value == "sensitive" || value == "adult"
}

func albumGateCookieName(id string) string {
	return "hop_gate_pha_" + id
}

func (a *App) hasGatePassed(r *http.Request, id string) bool {
	c, err := r.Cookie(gateCookieName(id))
	return err == nil && c.Value == "1"
}

func (a *App) hasAlbumGatePassed(r *http.Request, id string) bool {
	c, err := r.Cookie(albumGateCookieName(id))
	return err == nil && c.Value == "1"
}

func (a *App) gateConfirm(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	im := a.lookup(w, r, id, true)
	if im == nil {
		return
	}
	maxAge := 0
	if r.FormValue("remember") == "1" {
		maxAge = 86400
	}
	http.SetCookie(w, &http.Cookie{
		Name:     gateCookieName(im.ID),
		Value:    "1",
		Path:     "/",
		HttpOnly: true,
		Secure:   a.cfg.SecureCookies(),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAge,
	})
	// Back to the page on the host the form was posted to: the cookie above belongs to that host, and CSP
	// form-action blocks a redirect after a form post that leaves for another one.
	http.Redirect(w, r, "/"+im.ID, http.StatusSeeOther)
}

func (a *App) albumGateConfirm(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID(id) {
		a.notFound(w, r)
		return
	}
	al, err := a.db.Album(r.Context(), id)
	if err != nil {
		a.notFound(w, r)
		return
	}
	maxAge := 0
	if r.FormValue("remember") == "1" {
		maxAge = 86400
	}
	http.SetCookie(w, &http.Cookie{
		Name:     albumGateCookieName(al.ID),
		Value:    "1",
		Path:     "/",
		HttpOnly: true,
		Secure:   a.cfg.SecureCookies(),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAge,
	})
	http.Redirect(w, r, "/a/"+al.ID, http.StatusSeeOther) // same host as the form, see gateConfirm
}
