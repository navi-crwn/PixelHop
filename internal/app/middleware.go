package app

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/navi-crwn/pixelhop/internal/config"
)

type ctxKey int

const (
	keyIP ctxKey = iota
	keyUser
	keyViaAPIKey
)

func clientIP(r *http.Request) string {
	ip, _ := r.Context().Value(keyIP).(string)
	return ip
}

// visitorIP works out the visitor's address. Forwarding headers are only believed when the connection comes
// from a configured trusted proxy; otherwise anyone could pick their own address and dodge limits and bans.
//
// Each proxy notes who connected to it at the right end of X-Forwarded-For, so the list is read from the right
// for as long as the notes are by proxies we trust. CF-Connecting-IP says who the visitor behind Cloudflare
// is, but anyone can type that header: it counts only when the connection it came in on is Cloudflare's.
// That is seen from the address, whether or not "cloudflare" is in PIXELHOP_TRUSTED_PROXIES.
func (a *App) visitorIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	at, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	before := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
	if r.Header.Get("X-Forwarded-For") == "" {
		before = []string{r.Header.Get("X-Real-IP")}
	}
	at = at.Unmap()
	for believed := a.trusted(at); believed; believed = a.trusted(at) || config.Cloudflare(at) {
		if config.Cloudflare(at) {
			if ip, err := netip.ParseAddr(strings.TrimSpace(r.Header.Get("CF-Connecting-IP"))); err == nil {
				return ip.Unmap().String()
			}
		}
		if len(before) == 0 {
			break
		}
		ip, err := netip.ParseAddr(strings.TrimSpace(before[len(before)-1]))
		if err != nil {
			break
		}
		at, before = ip.Unmap(), before[:len(before)-1]
	}
	return at.String()
}

func (a *App) withIP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), keyIP, a.visitorIP(r))))
	})
}

// limitKey is what limits and bans count for an address: an IPv4 address whole, an IPv6 address by its /64,
// the smallest block one connection gets. Whoever has one can use any of the 2^64 addresses in it.
func limitKey(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	if addr = addr.Unmap(); addr.Is4() {
		return addr.String()
	}
	return netip.PrefixFrom(addr.WithZone(""), 64).Masked().String()
}

// limitIP is limitKey for the visitor.
func limitIP(r *http.Request) string { return limitKey(clientIP(r)) }

func (a *App) trusted(ip netip.Addr) bool {
	ip = ip.Unmap()
	if ip.IsLoopback() && len(a.cfg.TrustedProxies) > 0 {
		return true
	}
	for _, p := range a.cfg.TrustedProxies {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), interest-cohort=()")
		if noIndexPath(r.URL.Path) {
			h.Set("X-Robots-Tag", "noindex")
		}
		next.ServeHTTP(w, r)
	})
}

// csrf rejects cross-site form posts made with the visitor's cookies.
// Requests that authenticate with an API key don't use cookies at all, so
// they skip the check and may come from anywhere (CORS is allowed for them).
func csrf(next http.Handler) http.Handler {
	cop := http.NewCrossOriginProtection()
	protected := cop.Handler(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/hop/") { // signed server-to-server calls, no cookies
			next.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Access-Control-Allow-Origin", "*")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE")
			w.Header().Set("Access-Control-Expose-Headers", "RateLimit-Limit, RateLimit-Remaining, RateLimit-Reset, X-RateLimit-Limit, X-RateLimit-Remaining, X-RateLimit-Reset, Retry-After")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			if r.Header.Get("Authorization") != "" {
				next.ServeHTTP(w, r)
				return
			}
		}
		protected.ServeHTTP(w, r)
	})
}

// banList caches the IP ban table; it is reloaded every 30s or right after
// an admin changes it.
type banList struct {
	mu     sync.Mutex
	ips    map[string]bool
	loaded time.Time
}

func (a *App) banned(r *http.Request) bool {
	b := &a.bans
	b.mu.Lock()
	defer b.mu.Unlock()
	if time.Since(b.loaded) > 30*time.Second {
		// Read to the end when the visitor hangs up, and keep the old list when it cannot be read: an empty one
		// would lift every ban.
		if bans, err := a.db.Bans(context.WithoutCancel(r.Context())); err == nil {
			b.ips = map[string]bool{}
			for _, x := range bans {
				b.ips[limitKey(x.IP)] = true
			}
			b.loaded = time.Now()
		} else {
			a.log.Error("read bans", "err", err)
		}
	}
	return b.ips[limitIP(r)]
}

func (a *App) invalidateBans() {
	a.bans.mu.Lock()
	a.bans.loaded = time.Time{}
	a.bans.mu.Unlock()
}

// checkBan stops banned addresses from changing anything; they can still
// look at pages and images.
func (a *App) checkBan(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !strings.HasPrefix(r.URL.Path, "/hop/") && a.banned(r) {
			a.fail(w, r, http.StatusForbidden, a.tr(r, "This address is blocked. If you think this is a mistake, contact the site owner."))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *App) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				a.log.Error("panic", "err", fmt.Sprint(v), "path", logPath(r.URL.Path), "stack", string(debug.Stack()))
				http.Error(w, a.tr(r, "Something went wrong on our side."), http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
	n      int64
}

func (s *statusWriter) WriteHeader(c int) { s.status = c; s.ResponseWriter.WriteHeader(c) }
func (s *statusWriter) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = 200
	}
	n, err := s.ResponseWriter.Write(b)
	s.n += int64(n)
	return n, err
}
func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func (a *App) accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		if strings.HasPrefix(r.URL.Path, "/static/") || r.URL.Path == "/healthz" {
			return
		}
		a.log.Info("req", "m", r.Method, "p", logPath(r.URL.Path), "s", sw.status, "b", sw.n, "ms", time.Since(start).Milliseconds())
	})
}

// logPath is the path as the log may have it. A guest's delete link works until the file is gone, so whoever reads
// the log could delete the file: the secret part is left out.
func logPath(p string) string {
	if rest, ok := strings.CutPrefix(p, "/delete/"); ok {
		if id, _, ok := strings.Cut(rest, "/"); ok {
			return "/delete/" + id + "/***"
		}
	}
	return p
}

// ---- rate limiting ----

// limiter is a fixed-window counter per (action, key). It lives in memory:
// PixelHop is one process, and limits resetting on restart is harmless.
type limiter struct {
	mu sync.Mutex
	m  map[string]*window
}

type window struct {
	start time.Time
	per   time.Duration // the window's own length: a day for the AI tools, a minute for uploads
	n     int
}

func newLimiter() *limiter {
	l := &limiter{m: map[string]*window{}}
	go func() {
		for range time.Tick(5 * time.Minute) {
			l.sweep(time.Now())
		}
	}()
	return l
}

// sweep frees the windows that have run their own length. A fixed hour here
// once dropped the AI tools' daily counts after an hour, so "per day" became
// "per hour".
func (l *limiter) sweep(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for k, w := range l.m {
		if now.Sub(w.start) > w.per {
			delete(l.m, k)
		}
	}
}

// allow counts one event and reports whether key is still under max per per.
func (l *limiter) allow(key string, max int, per time.Duration) bool {
	return l.allowAt(key, max, per, time.Now())
}

// give takes back one event counted at or after since, for an action that did not happen after all
// (the AI service failed). It never goes below zero and leaves a window that started later alone.
func (l *limiter) give(key string, since time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if w := l.m[key]; w != nil && !w.start.After(since) && w.n > 0 {
		w.n--
	}
}

func (l *limiter) allowAt(key string, max int, per time.Duration, now time.Time) bool {
	if max <= 0 {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	w := l.m[key]
	if w == nil || now.Sub(w.start) > per {
		w = &window{start: now, per: per}
		l.m[key] = w
	}
	if w.n >= max { // a refusal is not counted, so a give() makes room again
		return false
	}
	w.n++
	return true
}

// seen remembers (ip, image) pairs so one visitor refreshing a page counts
// as one view per hour.
type seen struct {
	mu  sync.Mutex
	m   map[string]time.Time
	ttl time.Duration
}

func newSeen(ttl time.Duration) *seen {
	s := &seen{m: map[string]time.Time{}, ttl: ttl}
	go func() {
		for range time.Tick(10 * time.Minute) {
			s.mu.Lock()
			for k, t := range s.m {
				if time.Since(t) > s.ttl {
					delete(s.m, k)
				}
			}
			s.mu.Unlock()
		}
	}()
	return s
}

func (s *seen) first(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.m[key]; ok && time.Since(t) < s.ttl {
		return false
	}
	s.m[key] = time.Now()
	return true
}
