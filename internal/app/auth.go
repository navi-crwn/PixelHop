package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"

	"github.com/navi-crwn/pixelhop/internal/config"
	"github.com/navi-crwn/pixelhop/internal/db"
)

const sessionCookie = "ph_session"

// ---- tokens ----

func randomToken(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func hashToken(t string) string {
	s := sha256.Sum256([]byte(t))
	return hex.EncodeToString(s[:])
}

// ---- passwords ----

// Argon2id with OWASP's recommended minimum (19 MiB, 2 passes) keeps logins
// fast on a 1 GB server. Hashes use PHP's format, so passwords made by
// PixelHop 2's password_hash(PASSWORD_ARGON2ID) still verify.
const (
	argonMem  = 19 * 1024
	argonTime = 2
	argonPar  = 1
)

func HashPassword(pw string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	key := argon2.IDKey([]byte(pw), salt, argonTime, argonMem, argonPar, 32)
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s", argonMem, argonTime, argonPar,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))
}

func CheckPassword(hash, pw string) bool {
	switch {
	case strings.HasPrefix(hash, "$argon2id$"):
		parts := strings.Split(hash, "$")
		if len(parts) != 6 {
			return false
		}
		var m, t uint32
		var p uint8
		if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
			return false
		}
		salt, err1 := base64.RawStdEncoding.DecodeString(parts[4])
		want, err2 := base64.RawStdEncoding.DecodeString(parts[5])
		if err1 != nil || err2 != nil || m > 1<<20 || t > 16 {
			return false
		}
		got := argon2.IDKey([]byte(pw), salt, t, m, p, uint32(len(want)))
		return subtle.ConstantTimeCompare(got, want) == 1
	case strings.HasPrefix(hash, "$2"):
		return bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) == nil
	}
	return false
}

// dummyHash makes "no such user" take as long as "wrong password".
var dummyHash = HashPassword("timing-equaliser")

// ---- who is asking ----

func currentUser(r *http.Request) *db.User {
	u, _ := r.Context().Value(keyUser).(*db.User)
	return u
}

func viaAPIKey(r *http.Request) bool {
	v, _ := r.Context().Value(keyViaAPIKey).(bool)
	return v
}

// withUser attaches the signed-in user, from an API key (Authorization: Bearer …, apikeys.go) or the
// session cookie. Only keys are held to the API's limits: the site itself uses the API with the cookie.
func (a *App) withUser(mux *http.ServeMux, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if auth := r.Header.Get("Authorization"); auth != "" {
			if ctx = a.withKey(w, r, mux, strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))); ctx == nil {
				return
			}
		} else if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
			if u, err := a.db.SessionUser(ctx, hashToken(c.Value)); err == nil && u.Status == "active" {
				if a.recheckDue(r, c.Value, u) {
					a.recheck(w, r)
					return
				}
				ctx = context.WithValue(ctx, keyUser, u)
			}
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (a *App) member(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if currentUser(r) == nil {
			http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
			return
		}
		if viaAPIKey(r) { // a key is for files and albums, not for making more keys or deleting the account
			apiError(w, http.StatusForbidden, a.tr(r, "API keys don't open this page. Sign in with a browser."))
			return
		}
		h(w, r)
	}
}

func (a *App) admin(h http.HandlerFunc) http.HandlerFunc {
	return a.member(func(w http.ResponseWriter, r *http.Request) {
		if !currentUser(r).IsAdmin() {
			a.fail(w, r, http.StatusForbidden, a.tr(r, "This page is for admins."))
			return
		}
		h(w, r)
	})
}

// startSession signs the browser in as u with a session HOP ID has no say over (password, Google,
// local sign-up). Whatever session the browser held before ends here.
func (a *App) startSession(w http.ResponseWriter, r *http.Request, u *db.User) error {
	return a.openSession(w, r, u, false)
}

// startHubSession is the same for a ticket the hub has just issued: the session counts as vouched
// for now and is checked with the hub again after recheckAfter.
func (a *App) startHubSession(w http.ResponseWriter, r *http.Request, u *db.User) error {
	return a.openSession(w, r, u, true)
}

func (a *App) openSession(w http.ResponseWriter, r *http.Request, u *db.User, hub bool) error {
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		a.db.DeleteSession(r.Context(), hashToken(c.Value))
	}
	tok := randomToken(32)
	insert := a.db.InsertSession
	if hub {
		insert = a.db.InsertHubSession
	}
	if err := insert(r.Context(), hashToken(tok), u.ID, config.SessionTTL, clientIP(r), trim(r.UserAgent(), 200)); err != nil {
		return err
	}
	u.LastLogin = time.Now().Unix()
	if !u.Username.Valid {
		u.Username = sql.NullString{String: a.suggestUsername(r.Context(), u), Valid: true}
	}
	a.db.UpdateUser(r.Context(), u)
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: tok, Path: "/", HttpOnly: true, Secure: a.cfg.SecureCookies(),
		SameSite: http.SameSiteLaxMode, MaxAge: int(config.SessionTTL.Seconds()),
	})
	return nil
}

func safeNext(next string) string {
	// Browsers drop tab, CR and LF inside a URL, so "/<TAB>/host" would be read as "//host".
	if strings.HasPrefix(next, "/") && !strings.HasPrefix(next, "//") && !strings.ContainsFunc(next, func(r rune) bool {
		return r < ' ' || r == 0x7f || r == '\\'
	}) {
		return next
	}
	return "/dashboard"
}

// ---- pages & forms ----

type authForm struct {
	Email, Name, Next, Error string
	Notice                   string
	Google, Registration     bool
	SSO                      bool   // accounts come from HEL.ink
	Helink                   string // HEL.ink base URL
}

func (a *App) authForm(r *http.Request) authForm {
	return authForm{Next: r.FormValue("next"), Google: a.cfg.GoogleEnabled(), Registration: a.registrationOpen(r.Context()),
		SSO: a.cfg.SSOEnabled(), Helink: a.cfg.HelinkURL}
}

func (a *App) loginPage(w http.ResponseWriter, r *http.Request) {
	if currentUser(r) != nil {
		http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
		return
	}
	a.render(w, r, "login", "Sign in", a.authForm(r))
}

func (a *App) login(w http.ResponseWriter, r *http.Request) {
	if a.cfg.SSOEnabled() {
		// With a hub the only way in is HOP ID: a password sent here changes nothing and goes nowhere.
		http.Redirect(w, r, "/login?next="+url.QueryEscape(safeNext(r.FormValue("next"))), http.StatusSeeOther)
		return
	}
	f := a.authForm(r)
	f.Email = strings.TrimSpace(r.FormValue("email"))
	if !a.limits.allow("login:"+limitIP(r), 10, 15*time.Minute) {
		f.Error = a.tr(r, "Too many attempts. Please wait a few minutes and try again.")
		a.renderStatus(w, r, http.StatusTooManyRequests, "login", "Sign in", f)
		return
	}
	if !a.turnstileOK(r) {
		f.Error = a.tr(r, "The security check didn't pass. Please try again.")
		a.renderStatus(w, r, http.StatusBadRequest, "login", "Sign in", f)
		return
	}
	u, err := a.db.UserByEmail(r.Context(), f.Email)
	pw := r.FormValue("password")
	if err != nil {
		CheckPassword(dummyHash, pw)
	}
	local := err == nil && CheckPassword(u.PassHash, pw)
	if !local {
		f.Error = a.tr(r, "That email and password don't match.")
		a.renderStatus(w, r, http.StatusUnauthorized, "login", "Sign in", f)
		return
	}
	if msg := a.statusMessage(r, u); msg != "" {
		f.Error = msg
		a.renderStatus(w, r, http.StatusForbidden, "login", "Sign in", f)
		return
	}
	// Upgrade old hashes to the current parameters while we have the password.
	if u.PassHash != "" && !strings.HasPrefix(u.PassHash, fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$", argonMem, argonTime, argonPar)) {
		u.PassHash = HashPassword(pw)
	}
	if err := a.startSession(w, r, u); err != nil {
		a.serverError(w, r, err)
		return
	}
	http.Redirect(w, r, safeNext(f.Next), http.StatusSeeOther)
}

func (a *App) statusMessage(r *http.Request, u *db.User) string {
	switch u.Status {
	case "locked":
		return a.tr(r, "This account is locked. Your images are still online; contact the site owner to unlock it.")
	case "suspended":
		return a.tr(r, "This account is suspended.")
	}
	return ""
}

func (a *App) registrationOpen(ctx context.Context) bool {
	return a.db.Setting(ctx, "registration", fmt.Sprint(a.cfg.Registration)) == "true"
}

// shareStorageOn reports whether uploads of the same picture by different people share one stored file.
func (a *App) shareStorageOn(ctx context.Context) bool {
	return a.db.Setting(ctx, "share_storage", fmt.Sprint(a.cfg.ShareStorage)) == "true"
}

func (a *App) registerPage(w http.ResponseWriter, r *http.Request) {
	a.render(w, r, "register", "Create account", a.authForm(r))
}

func (a *App) register(w http.ResponseWriter, r *http.Request) {
	if a.cfg.SSOEnabled() {
		// Accounts are made at HOP ID; nothing is created here.
		http.Redirect(w, r, "/register?next="+url.QueryEscape(safeNext(r.FormValue("next"))), http.StatusSeeOther)
		return
	}
	f := a.authForm(r)
	f.Email = strings.TrimSpace(r.FormValue("email"))
	f.Name = trim(strings.TrimSpace(r.FormValue("name")), 60)
	pw := r.FormValue("password")
	first := a.db.CountUsers(r.Context()) == 0
	switch {
	case !f.Registration && !first:
		f.Error = a.tr(r, "Sign-ups are closed on this server.")
	case !a.limits.allow("register:"+limitIP(r), 5, time.Hour):
		f.Error = a.tr(r, "Too many sign-ups from your network. Try again later.")
	case !a.turnstileOK(r):
		f.Error = a.tr(r, "The security check didn't pass. Please try again.")
	case !validEmail(f.Email):
		f.Error = a.tr(r, "Please enter a valid email address.")
	case len(pw) < 8:
		f.Error = a.tr(r, "Use at least 8 characters for your password.")
	case len(pw) > 200:
		f.Error = a.tr(r, "That password is too long.")
	}
	if f.Error == "" {
		u := &db.User{Email: f.Email, Name: f.Name, PassHash: HashPassword(pw), QuotaBytes: a.cfg.DefaultQuota}
		if first {
			u.Role = "admin" // the first account runs the server
		}
		if err := a.db.InsertUser(r.Context(), u); err != nil {
			f.Error = a.tr(r, "An account with this email already exists.")
		} else if err := a.startSession(w, r, u); err != nil {
			a.serverError(w, r, err)
			return
		} else {
			http.Redirect(w, r, "/dashboard?welcome=1", http.StatusSeeOther)
			return
		}
	}
	a.renderStatus(w, r, http.StatusBadRequest, "register", "Create account", f)
}

func validEmail(s string) bool {
	addr, err := mail.ParseAddress(s)
	return err == nil && addr.Address == s && strings.Contains(s, ".") && len(s) <= 254
}

func (a *App) logout(w http.ResponseWriter, r *http.Request) {
	next := "/"
	if c, err := r.Cookie(sessionCookie); err == nil {
		// A HOP ID account signs out of the whole family and comes back here.
		if u, err := a.db.SessionUser(r.Context(), hashToken(c.Value)); err == nil && u.HelinkID.Valid && a.cfg.HelinkURL != "" && a.cfg.BaseURL != "" {
			next = a.cfg.HelinkURL + "/logout?return=" + url.QueryEscape(a.cfg.BaseURL+"/")
		}
		a.db.DeleteSession(r.Context(), hashToken(c.Value))
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: a.cfg.SecureCookies()})
	http.Redirect(w, r, next, http.StatusSeeOther)
}

// endSession ends this browser's PixelHop session only; the hub and the other HOP apps are not told.
func (a *App) endSession(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		a.db.DeleteSession(r.Context(), hashToken(c.Value))
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: a.cfg.SecureCookies()})
}

// helinkLogout is a step of HOP ID's chained logout: signing out at the hub (or
// at any HOP app) sends the browser through every app's logout address in turn,
// so nobody stays signed in to one app after leaving another. It ends this
// session and goes on to ?next=, but only to an address on the HOP family's own
// domain (the parent domain of HELINK_URL), never to an arbitrary site.
func (a *App) helinkLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		a.db.DeleteSession(r.Context(), hashToken(c.Value))
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: a.cfg.SecureCookies()})
	next := "/"
	if n := r.URL.Query().Get("next"); hopURL(n, a.cfg.HelinkURL) {
		next = n
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

// countrySeconds are the names under a country's domain where anybody can register (co.uk, com.au, web.id).
var countrySeconds = strings.Fields("ac asso biz co com desa edu firm gen go gob gouv gov gv id ind info ltd me mil my name ne net nom nic or org plc ponpes press pro sch web")

// hopURL reports whether u is an address on the domain of the HOP ID at helink (hub.hel.ink -> hel.ink and its
// subdomains). It must be https, unless the hub itself has none (localhost, or a computer in the home network).
func hopURL(u, helink string) bool {
	if u == "" || helink == "" {
		return false
	}
	t, err := url.Parse(u)
	h, err2 := url.Parse(helink)
	if err != nil || err2 != nil || t.Host == "" || t.User != nil {
		return false
	}
	if t.Scheme != "https" && !(t.Scheme == "http" && h.Scheme == "http") {
		return false
	}
	host, base := t.Hostname(), h.Hostname()
	local := func(host string) bool { return host == "localhost" || host == "127.0.0.1" || host == "::1" }
	if local(base) {
		return local(host)
	}
	if _, err := netip.ParseAddr(base); err == nil { // a hub at a bare address: only that computer
		return host == base
	}
	parts, own := strings.Split(base, "."), 2
	if n := len(parts); n > 2 && len(parts[n-1]) == 2 && slices.Contains(countrySeconds, parts[n-2]) {
		own = 3 // example.co.uk, not co.uk, which is open to everybody
	}
	if len(parts) > own {
		base = strings.Join(parts[len(parts)-own:], ".")
	}
	return host == base || strings.HasSuffix(host, "."+base)
}

// ---- Sign in with Google (plain OAuth 2.0, no SDK) ----

const googleState = "ph_oauth"

// Google's endpoints; variables so a test can answer in their place.
var (
	googleTokenURL    = "https://oauth2.googleapis.com/token"
	googleUserinfoURL = "https://openidconnect.googleapis.com/v1/userinfo"
)

func (a *App) googleStart(w http.ResponseWriter, r *http.Request) {
	if !a.cfg.GoogleEnabled() {
		a.notFound(w, r)
		return
	}
	state := randomToken(18)
	http.SetCookie(w, &http.Cookie{Name: googleState, Value: state + "|" + safeNext(r.FormValue("next")), Path: "/auth/",
		HttpOnly: true, Secure: a.cfg.SecureCookies(), SameSite: http.SameSiteLaxMode, MaxAge: 600})
	q := url.Values{
		"client_id": {a.cfg.GoogleID}, "redirect_uri": {a.cfg.GoogleRedirect}, "response_type": {"code"},
		"scope": {"openid email profile"}, "state": {state}, "prompt": {"select_account"},
	}
	http.Redirect(w, r, "https://accounts.google.com/o/oauth2/v2/auth?"+q.Encode(), http.StatusFound)
}

func (a *App) googleCallback(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(googleState)
	state, next, _ := strings.Cut(func() string {
		if err != nil {
			return ""
		}
		return c.Value
	}(), "|")
	if !a.cfg.GoogleEnabled() || state == "" || subtle.ConstantTimeCompare([]byte(state), []byte(r.FormValue("state"))) != 1 {
		a.fail(w, r, http.StatusBadRequest, a.tr(r, "That sign-in link expired. Please try again."))
		return
	}
	info, err := a.googleExchange(r, r.FormValue("code"))
	if err != nil {
		a.log.Warn("google sign-in", "err", err)
		a.fail(w, r, http.StatusBadGateway, a.tr(r, "Google sign-in didn't work. Please try again."))
		return
	}
	ctx := r.Context()
	u, err := a.db.UserByGoogle(ctx, info.Sub)
	linked := false
	if errors.Is(err, db.ErrNotFound) {
		if !info.EmailVerified { // the address decides from here on which account it is
			a.fail(w, r, http.StatusForbidden, a.tr(r, "Confirm your email address with Google first, then sign in again."))
			return
		}
		u, linked, err = a.linkGoogleUser(ctx, info)
	}
	if errors.Is(err, db.ErrNotFound) {
		first := a.db.CountUsers(ctx) == 0
		if !a.registrationOpen(ctx) && !first {
			a.fail(w, r, http.StatusForbidden, a.tr(r, "Sign-ups are closed on this server."))
			return
		}
		u = &db.User{Email: info.Email, Name: info.Name, AvatarURL: info.Picture, QuotaBytes: a.cfg.DefaultQuota,
			GoogleID: sql.NullString{String: info.Sub, Valid: true}}
		if first {
			u.Role = "admin"
		}
		err = a.db.InsertUser(ctx, u)
	}
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	if msg := a.statusMessage(r, u); msg != "" {
		a.fail(w, r, http.StatusForbidden, msg)
		return
	}
	if u.AvatarURL == "" {
		u.AvatarURL = info.Picture
	}
	if info.EmailVerified && strings.HasSuffix(u.Email, db.MovedEmail) { // somebody else came with the old address
		if _, err := a.db.UserByEmail(ctx, info.Email); errors.Is(err, db.ErrNotFound) {
			u.Email = info.Email
		}
	}
	if err := a.startSession(w, r, u); err != nil {
		a.serverError(w, r, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: googleState, Path: "/auth/", MaxAge: -1})
	if linked { // say what is gone
		next = "/settings?ok=google"
	}
	http.Redirect(w, r, safeNext(next), http.StatusSeeOther)
}

// linkGoogleUser finds the account that has the (verified) address of somebody who comes in with Google for the first
// time. As with a HOP ID (linkHelinkUser), nobody ever checked the address of an account with a password. Whoever made
// it may be somebody else, so its password, sessions, API keys and webhooks end here (linked). An account that already
// belongs to another Google account is not taken over: its person had the address before, and only loses the address.
func (a *App) linkGoogleUser(ctx context.Context, info *googleInfo) (u *db.User, linked bool, err error) {
	err = a.db.InTx(ctx, func(ctx context.Context) error {
		if u, err = a.db.UserByEmail(ctx, info.Email); err != nil {
			return err
		}
		if u.GoogleID.Valid {
			if err := a.db.ReleaseEmail(ctx, u); err != nil {
				return err
			}
			u = nil
			return nil
		}
		u.GoogleID = sql.NullString{String: info.Sub, Valid: true}
		if linked = !u.HelinkID.Valid; !linked { // an address from HOP ID was checked there
			return a.db.UpdateUser(ctx, u)
		}
		u.PassHash = ""
		if err := a.db.UpdateUser(ctx, u); err != nil {
			return err
		}
		if err := a.db.DeleteUserSessions(ctx, u.ID); err != nil {
			return err
		}
		a.db.DeleteUserAPIKeys(ctx, u.ID)
		a.db.DeleteUserWebhooks(ctx, u.ID)
		return nil
	})
	if err == nil && u == nil {
		err = db.ErrNotFound // the address is free now
	}
	return u, linked, err
}

type googleInfo struct {
	Sub           string `json:"sub"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	Name          string `json:"name"`
	Picture       string `json:"picture"`
}

func (a *App) googleExchange(r *http.Request, code string) (*googleInfo, error) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	form := url.Values{"code": {code}, "client_id": {a.cfg.GoogleID}, "client_secret": {a.cfg.GoogleKey},
		"redirect_uri": {a.cfg.GoogleRedirect}, "grant_type": {"authorization_code"}}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, googleTokenURL, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var tok struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tok); err != nil || tok.AccessToken == "" {
		return nil, fmt.Errorf("token exchange: %v %s", err, tok.Error)
	}
	req, _ = http.NewRequestWithContext(ctx, http.MethodGet, googleUserinfoURL, nil)
	req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp2.Body.Close()
	var info googleInfo
	if err := json.NewDecoder(resp2.Body).Decode(&info); err != nil || info.Sub == "" || info.Email == "" {
		return nil, fmt.Errorf("userinfo: %v", err)
	}
	return &info, nil
}

func trim(s string, n int) string {
	if len(s) <= n {
		return s
	}
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}
