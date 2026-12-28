package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/navi-crwn/pixelhop/internal/db"
)

// Visibility: by default an image is "unlisted" (anyone with the link). The
// owner can make it private (only them) or put a password on it; then the
// page asks for the password and the file itself is only served to people
// who unlocked it, so hotlinks stop working too.

func (a *App) unlockKey() []byte {
	return []byte(a.db.Secret(a.ctx(), "unlock", func() string { return randomToken(32) }))
}

func unlockCookieName(id string) string { return "ph_u_" + id }

// unlockToken is tied to the current password: changing it locks everyone out again.
func (a *App) unlockToken(im *db.Image) string {
	m := hmac.New(sha256.New, a.unlockKey())
	m.Write([]byte(im.ID + "|" + im.PassHash))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// canSee reports whether this visitor may see a locked image.
func (a *App) canSee(r *http.Request, im *db.Image) bool {
	if !im.Locked() {
		return true
	}
	if u := currentUser(r); u != nil && (u.IsAdmin() || (im.UserID.Valid && im.UserID.Int64 == u.ID)) {
		return true
	}
	if im.Private {
		return false
	}
	c, err := r.Cookie(unlockCookieName(im.ID))
	return err == nil && hmac.Equal([]byte(c.Value), []byte(a.unlockToken(im)))
}

func (a *App) unlock(w http.ResponseWriter, r *http.Request) {
	im, err := a.db.Image(r.Context(), r.PathValue("id"))
	if err != nil || im.Hidden || im.Private || im.PassHash == "" {
		a.notFound(w, r)
		return
	}
	if !a.limits.allow("unlock:"+limitIP(r), 10, 10*time.Minute) {
		a.renderLocked(w, r, im, a.tr(r, "Too many tries. Please wait a few minutes."))
		return
	}
	if !CheckPassword(im.PassHash, r.FormValue("password")) {
		a.renderLocked(w, r, im, a.tr(r, "That password isn't right."))
		return
	}
	http.SetCookie(w, &http.Cookie{Name: unlockCookieName(im.ID), Value: a.unlockToken(im), Path: "/", HttpOnly: true,
		Secure: a.cfg.SecureCookies(), SameSite: http.SameSiteLaxMode, MaxAge: 30 * 86400})
	http.Redirect(w, r, "/"+im.ID, http.StatusSeeOther)
}

func (a *App) renderLocked(w http.ResponseWriter, r *http.Request, im *db.Image, msg string) {
	status := 0
	if msg != "" {
		status = http.StatusUnauthorized
	}
	a.renderPage(w, r, "locked", page{Title: "Password required", NoIndex: true, Status: status, Data: map[string]any{"ID": im.ID, "Error": msg}})
}

// ---- editing an image's details ----

// apiUpdateImage changes title, alt text, profile listing and visibility.
// Body: {"title","alt","listed","visibility":"unlisted|private|password","password"}
func (a *App) apiUpdateImage(w http.ResponseWriter, r *http.Request) {
	im := a.ownImage(w, r)
	if im == nil {
		return
	}
	var body struct {
		Title          *string   `json:"title"`
		Alt            *string   `json:"alt"`
		Listed         *bool     `json:"listed"`
		Visibility     *string   `json:"visibility"`
		Password       string    `json:"password"`
		ContentWarning *string   `json:"content_warning"`
		WarningReason  *string   `json:"warning_reason"`
		Tags           *[]string `json:"tags"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&body); err != nil {
		apiError(w, http.StatusBadRequest, a.tr(r, "send JSON like {example}", "example", `{"title": "…"}`))
		return
	}
	was, why := im.ContentWarning, im.WarningReason
	if body.ContentWarning != nil {
		cw := strings.ToLower(strings.TrimSpace(*body.ContentWarning))
		if cw == "adult" || cw == "sensitive" {
			im.ContentWarning = cw
		} else {
			im.ContentWarning = "none"
		}
	}
	if body.WarningReason != nil {
		im.WarningReason = trim(strings.TrimSpace(*body.WarningReason), 255)
	}
	if im.WarningLocked && !a.changeLockedWarning(w, r, a.db.SetImageWarning, im.ID, was, why, im.ContentWarning, im.WarningReason) {
		return
	}
	if body.Title != nil {
		im.Title = trim(strings.TrimSpace(*body.Title), 120)
	}
	if body.Alt != nil {
		im.Alt = trim(strings.TrimSpace(*body.Alt), 300)
	}
	if body.Visibility != nil {
		switch *body.Visibility {
		case "unlisted":
			im.Private, im.PassHash = false, ""
		case "private":
			im.Private, im.PassHash = true, ""
		case "password":
			if body.Password == "" && im.PassHash == "" {
				apiError(w, http.StatusBadRequest, a.tr(r, "choose a password"))
				return
			}
			if body.Password != "" {
				if len(body.Password) < 4 || len(body.Password) > 200 {
					apiError(w, http.StatusBadRequest, a.tr(r, "passwords are 4 to 200 characters"))
					return
				}
				im.PassHash = HashPassword(body.Password)
			}
			im.Private = false
		default:
			apiError(w, http.StatusBadRequest, a.tr(r, "visibility is unlisted, private or password"))
			return
		}
	}
	if body.Listed != nil {
		im.Listed = *body.Listed
	}
	if im.Locked() {
		im.Listed = false // locked images never appear on profiles or public listings
	}
	if err := a.db.UpdateImageMeta(r.Context(), im); err != nil {
		apiError(w, http.StatusInternalServerError, a.tr(r, "couldn't save"))
		return
	}
	if body.Tags != nil {
		a.db.SetImageTags(r.Context(), im.ID, *body.Tags)
	}
	out := a.imageJSON(im)
	out["tags"] = a.db.ImageTags(r.Context(), im.ID)
	apiOK(w, out)
}

// ---- views and where they came from ----

// countView adds one view (once per visitor per hour) and remembers the
// referring site's host, so owners can see where their image is shared.
func (a *App) countView(r *http.Request, im *db.Image) {
	if !a.views.first(limitIP(r) + "|" + im.ID) {
		return
	}
	host := ""
	if ref, err := url.Parse(r.Referer()); err == nil && ref.Host != "" {
		host = strings.TrimPrefix(strings.ToLower(ref.Hostname()), "www.")
		if a.isOurHost(ref.Hostname()) {
			host = "" // our own pages don't count as referrers
		}
		host = trim(host, 100)
	}
	a.db.CountView(r.Context(), im.ID, host)
}

func (a *App) apiImageStats(w http.ResponseWriter, r *http.Request) {
	im := a.ownImage(w, r)
	if im == nil {
		return
	}
	days, hosts := a.db.ImageStats(r.Context(), im.ID)
	apiOK(w, map[string]any{"id": im.ID, "views": im.Views, "days": days, "referrers": hosts})
}

// lockedWarning is what an owner reads about a warning they cannot change.
const lockedWarning = "A moderator set this warning, so you can't change it. If it is wrong, contact the site owner."

// changeLockedWarning handles an edit of something a moderator put a warning on. Admins may change it; an owner
// who tries is told why not. The rest of the edit (the title, say) goes on when the warning is left as it was;
// another reason alone is passed over, as the edit form sends back what it showed.
func (a *App) changeLockedWarning(w http.ResponseWriter, r *http.Request, set func(ctx context.Context, id, warning, reason string) error, id, was, why, warning, reason string) bool {
	if warning == was && reason == why {
		return true
	}
	if u := currentUser(r); u == nil || !u.IsAdmin() {
		if warning == was {
			return true
		}
		apiError(w, http.StatusForbidden, a.tr(r, lockedWarning))
		return false
	}
	if err := set(r.Context(), id, warning, reason); err != nil {
		apiError(w, http.StatusInternalServerError, a.tr(r, "couldn't save"))
		return false
	}
	return true
}
