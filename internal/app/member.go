package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/navi-crwn/pixelhop/internal/db"
	"github.com/navi-crwn/pixelhop/internal/storage"
)

type dashData struct {
	Images  []*db.Image
	Total   int
	Page    int
	Pages   int
	Query   string
	Sort    string
	Used    int64
	Quota   int64
	Percent int
	Welcome bool
	Kind    string
	Sum     db.UserSummary
	Keys    int  // API keys made here
	HasKey  bool // one was made here, or a HOP ID key was used: the getting-started step is done
	Tag     string
	Tags    []db.TagCount
	// Reminders are the reminder cards due now, by key (reminders.go).
	Reminders map[string]bool
	Lib       libraryState // view, sort, filters and page size of "My files" (library.go)
	Albums    []db.AlbumRow
}

func (a *App) dashboard(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	q := r.URL.Query()
	pg, _ := strconv.Atoi(q.Get("page"))
	if pg < 1 {
		pg = 1
	}
	per, defPer := libraryPer(r)
	w.Header().Add("Vary", "Sec-CH-UA-Mobile, User-Agent") // the default page size depends on the device
	kind := q.Get("kind")
	if kind != "image" && kind != "video" && kind != "pdf" {
		kind = ""
	}
	sort, dir := q.Get("sort"), q.Get("dir")
	if !librarySorts[sort] {
		sort = ""
	}
	if dir != "asc" && dir != "desc" {
		dir = ""
	}
	albums, _ := a.db.Albums(r.Context(), u.ID)
	album := q.Get("album")
	tag := "" // tidied like the stored tags, so an old link (?tag=my-tag-) also marks its chip
	if t := db.CleanTags([]string{q.Get("tag")}); len(t) == 1 {
		tag = t[0]
	}
	iq := db.ImageQuery{UserID: u.ID, Search: q.Get("q"), Tag: tag, Sort: sort, Dir: dir, Kind: kind, Limit: per, Offset: (pg - 1) * per}
	if album == "none" {
		iq.NoAlbum = true
	} else if album != "" {
		iq.AlbumID = album
		known := false
		for _, al := range albums {
			known = known || al.ID == album
		}
		if !known {
			album, iq.AlbumID = "", ""
		}
	}
	ims, total, err := a.db.Images(r.Context(), iq)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	// A page past the end (an old link, ?page=999) shows the last page, not "no files yet".
	if pages := (total + per - 1) / per; pg > pages && pages > 0 {
		pg = pages
		iq.Offset = (pg - 1) * per
		if ims, total, err = a.db.Images(r.Context(), iq); err != nil {
			a.serverError(w, r, err)
			return
		}
	}
	used, _ := a.db.UserStorage(r.Context(), u.ID)
	d := dashData{Images: ims, Total: total, Page: pg, Pages: (total + per - 1) / per, Query: q.Get("q"), Sort: sort, Albums: albums,
		Lib:  libraryState{Kind: kind, Query: q.Get("q"), Sort: sort, Dir: dir, Tag: tag, Album: album, View: a.libraryView(w, r), Per: per, DefPer: defPer, Page: pg},
		Used: used, Quota: u.QuotaBytes, Welcome: q.Has("welcome"), Kind: kind, Sum: a.db.UserSummary(r.Context(), u.ID), Tag: tag, Tags: a.db.UserTags(r.Context(), u.ID)}
	if keys, _ := a.db.APIKeys(r.Context(), u.ID); keys != nil {
		d.Keys = len(keys)
	}
	d.HasKey = d.Keys > 0 || a.db.HubKeyUsed(r.Context(), u.ID)
	if u.QuotaBytes > 0 {
		d.Percent = int(min(100, used*100/u.QuotaBytes))
	}
	// The four getting-started steps, as the dashboard ticks them off.
	startOpen := d.Sum.Images+d.Sum.Videos+d.Sum.PDFs == 0 || d.Sum.Albums == 0 || !(u.ShowOwner && u.Username.Valid) || !d.HasKey
	d.Reminders = map[string]bool{remindStart: a.reminderDue(r, u, remindStart, startOpen, time.Now())}
	a.render(w, r, "dashboard", "Dashboard", d)
}

// settingsNotices are the confirmations Settings shows after a change. The
// link carries a short code, not the text, so nobody can put words on the page.
var settingsNotices = map[string]string{
	"profile":         "Profile saved.",
	"photo":           "Profile photo updated.",
	"photo-removed":   "Profile photo removed.",
	"password":        "Password changed. Other devices were signed out.",
	"google":          "You now sign in with Google. The password, API keys, webhooks and other sign-ins this account had are gone, because its email address had never been confirmed. You can set a new password and make new keys here.",
	"key-deleted":     "API key deleted.",
	"webhook-deleted": "Webhook deleted.",
	"webhook-test":    "Test sent; refresh in a few seconds to see the result.",
	"hotlinks":        "Embedding setting saved.",
	"sessions":        "Signed out on all your other devices.",
}

type settingsData struct {
	Webhooks         []db.Webhook
	NewWebhookSecret string
	Keys             []db.APIKey
	NewKey           string
	Notice           string
	Error            string
	HasPass          bool
	BlockHotlinks    bool
	Sessions         []sessionView
	Google           bool
	HubKeys          string // where a HOP ID account makes its keys ("" = here)
	Start            string // the tab a page that answers a form opens first ("" = the first tab)
}

// settingsStartTabs names, for each Settings form that is answered with a page instead of a
// redirect (a new key, a refusal), the tab it lives in: such an address has no #card, so the
// page itself says which tab to open.
var settingsStartTabs = map[string]string{
	"/settings/keys":           "api",
	"/settings/webhooks":       "api",
	"/settings/webhooks/test":  "api",
	"/settings/password":       "sessions",
	"/settings/delete-account": "delete",
}

func (a *App) settingsData(r *http.Request) settingsData {
	u := currentUser(r)
	keys, _ := a.db.APIKeys(r.Context(), u.ID)
	hooks, _ := a.db.Webhooks(r.Context(), u.ID)
	hubKeys := ""
	if a.hubOwnsProfile(u) {
		hubKeys = a.hubKeysURL()
	}
	return settingsData{HubKeys: hubKeys, Start: settingsStartTabs[r.URL.Path], Keys: keys, Webhooks: hooks, HasPass: u.PassHash != "", BlockHotlinks: a.db.BlockHotlinks(r.Context(), u.ID), Sessions: a.sessionViews(r), Google: u.GoogleID.Valid, Notice: a.tr(r, settingsNotices[r.URL.Query().Get("ok")])}
}

// newKeyCookie and newHookCookie carry a just-made API key or webhook secret from the form's redirect to
// the settings page, once: answering the POST with the page itself made a refresh create a second one.
const (
	newKeyCookie  = "ph_newkey"
	newHookCookie = "ph_newhook"
)

// showOnce hands secret to the settings page the browser is about to open.
func (a *App) showOnce(w http.ResponseWriter, name, secret string) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: secret, Path: "/settings", MaxAge: 300,
		HttpOnly: true, Secure: a.cfg.SecureCookies(), SameSite: http.SameSiteStrictMode})
}

// takeOnce reads what showOnce left and clears it ("" = nothing).
func (a *App) takeOnce(w http.ResponseWriter, r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/settings", MaxAge: -1, HttpOnly: true, Secure: a.cfg.SecureCookies()})
	return c.Value
}

// hubKeysURL is the page at HOP ID where keys are made, with the scope ShareX and scripts need ticked.
func (a *App) hubKeysURL() string { return a.cfg.HelinkURL + "/settings?scopes=pixel:upload#api" }

func (a *App) settingsPage(w http.ResponseWriter, r *http.Request) {
	d := a.settingsData(r)
	if key := a.takeOnce(w, r, newKeyCookie); len(key) > 9 {
		for _, k := range d.Keys { // only a key of this account
			if k.Prefix == key[:9] {
				d.NewKey, d.Start = key, "api"
			}
		}
	}
	if secret := a.takeOnce(w, r, newHookCookie); secret != "" {
		for _, h := range d.Webhooks { // only a webhook of this account
			if h.Secret == secret {
				d.NewWebhookSecret, d.Start = secret, "api"
			}
		}
	}
	a.render(w, r, "settings", "Settings", d)
}

func (a *App) savePassword(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	d := a.settingsData(r)
	cur, pw := r.FormValue("current"), r.FormValue("password")
	switch {
	case a.hubOwnsProfile(u): // the same test as the template that hides the form: the password belongs to the hub
		d.Error = a.tr(r, "Your password is managed in HOP ID, not here.")
	case u.PassHash != "" && !CheckPassword(u.PassHash, cur):
		d.Error = a.tr(r, "Your current password isn't right.")
	case len(pw) < 8 || len(pw) > 200:
		d.Error = a.tr(r, "Use 8 to 200 characters for your new password.")
	}
	if d.Error != "" {
		a.renderStatus(w, r, http.StatusBadRequest, "settings", "Settings", d)
		return
	}
	u.PassHash = HashPassword(pw)
	a.db.UpdateUser(r.Context(), u)
	// Sign out everywhere else, then start a fresh session here.
	a.db.DeleteUserSessions(r.Context(), u.ID)
	a.startSession(w, r, u)
	http.Redirect(w, r, "/settings?ok=password#sessions", http.StatusSeeOther)
}

func (a *App) createKey(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	name := trim(strings.TrimSpace(r.FormValue("name")), 40)
	if name == "" {
		name = "My key"
	}
	refuse := func(msg string) {
		d := a.settingsData(r)
		d.Error = msg
		a.render(w, r, "settings", "Settings", d)
	}
	if a.hubOwnsProfile(u) { // the same test as the page that shows the button to HOP ID instead of the form
		refuse(a.tr(r, "New API keys are made at HOP ID, not here."))
		return
	}
	key := "ph_" + randomToken(24)
	switch err := a.db.AddAPIKey(r.Context(), u.ID, name, key[:9], hashToken(key), r.FormValue("scope"), a.cfg.APIMaxKeys); {
	case errors.Is(err, db.ErrLimit):
		refuse(a.tr(r, "You can have up to {n} API keys. Delete one to make another.", "n", a.cfg.APIMaxKeys))
		return
	case err != nil:
		a.serverError(w, r, err)
		return
	}
	// Shown once on the next page; only its hash is stored.
	a.showOnce(w, newKeyCookie, key)
	http.Redirect(w, r, "/settings#api", http.StatusSeeOther)
}

func (a *App) deleteKey(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	a.db.DeleteAPIKey(r.Context(), currentUser(r).ID, id)
	http.Redirect(w, r, "/settings?ok=key-deleted#api", http.StatusSeeOther)
}

// sharexConfig downloads a blank .sxcu file. Keys are only stored as hashes,
// so the settings page builds a filled-in file in the browser right after a
// key is made; this one has a placeholder to paste a key into.
func (a *App) sharexConfig(w http.ResponseWriter, r *http.Request) {
	cfg := map[string]any{
		"Version": "15.0.0", "Name": a.cfg.SiteName, "DestinationType": "ImageUploader",
		"RequestMethod": "POST", "RequestURL": a.cfg.BaseURL + "/api/v1/upload",
		"Headers": map[string]string{"Authorization": "Bearer PASTE_YOUR_API_KEY_HERE"}, "Body": "MultipartFormData",
		"FileFormName": "file", "URL": "{json:data.url}", "ThumbnailURL": "{json:data.thumb_url}",
		"ErrorMessage": "{json:error}", // no DeletionURL: files of an account are deleted in the account
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+strings.ToLower(a.cfg.SiteName)+`.sxcu"`)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.Encode(cfg)
}

func (a *App) deleteAccount(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	if a.hubOwnsProfile(u) {
		// The account lives at the hub: typing the e-mail is not enough, the hub must say the person has just
		// signed in. Only the images and the profile kept here are deleted, and only after that answer.
		if r.FormValue("confirm") != u.Email {
			d := a.settingsData(r)
			d.Error = a.tr(r, "Type your email address to confirm deleting your images and profile.")
			a.renderStatus(w, r, http.StatusBadRequest, "settings", "Settings", d)
			return
		}
		a.helinkReauth(w, r)
		return
	}
	if u.PassHash != "" && !CheckPassword(u.PassHash, r.FormValue("password")) {
		d := a.settingsData(r)
		d.Error = a.tr(r, "Type your password to confirm deleting your account.")
		a.renderStatus(w, r, http.StatusBadRequest, "settings", "Settings", d)
		return
	}
	if u.PassHash == "" && r.FormValue("confirm") != u.Email {
		d := a.settingsData(r)
		d.Error = a.tr(r, "Type your email address to confirm deleting your account.")
		if u.HelinkID.Valid { // a HOP ID member loses their images and profile here; the account lives at the hub
			d.Error = a.tr(r, "Type your email address to confirm deleting your images and profile.")
		}
		a.renderStatus(w, r, http.StatusBadRequest, "settings", "Settings", d)
		return
	}
	if _, err := a.purgeUser(r.Context(), u); err != nil {
		a.serverError(w, r, err)
		return
	}
	a.logout(w, r)
}

func (a *App) ackWarning(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	u.Warning = ""
	a.db.UpdateUser(r.Context(), u)
	http.Redirect(w, r, safeNext(r.FormValue("back")), http.StatusSeeOther)
}

// purgeUser deletes an account and every image it uploaded, trash included, and
// its profile photo. Albums, API keys, webhooks and sessions go with the account
// (foreign keys cascade). The account row is the only place that knows the photo's
// storage key, so it goes last: when the images cannot be listed or the photo
// cannot be removed the account stays and an error comes back, and running the
// purge again finishes the job.
func (a *App) purgeUser(ctx context.Context, u *db.User) (images int, err error) {
	for _, trash := range []bool{false, true} { // the query lists one or the other, never both
		for {
			ims, _, err := a.db.Images(ctx, db.ImageQuery{UserID: u.ID, Trash: trash, Limit: 200})
			if err != nil {
				return images, fmt.Errorf("list images: %w", err)
			}
			if len(ims) == 0 {
				break
			}
			for _, im := range ims {
				if err := a.removeImage(ctx, im); err != nil {
					return images, fmt.Errorf("delete image %s: %w", im.ID, err)
				}
				images++
			}
		}
	}
	if u.AvatarKey != "" {
		if err := a.store.Delete(ctx, u.AvatarKey); err != nil && !errors.Is(err, storage.ErrNotFound) {
			return images, fmt.Errorf("delete profile photo: %w", err)
		}
	}
	if err := a.db.DeleteUser(ctx, u.ID); err != nil {
		return images, err
	}
	a.db.DeleteEmptyAlbums(ctx)
	return images, nil
}

// downloadZip streams the chosen images (your own) as one ZIP file.
func (a *App) downloadZip(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	r.ParseForm()
	ids := r.Form["id"]
	if len(ids) == 0 || len(ids) > 500 {
		a.fail(w, r, http.StatusBadRequest, a.tr(r, "Choose between 1 and 500 images."))
		return
	}
	z := a.newZip(w, r, "pixelhop-images")
	entry := slugEntries("")
	for _, id := range ids {
		im, err := a.db.Image(r.Context(), id)
		if err != nil || (im.UserID.Int64 != u.ID && !u.IsAdmin()) {
			z.stopIfGone()
			z.miss("", id) // deleted in the meantime
			continue
		}
		z.add(im, entry)
	}
	z.close()
}

// slugEntries names files in a ZIP after their title in plain letters, each name once, inside dir.
func slugEntries(dir string) func(*db.Image) string {
	used := map[string]bool{}
	return func(im *db.Image) string {
		base := slugify(im.Title)
		if base == "" {
			base = im.ID
		}
		name := base + "." + im.Ext
		for n := 2; used[name]; n++ {
			name = fmt.Sprintf("%s-%d.%s", base, n, im.Ext)
		}
		used[name] = true
		return dir + name
	}
}

func (a *App) saveHotlinks(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	on := r.FormValue("block_hotlinks") != ""
	if err := a.db.SetBlockHotlinks(r.Context(), u.ID, on); err != nil {
		a.serverError(w, r, err)
		return
	}
	a.hotlinks.set(u.ID, on)
	http.Redirect(w, r, "/settings?ok=hotlinks#embedding", http.StatusSeeOther)
}

type sessionView struct {
	Device  string
	IP      string
	Since   int64
	Current bool
}

// sessionViews lists the browsers this account is signed in on; the one in use is marked.
func (a *App) sessionViews(r *http.Request) []sessionView {
	u := currentUser(r)
	cur := ""
	if c, err := r.Cookie(sessionCookie); err == nil {
		cur = hashToken(c.Value)
	}
	var out []sessionView
	for _, s := range a.db.UserSessions(r.Context(), u.ID) {
		out = append(out, sessionView{Device: deviceName(s.UserAgent), IP: s.IP, Since: s.CreatedAt, Current: s.TokenHash == cur})
	}
	return out
}

// deviceName turns a User-Agent into something a person recognises: "Chrome on macOS".
func deviceName(ua string) string {
	browser := "Browser"
	for _, b := range [][2]string{{"Edg/", "Edge"}, {"OPR/", "Opera"}, {"Firefox/", "Firefox"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"}} {
		if strings.Contains(ua, b[0]) {
			browser = b[1]
			break
		}
	}
	system := ""
	for _, s := range [][2]string{{"iPhone", "iPhone"}, {"iPad", "iPad"}, {"Android", "Android"}, {"Windows", "Windows"}, {"Mac OS X", "macOS"}, {"Linux", "Linux"}} {
		if strings.Contains(ua, s[0]) {
			system = s[1]
			break
		}
	}
	if system == "" {
		return browser
	}
	return browser + " · " + system
}

// revokeSessions signs the account out everywhere except this browser.
func (a *App) revokeSessions(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	if c, err := r.Cookie(sessionCookie); err == nil {
		a.db.DeleteOtherSessions(r.Context(), u.ID, hashToken(c.Value))
	}
	http.Redirect(w, r, "/settings?ok=sessions#sessions", http.StatusSeeOther)
}

// exportData sends everything the account holds: the original files, and a
// JSON file with the profile, the details of each file and the albums.
func (a *App) exportData(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	ctx := r.Context()
	type fileInfo struct {
		ID            string   `json:"id"`
		File          string   `json:"file"`
		Title         string   `json:"title,omitempty"`
		Alt           string   `json:"alt,omitempty"`
		Mime          string   `json:"mime"`
		Bytes         int64    `json:"bytes"`
		Width         int      `json:"width,omitempty"`
		Height        int      `json:"height,omitempty"`
		Views         int64    `json:"views"`
		Album         string   `json:"album,omitempty"`
		Private       bool     `json:"private,omitempty"`
		Protected     bool     `json:"password_protected,omitempty"`
		OnProfile     bool     `json:"on_profile,omitempty"`
		Page          string   `json:"page"`
		Uploaded      string   `json:"uploaded"`
		Expires       string   `json:"expires,omitempty"`
		Tags          []string `json:"tags,omitempty"`
		Warning       string   `json:"content_warning,omitempty"`
		WarningReason string   `json:"content_warning_reason,omitempty"`
	}
	day := func(t int64) string { return time.Unix(t, 0).UTC().Format(time.RFC3339) }
	expires := func(t int64) string { // "" for a file that stays
		if t == 0 {
			return ""
		}
		return day(t)
	}
	warning := func(w string) string {
		if w == "none" {
			return ""
		}
		return w
	}
	var files []fileInfo
	albums, err := a.db.Albums(ctx, u.ID)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	// The whole list first: reading it page by page skipped files when one was deleted during the download.
	ims, _, err := a.db.Images(ctx, db.ImageQuery{UserID: u.ID, All: true})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	z := a.newZip(w, r, "pixelhop-export")
	name := slugEntries("files/")
	for _, im := range ims {
		var file string
		if !z.add(im, func(now *db.Image) string { im, file = now, name(now); return file }) {
			continue
		}
		files = append(files, fileInfo{ID: im.ID, File: file, Title: im.Title, Alt: im.Alt, Mime: im.Mime, Bytes: im.Size, Width: im.Width, Height: im.Height,
			Views: int64(im.Views), Album: im.AlbumID.String, Private: im.Private, Protected: im.PassHash != "", OnProfile: im.Listed, Page: a.pageURL(im.ID),
			Uploaded: day(im.CreatedAt), Expires: expires(im.ExpiresAt), Tags: im.TagList(), Warning: warning(im.ContentWarning), WarningReason: im.WarningReason})
	}
	type albumInfo struct {
		ID            string `json:"id"`
		Title         string `json:"title"`
		Description   string `json:"description,omitempty"`
		Note          string `json:"note,omitempty"` // the note for the admin, written with a ticket
		Cover         string `json:"cover,omitempty"`
		Images        int    `json:"images"`
		Page          string `json:"page"`
		Created       string `json:"created"`
		Warning       string `json:"content_warning,omitempty"`
		WarningReason string `json:"content_warning_reason,omitempty"`
	}
	var al []albumInfo
	for _, x := range albums {
		full, err := a.db.Album(ctx, x.ID)
		if err != nil {
			continue // deleted during the download
		}
		al = append(al, albumInfo{ID: x.ID, Title: x.Title, Description: full.Description, Note: full.AdminNote, Cover: full.CoverID, Images: x.Count, Page: a.albumURL(x.ID),
			Created: day(x.CreatedAt), Warning: warning(full.ContentWarning), WarningReason: full.WarningReason})
	}
	account := map[string]any{
		"exported": time.Now().UTC().Format(time.RFC3339), "site": a.cfg.SiteName,
		"account": map[string]any{"email": u.Email, "name": u.Name, "username": u.Username.String, "bio": u.Bio, "website": u.Website,
			"member_since": time.Unix(u.CreatedAt, 0).UTC().Format(time.RFC3339)},
		"files": files, "albums": al,
	}
	f, err := z.zw.Create("account.json")
	if err == nil {
		enc := json.NewEncoder(f)
		enc.SetIndent("", "  ")
		err = enc.Encode(account)
	}
	if err != nil {
		z.abort("account.json", err)
	}
	z.close()
}
