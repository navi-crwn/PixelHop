package app

import (
	"context"
	"errors"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/navi-crwn/pixelhop/internal/db"
)

// Everything about a request that brings a key (Authorization: Bearer …): whose it is, what it may do and
// how often. Two kinds of key work: PixelHop's own (ph_…) and HOP ID's (hlk_…, hopkeys.go). The order is
// always the same: authenticate, check the scope, count, run. A request over the limit is not run.

const (
	scopeRead   = "pixel:read"
	scopeUpload = "pixel:upload"
	scopeWrite  = "pixel:write" // edit and delete, and upload as well; not read
	scopeAny    = ""            // public data: any working key
)

// apiScopes names the scope every API route needs. A new route must be added here (a test checks it).
var apiScopes = map[string]string{
	"POST /api/v1/upload":              scopeUpload,
	"POST /api/v1/uploads":             scopeUpload,
	"PUT /api/v1/uploads/{id}":         scopeUpload,
	"POST /api/v1/uploads/{id}/finish": scopeUpload,
	"POST /api/upload.php":             scopeUpload,
	"GET /api/v1/upload-status":        scopeUpload,
	"POST /share":                      scopeUpload, // the phone's share sheet; stores files like the API

	"GET /api/v1/images":            scopeRead,
	"GET /api/v1/images/{id}":       scopeRead,
	"GET /api/v1/images/{id}/stats": scopeRead,
	"GET /api/v1/me":                scopeRead,
	"GET /api/v1/me/media":          scopeRead,
	"GET /api/v1/albums":            scopeRead,
	"GET /api/v1/albums/{id}":       scopeRead,

	"PATCH /api/v1/images/{id}":        scopeWrite,
	"DELETE /api/v1/images/{id}":       scopeWrite,
	"POST /api/v1/images/{id}/restore": scopeWrite,
	"POST /api/v1/albums":              scopeWrite,
	"PATCH /api/v1/albums/{id}":        scopeWrite,
	"DELETE /api/v1/albums/{id}":       scopeWrite,
	"POST /api/me/reminders/dismiss":   scopeWrite,
	"POST /api/v1/tools/{tool}":        scopeWrite,

	"GET /api/v1/stats":                   scopeAny,
	"GET /api/v1/users/{username}/images": scopeAny,
	"GET /oembed":                         scopeAny,
}

const chunkRoute = "PUT /api/v1/uploads/{id}"

// scopeFor is the scope a route needs. What is not in the table is a page or a file: reading it (your own
// private picture, say) takes the read scope, anything else the write scope. The member pages refuse keys
// altogether (see member).
func scopeFor(pattern, method string) string {
	if s, ok := apiScopes[pattern]; ok {
		return s
	}
	if method == http.MethodGet || method == http.MethodHead {
		return scopeRead
	}
	return scopeWrite
}

// apiKey is the key a request came with.
type apiKey struct {
	user   *db.User
	hash   string
	scopes []string
	limits apiLimits
}

func (k *apiKey) may(scope string) bool {
	return scope == scopeAny || slices.Contains(k.scopes, scope) ||
		scope == scopeUpload && slices.Contains(k.scopes, scopeWrite)
}

// apiLimits is how much one account may ask of the API, all its keys together (0 = no limit).
type apiLimits struct {
	PerMinute, PerHour, WritesPerMinute, WritesPerHour int
	KeyPerHour                                         int // this key alone
}

func (a *App) apiLimits() apiLimits {
	return apiLimits{PerMinute: a.cfg.APIPerMinute, PerHour: a.cfg.APIPerHour,
		WritesPerMinute: a.cfg.APIWritesPerMinute, WritesPerHour: a.cfg.APIWritesPerHour}
}

const (
	// The pieces of a big file are not counted as requests (starting and finishing the upload are), but one
	// account can send only so many: 8 MB each, so 24 GB an hour.
	chunksPerMinute = 300
	chunksPerHour   = 3000

	refusedPerMinute = 30  // refused keys (missing, unknown, expired) per address
	newKeysPerMinute = 120 // hub keys never seen here before, per address: each costs a question to the hub
)

// keyRefusal is why a key was not accepted.
type keyRefusal struct {
	code  int // 401 counts against the address
	msg   string
	retry int // seconds, for 429 and 503
}

// apiKeyFor finds the account behind a key.
func (a *App) apiKeyFor(r *http.Request, key string) (*apiKey, *keyRefusal) {
	ctx, hash := r.Context(), hashToken(key)
	bad := &keyRefusal{code: http.StatusUnauthorized, msg: "invalid API key"}
	if !strings.HasPrefix(key, "hlk_") {
		u, err := a.db.APIKeyUser(ctx, hash)
		if err != nil || u.Status != "active" {
			return nil, bad
		}
		k := &apiKey{user: u, hash: hash, scopes: []string{scopeRead, scopeUpload, scopeWrite}, limits: a.apiLimits()}
		if a.db.APIKeyScope(ctx, hash) == "upload" {
			k.scopes = []string{scopeUpload}
		}
		return k, nil
	}
	if !a.cfg.SSOEnabled() || !hubKeyShape.MatchString(key) {
		return nil, bad
	}
	if !a.hubKeys.known(hash) {
		if _, ok := a.limits.take(time.Now(), rule{"newkey:" + clientIP(r), newKeysPerMinute, time.Minute}); !ok {
			return nil, bad // already far over the refusal limit, so this is answered with 429
		}
	}
	ans, err := a.hubKey(ctx, hash)
	if err != nil {
		return nil, &keyRefusal{code: http.StatusServiceUnavailable, retry: 30,
			msg: a.tr(r, "HOP ID can't be reached to check this key right now. Please try again in a minute.")}
	}
	if !ans.Active {
		switch ans.Reason {
		case "suspended":
			return nil, &keyRefusal{code: http.StatusForbidden, msg: a.tr(r, "This account is suspended.")}
		case "scope":
			return nil, &keyRefusal{code: http.StatusForbidden, msg: a.tr(r, "This key was not made for PixelHop. Give it a PixelHop scope at HOP ID.")}
		}
		return nil, bad
	}
	if ans.expired(a.hubKeys.now()) {
		return nil, bad
	}
	if s := ans.Account.Status; s != "" && s != "active" {
		return nil, &keyRefusal{code: http.StatusForbidden, msg: a.tr(r, "This account is suspended.")}
	}
	u, err := a.hubKeyUser(ctx, &ans.Account)
	switch {
	case errors.Is(err, errHubUnverified):
		return nil, &keyRefusal{code: http.StatusForbidden, msg: a.tr(r, "Confirm your e-mail address at HOP ID first; until then its keys don't work here.")}
	case errors.Is(err, errLinkConflict):
		return nil, &keyRefusal{code: http.StatusConflict, msg: a.tr(r, linkConflictMsg)}
	case err != nil:
		a.log.Error("HOP ID key: local account", "err", err)
		return nil, &keyRefusal{code: http.StatusInternalServerError, msg: a.tr(r, "Something went wrong on our side. Please try again in a moment.")}
	}
	if msg := a.statusMessage(r, u); msg != "" {
		return nil, &keyRefusal{code: http.StatusForbidden, msg: msg}
	}
	a.db.MarkHubKeyUsed(ctx, u.ID)
	k := &apiKey{user: u, hash: hash, scopes: ans.Token.Scopes, limits: a.apiLimits()}
	for _, l := range []struct {
		to   *int
		from int
	}{{&k.limits.PerMinute, ans.Limits.PerMinute}, {&k.limits.PerHour, ans.Limits.PerHour},
		{&k.limits.WritesPerMinute, ans.Limits.WritesPerMinute}, {&k.limits.WritesPerHour, ans.Limits.WritesPerHour},
		{&k.limits.KeyPerHour, ans.Limits.KeyPerHour}} {
		if l.from > 0 {
			*l.to = l.from
		}
	}
	return k, nil
}

// withKey handles a request that brought a key and returns its context, or answers it (nil).
func (a *App) withKey(w http.ResponseWriter, r *http.Request, mux *http.ServeMux, key string) context.Context {
	k, no := a.apiKeyFor(r, key)
	if no != nil {
		if no.code == http.StatusUnauthorized {
			a.refuse(w, r, no.msg)
			return nil
		}
		if no.retry > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(no.retry))
		}
		apiError(w, no.code, no.msg)
		return nil
	}
	_, pattern := mux.Handler(r)
	if need := scopeFor(pattern, r.Method); !k.may(need) {
		msg := a.tr(r, "This key can only upload.")
		if len(k.scopes) != 1 || k.scopes[0] != scopeUpload {
			msg = a.tr(r, "This key does not have the {scope} scope.", "scope", need)
		}
		apiError(w, http.StatusForbidden, msg)
		return nil
	}
	if strings.HasPrefix(r.URL.Path, "/api/") || pattern == "GET /oembed" {
		left, ok := a.limits.take(time.Now(), k.rules(r.Method, pattern)...)
		left.headers(w.Header(), time.Now())
		if !ok {
			w.Header().Set("Retry-After", strconv.Itoa(left.seconds()))
			apiError(w, http.StatusTooManyRequests, a.tr(r, "This account has used up its API allowance. Try again in {n} seconds.", "n", left.seconds()))
			return nil
		}
	}
	ctx := context.WithValue(r.Context(), keyUser, k.user)
	return context.WithValue(ctx, keyViaAPIKey, true)
}

// rules lists the allowances one request draws on.
func (k *apiKey) rules(method, pattern string) []rule {
	acct := strconv.FormatInt(k.user.ID, 10)
	if pattern == chunkRoute {
		return []rule{{"api-chunk-m:" + acct, chunksPerMinute, time.Minute}, {"api-chunk-h:" + acct, chunksPerHour, time.Hour}}
	}
	out := []rule{{"api-m:" + acct, k.limits.PerMinute, time.Minute}, {"api-h:" + acct, k.limits.PerHour, time.Hour},
		{"api-key-h:" + k.hash, k.limits.KeyPerHour, time.Hour}}
	if method != http.MethodGet && method != http.MethodHead {
		out = append(out, rule{"api-wm:" + acct, k.limits.WritesPerMinute, time.Minute}, rule{"api-wh:" + acct, k.limits.WritesPerHour, time.Hour})
	}
	return out
}

// refuse answers a missing, unknown or expired key: 401, and 429 once the address has sent too many. Only
// refusals are counted here, so a working key from the same address keeps working.
func (a *App) refuse(w http.ResponseWriter, r *http.Request, msg string) {
	left, ok := a.limits.take(time.Now(), rule{"badkey:" + clientIP(r), refusedPerMinute, time.Minute})
	if ok {
		apiError(w, http.StatusUnauthorized, msg)
		return
	}
	w.Header().Set("Retry-After", strconv.Itoa(left.seconds()))
	apiError(w, http.StatusTooManyRequests, a.tr(r, "Too many requests without a working API key. Try again in {n} seconds.", "n", left.seconds()))
}

// rule is one allowance: at most max per per, counted under key (max 0 = no limit).
type rule struct {
	key string
	max int
	per time.Duration
}

// allowance is what is left of the rule closest to its end.
type allowance struct {
	max, left int
	reset     time.Duration
}

// seconds until the window starts over, at least one.
func (l allowance) seconds() int { return max(1, int(math.Ceil(l.reset.Seconds()))) }

func (l allowance) headers(h http.Header, now time.Time) {
	if l.max <= 0 {
		return
	}
	for name, v := range map[string]int64{"Limit": int64(l.max), "Remaining": int64(l.left), "Reset": int64(l.seconds())} {
		h.Set("RateLimit-"+name, strconv.FormatInt(v, 10))
		if name == "Reset" {
			v += now.Unix()
		}
		h.Set("X-RateLimit-"+name, strconv.FormatInt(v, 10))
	}
}

// take counts one event against every rule, or against none when one of them is used up. The answer
// describes the rule with the least left; when refused, the one that takes longest to start over.
func (l *limiter) take(now time.Time, rules ...rule) (tight allowance, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	ok = true
	var ws []*window
	var seen []allowance
	for _, r := range rules {
		if r.max <= 0 {
			continue
		}
		w := l.m[r.key]
		if w == nil || now.Sub(w.start) >= r.per {
			w = &window{start: now, per: r.per}
			l.m[r.key] = w
		}
		ws = append(ws, w)
		seen = append(seen, allowance{r.max, max(0, r.max-w.n), w.start.Add(r.per).Sub(now)})
		ok = ok && w.n < r.max
	}
	for i := range ws {
		if ok {
			ws[i].n++
			seen[i].left--
		}
		s := seen[i]
		if i == 0 || s.left < tight.left || s.left == tight.left && s.reset > tight.reset {
			tight = s
		}
	}
	return tight, ok
}
