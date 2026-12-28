package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/navi-crwn/pixelhop/internal/db"
	"github.com/navi-crwn/pixelhop/internal/hop"
)

// HOP ID keys (hlk_…) are made at the hub and work here too. PixelHop sends the hub the SHA-256 of the key
// (never the key itself, and neither side logs the hash), and the hub answers whose key it is, what it may
// do and how much. The answer is kept for a minute; while the hub is down the last good one lasts ten.

const (
	hubKeyActiveTTL   = time.Minute
	hubKeyInactiveTTL = 30 * time.Second
	hubKeyStaleTTL    = 10 * time.Minute
	hubKeyRetry       = 5 * time.Second // after a failure, before the hub is asked again
	hubKeyMaxBody     = 64 << 10
	hubKeyMaxKept     = 10000

	introspectPath = "/api/hop/tokens/introspect"
)

// hubKeyShape keeps text that cannot be a hub key from costing a question to the hub.
var hubKeyShape = regexp.MustCompile(`^hlk_[A-Za-z0-9]{20,100}$`)

var errHubKeysDown = errors.New("the hub does not answer")

// hubKeyAnswer is what the hub says about one key.
type hubKeyAnswer struct {
	Active bool   `json:"active"`
	Reason string `json:"reason"` // unknown, expired, suspended or scope, when not active
	Token  struct {
		Scopes    []string `json:"scopes"`
		ExpiresAt string   `json:"expires_at"`
	} `json:"token"`
	Account hubKeyAccount `json:"account"`
	Limits  struct {
		PerMinute       int `json:"per_minute"`
		PerHour         int `json:"per_hour"`
		WritesPerMinute int `json:"writes_per_minute"`
		WritesPerHour   int `json:"writes_per_hour"`
		KeyPerHour      int `json:"key_per_hour"` // the key's own cap; 0 = none
	} `json:"limits"`
}

// hubKeyAccount is the owner as the hub's profile gives it.
type hubKeyAccount struct {
	Sub       string   `json:"sub"`
	Email     string   `json:"email"`
	Verified  *bool    `json:"verified"`
	Status    string   `json:"status"`
	Username  string   `json:"username"`
	Name      string   `json:"name"`
	Avatar    string   `json:"avatar"`
	Bio       *string  `json:"bio"`
	Website   *string  `json:"website"`
	ShowOwner *bool    `json:"show_owner"`
	Roles     []string `json:"roles"`
}

// expired reports whether the key's own end date has passed since the hub answered.
func (k *hubKeyAnswer) expired(now time.Time) bool {
	end, err := time.Parse(time.RFC3339, k.Token.ExpiresAt)
	return err == nil && !now.Before(end)
}

type hubKeyEntry struct {
	mu     sync.Mutex // held while the hub is asked, so one key costs one question
	at     time.Time  // when ans arrived
	ans    *hubKeyAnswer
	goodAt time.Time // when the hub last said the key is active (zero = never, or not any more)
	good   *hubKeyAnswer
	sub    string // the owner; guarded by hubKeys.mu
}

type hubKeys struct {
	mu        sync.Mutex
	m         map[string]*hubKeyEntry // by the key's hash
	gen       int                     // counts drops: an answer asked for before one is not kept after it
	downUntil time.Time
	link      sync.Mutex // one first use at a time, so two requests don't both make the account
	now       func() time.Time
}

func newHubKeys() *hubKeys { return &hubKeys{m: map[string]*hubKeyEntry{}, now: time.Now} }

// known reports whether the hub called this key active in the last ten minutes.
func (h *hubKeys) known(hash string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.m[hash]
	return e != nil && e.sub != ""
}

func (h *hubKeys) entry(hash string) *hubKeyEntry {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.m[hash]
	if e == nil {
		if len(h.m) >= hubKeyMaxKept { // someone is guessing keys: forget the guesses first
			for k, x := range h.m {
				if x.sub == "" {
					delete(h.m, k)
				}
			}
			if len(h.m) >= hubKeyMaxKept {
				clear(h.m)
			}
		}
		e = &hubKeyEntry{}
		h.m[hash] = e
	}
	return e
}

// drop forgets the given keys, or every key of the account when none is named (or the hub says so).
func (h *hubKeys) drop(sub string, hashes []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.gen++
	for _, x := range hashes {
		delete(h.m, strings.ToLower(x))
	}
	if len(hashes) == 0 && sub != "" {
		for k, e := range h.m {
			if e.sub == sub {
				delete(h.m, k)
			}
		}
	}
}

// sweep frees what is too old to be of use.
func (h *hubKeys) sweep() {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	for k, e := range h.m {
		if e.mu.TryLock() {
			if now.Sub(e.at) > hubKeyInactiveTTL && now.Sub(e.goodAt) > hubKeyStaleTTL {
				delete(h.m, k)
			}
			e.mu.Unlock()
		}
	}
}

// hubKey says what the hub knows about a key, from memory when the answer is fresh.
func (a *App) hubKey(ctx context.Context, hash string) (*hubKeyAnswer, error) {
	h := a.hubKeys
	e := h.entry(hash)
	e.mu.Lock()
	defer e.mu.Unlock()
	now := h.now()
	if e.ans != nil {
		ttl := hubKeyInactiveTTL
		if e.ans.Active {
			ttl = hubKeyActiveTTL
		}
		if now.Sub(e.at) < ttl {
			return e.ans, nil
		}
	}
	for try := 0; ; try++ {
		h.mu.Lock()
		gen, down := h.gen, now.Before(h.downUntil)
		h.mu.Unlock()
		var ans *hubKeyAnswer
		err := errHubKeysDown
		if !down {
			// The caller going away must not count as the hub being down.
			ans, err = a.askHubKey(context.WithoutCancel(ctx), hash)
		}
		if err != nil {
			if !down {
				a.log.Warn("HOP ID keys: the hub did not answer", "err", err)
				h.mu.Lock()
				h.downUntil = h.now().Add(hubKeyRetry)
				h.mu.Unlock()
			}
			if e.good != nil && now.Sub(e.goodAt) < hubKeyStaleTTL {
				return e.good, nil
			}
			return nil, errHubKeysDown
		}
		h.mu.Lock()
		if h.gen != gen && try == 0 { // a key was revoked while the hub was answering: ask once more
			h.mu.Unlock()
			continue
		}
		e.at, e.ans = h.now(), ans
		if ans.Active {
			e.good, e.goodAt, e.sub = ans, e.at, ans.Account.Sub
		} else {
			e.good, e.goodAt, e.sub = nil, time.Time{}, ""
		}
		h.mu.Unlock()
		return ans, nil
	}
}

func (a *App) askHubKey(ctx context.Context, hash string) (*hubKeyAnswer, error) {
	ctx, cancel := context.WithTimeout(ctx, famRegTimeout)
	defer cancel()
	t := a.hubRegTrip()
	body, _ := json.Marshal(map[string]string{"token_hash": hash})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.base+introspectPath, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, v := range hop.Headers("pixelhop", t.secret, "system", http.MethodPost, introspectPath, body) {
		req.Header[k] = v
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := t.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("answer %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, hubKeyMaxBody))
	if err != nil {
		return nil, err
	}
	// "active" decides everything, so an answer without it (another page, a proxy's error) is no answer.
	var seen struct {
		Active *bool `json:"active"`
	}
	var ans hubKeyAnswer
	if err := json.Unmarshal(raw, &seen); err != nil || seen.Active == nil {
		return nil, errors.New("not an answer about a key")
	}
	if err := json.Unmarshal(raw, &ans); err != nil {
		return nil, err
	}
	if ans.Active && ans.Account.Sub == "" {
		return nil, errors.New("an active key without an account")
	}
	return &ans, nil
}

// errHubUnverified means the hub account's e-mail is not confirmed: such an account cannot sign in here either.
var errHubUnverified = errors.New("the HOP ID e-mail address is not verified")

// hubKeyUser is the local account of a key's owner: the one HOP ID sign-in uses, made on first use for
// someone who never opened PixelHop. An account that is already linked is left as it is; its profile
// changes with the hub's own profile messages, not with every request.
func (a *App) hubKeyUser(ctx context.Context, acc *hubKeyAccount) (*db.User, error) {
	u, err := a.db.UserByHelink(ctx, acc.Sub)
	if !errors.Is(err, db.ErrNotFound) {
		return u, err
	}
	// From here the e-mail decides which local account it is, so it must be the person's own.
	if acc.Email == "" || acc.Verified == nil || !*acc.Verified {
		return nil, errHubUnverified
	}
	a.hubKeys.link.Lock()
	defer a.hubKeys.link.Unlock()
	t := &helinkTicket{Sub: acc.Sub, Email: acc.Email, Name: acc.Name, Avatar: acc.Avatar, Username: acc.Username,
		Bio: acc.Bio, Website: acc.Website, ShowOwner: acc.ShowOwner, Roles: acc.Roles}
	if t.Roles == nil {
		if _, err := a.db.UserByEmail(ctx, acc.Email); errors.Is(err, db.ErrNotFound) {
			t.Roles = []string{} // "the first account is the admin" is for people signing in, not for keys
		}
	}
	u, err = a.linkHelinkUser(ctx, t)
	if err != nil {
		if again, err2 := a.db.UserByHelink(ctx, acc.Sub); err2 == nil { // a sign-in made it at the same moment
			return again, nil
		}
		return nil, err
	}
	if !u.Username.Valid {
		u.Username.String, u.Username.Valid = a.suggestUsername(ctx, u), true
		if err := a.db.UpdateUser(ctx, u); err != nil {
			return nil, err
		}
	}
	return u, nil
}
