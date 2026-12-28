// Package config reads PixelHop's settings from environment variables.
// Every setting has a sane default, so `pixelhop serve` works with none set.
package config

import (
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Addr    string // listen address, e.g. ":8080"
	BaseURL string // public URL without trailing slash, e.g. "https://pixel.hel.ink"
	// LinkURL is where shared links point (image and album pages, files):
	// another host that also reaches this server, e.g. "https://p.hel.ink"
	// when the app moved and old links must keep working. Defaults to BaseURL.
	LinkURL  string
	DataDir  string // SQLite database + local image storage
	SiteName string

	MaxUploadBytes int64
	MaxMediaBytes  int64 // videos and PDFs (uploaded in pieces, then compressed)
	GuestMaxBytes  int64 // any one file from someone not signed in
	MaxPixels      int64 // decompression-bomb guard (width*height)
	MaxBatch       int   // files per upload request
	MinFreeMB      int   // disk reserve; nonpositive values use 1024 MB
	ReadOnly       bool  // maintenance: uploads are paused, everything online keeps working
	MinFreePercent int   // disk reserve percentage; nonpositive values use 5

	GuestUploads     bool
	GuestAlbumMax    int // images an album made by a guest may hold (0 = no limit)
	GuestTTLDays     int // days a new guest upload stays online (0 = keep until deleted)
	GuestDailyMax    int // files one guest address may upload per rolling 24 hours (0 = no limit)
	Registration     bool
	ShareStorage     bool  // one stored file for the same picture uploaded by different people
	DefaultQuota     int64 // bytes per new account
	InactiveDays     int   // delete images not viewed for N days (0 = never)
	TrustedProxies   []netip.Prefix
	UploadsPerMinute int

	// The API, for requests that bring a key: how many keys an account may have, and how many requests all
	// its keys make together (writes are everything but GET). 0 = no limit. The names are the family's, so
	// every HOP app on a server reads the same numbers; for HOP ID keys the hub's answer decides.
	APIMaxKeys         int
	APIPerMinute       int
	APIPerHour         int
	APIWritesPerMinute int
	APIWritesPerHour   int

	Storage   string // "local" or "s3"
	S3        S3Config
	GoogleID  string
	GoogleKey string
	// GoogleRedirect must match the URI registered in Google Cloud Console.
	// PixelHop 2 used /auth/google-callback; both paths work.
	GoogleRedirect string

	AdminEmail string // shown on legal pages / DMCA contact

	// HEL.ink accounts: when both are set, people sign in with their HEL.ink
	// account and PixelHop's own sign-up, password reset and Google login
	// are handed over to HEL.ink.
	HelinkURL        string
	HelinkSecret     string
	HelinkSecretPrev string
	// HOP App Protocol: which callers may use the signed /hop/* admin API
	// (slugs sent in X-HOP-App, signed with HelinkSecret).
	HopAdminClients []string
	// ControlURL is where the HOP control center lives. When set, /admin
	// sends admins there; the built-in admin pages are gone.
	ControlURL string
	// MediaClients are the HOP apps that may list a member's files on their
	// behalf (GET /api/v1/me/media signed as the app, X-HOP-Actor = HOP ID);
	// BioHop's media picker. They are not admin clients.
	MediaClients []string
	// mediaSecrets holds a client's own secret (HOP_SSO_SECRET_<APP>) for a
	// family that uses one secret per app; without it the shared SSO secret
	// verifies the client's calls too.
	mediaSecrets map[string]string
	// PickerSecret (HOP_PICKER_SECRET) verifies the media clients' calls with
	// a secret the hub never uses, so PixelHop need not hold another app's
	// SSO secret. Accepted next to the older secrets while a family moves.
	PickerSecret string

	// StoreClients are the HOP apps that may store a file in a member's library
	// on their behalf (POST /hop/media, FileHop's "Save to PixelHop"). Each one
	// needs its own secret in HOP_STORE_SECRET_<APP>; without it the app is not
	// accepted, and neither the SSO secret nor the picker secret ever is.
	StoreClients []string
	storeSecrets map[string]string

	// Cloudflare Turnstile on PixelHop's own sign-in and sign-up forms.
	TurnstileSiteKey string
	TurnstileSecret  string

	// Optional background-removal service (see tools/rembg-server.py).
	RembgURL    string
	RembgPerDay int
}

type S3Config struct {
	Endpoint  string // https://s3.example.com
	Region    string
	Bucket    string
	AccessKey string
	SecretKey string
	PathStyle bool
	PublicURL string // optional CDN base; if set, image URLs redirect there
}

// Cloudflare's published ranges, used when TRUSTED_PROXIES=cloudflare.
var cloudflare = []string{
	"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22",
	"141.101.64.0/18", "108.162.192.0/18", "190.93.240.0/20", "188.114.96.0/20",
	"197.234.240.0/22", "198.41.128.0/17", "162.158.0.0/15", "104.16.0.0/13",
	"104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22",
	"2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32",
	"2405:8100::/32", "2a06:98c0::/29", "2c0f:f248::/32",
}

var cloudflareNets = func() (out []netip.Prefix) {
	for _, r := range cloudflare {
		out = append(out, netip.MustParsePrefix(r))
	}
	return
}()

// Cloudflare reports whether ip is one of Cloudflare's own.
func Cloudflare(ip netip.Addr) bool {
	return slices.ContainsFunc(cloudflareNets, func(p netip.Prefix) bool { return p.Contains(ip) })
}

func Load() (*Config, error) {
	c := &Config{
		Addr:             env("PIXELHOP_ADDR", ":8080"),
		BaseURL:          strings.TrimRight(env("PIXELHOP_BASE_URL", "http://localhost:8080"), "/"),
		DataDir:          env("PIXELHOP_DATA", "./data"),
		SiteName:         env("PIXELHOP_SITE_NAME", "PixelHop"),
		MaxUploadBytes:   int64(envInt("PIXELHOP_MAX_UPLOAD_MB", 20)) << 20,
		MaxMediaBytes:    int64(envInt("PIXELHOP_MAX_MEDIA_MB", 100)) << 20,
		GuestMaxBytes:    int64(envInt("PIXELHOP_GUEST_MAX_MB", 20)) << 20,
		MaxPixels:        int64(envInt("PIXELHOP_MAX_MEGAPIXELS", 80)) * 1_000_000,
		MaxBatch:         envInt("PIXELHOP_MAX_BATCH", 20),
		MinFreeMB:        envInt("PIXELHOP_MIN_FREE_MB", 1024),
		ReadOnly:         envBool("PIXELHOP_READ_ONLY", false),
		MinFreePercent:   envInt("PIXELHOP_MIN_FREE_PERCENT", 5),
		GuestUploads:     envBool("PIXELHOP_GUEST_UPLOADS", true),
		GuestAlbumMax:    envInt("PIXELHOP_GUEST_ALBUM_MAX", 10),
		GuestDailyMax:    envInt("PIXELHOP_GUEST_DAILY_MAX", 25),
		GuestTTLDays:     envInt("PIXELHOP_GUEST_TTL_DAYS", 30),
		Registration:     envBool("PIXELHOP_REGISTRATION", true),
		ShareStorage:     envBool("PIXELHOP_SHARE_STORAGE", true),
		DefaultQuota:     int64(envInt("PIXELHOP_DEFAULT_QUOTA_MB", 128)) << 20,
		InactiveDays:     envInt("PIXELHOP_INACTIVE_DAYS", 0),
		UploadsPerMinute: envInt("PIXELHOP_UPLOADS_PER_MINUTE", 30),

		APIMaxKeys:         envInt("HOP_API_MAX_KEYS", 10),
		APIPerMinute:       envInt("HOP_API_PER_MINUTE", 60),
		APIPerHour:         envInt("HOP_API_PER_HOUR", 600),
		APIWritesPerMinute: envInt("HOP_API_WRITES_PER_MINUTE", 30),
		APIWritesPerHour:   envInt("HOP_API_WRITES_PER_HOUR", 300),

		Storage: env("PIXELHOP_STORAGE", "local"),
		S3: S3Config{
			Endpoint:  strings.TrimRight(env("S3_ENDPOINT", ""), "/"),
			Region:    env("S3_REGION", "auto"),
			Bucket:    env("S3_BUCKET", ""),
			AccessKey: env("S3_ACCESS_KEY", ""),
			SecretKey: env("S3_SECRET_KEY", ""),
			PathStyle: envBool("S3_PATH_STYLE", true),
			PublicURL: strings.TrimRight(env("S3_PUBLIC_URL", ""), "/"),
		},
		GoogleID:   env("GOOGLE_CLIENT_ID", ""),
		GoogleKey:  env("GOOGLE_CLIENT_SECRET", ""),
		AdminEmail: env("PIXELHOP_CONTACT_EMAIL", ""),
	}

	for _, raw := range strings.Split(env("PIXELHOP_TRUSTED_PROXIES", ""), ",") {
		raw = strings.TrimSpace(raw)
		switch {
		case raw == "":
			continue
		case raw == "cloudflare":
			c.TrustedProxies = append(c.TrustedProxies, cloudflareNets...)
		default:
			if !strings.Contains(raw, "/") {
				if a, err := netip.ParseAddr(raw); err == nil {
					raw = netip.PrefixFrom(a, a.BitLen()).String()
				}
			}
			p, err := netip.ParsePrefix(raw)
			if err != nil {
				return nil, fmt.Errorf("PIXELHOP_TRUSTED_PROXIES: %q: %w", raw, err)
			}
			c.TrustedProxies = append(c.TrustedProxies, p)
		}
	}

	c.GoogleRedirect = env("GOOGLE_REDIRECT_URI", c.BaseURL+"/auth/google/callback")
	c.HelinkURL = strings.TrimRight(env("HELINK_URL", ""), "/")
	c.HelinkSecret = env("HELINK_SSO_SECRET", env("HOP_SSO_SECRET_PIXELHOP", env("HOP_SSO_SECRET", "")))
	c.HelinkSecretPrev = env("HELINK_SSO_SECRET_PREV", env("HOP_SSO_SECRET_PREV", ""))
	for _, s := range strings.Split(env("HOP_ADMIN_CLIENTS", "imperium,helink"), ",") {
		if s = strings.TrimSpace(s); s != "" {
			c.HopAdminClients = append(c.HopAdminClients, s)
		}
	}
	c.ControlURL = strings.TrimRight(env("PIXELHOP_CONTROL_URL", ""), "/")
	c.mediaSecrets = map[string]string{}
	if v := os.Getenv("HOP_PICKER_SECRET"); len(v) >= 32 {
		c.PickerSecret = v
	}
	for _, s := range strings.Split(env("PIXELHOP_MEDIA_CLIENTS", "biohop"), ",") {
		if s = strings.ToLower(strings.TrimSpace(s)); s != "" {
			c.MediaClients = append(c.MediaClients, s)
			ownKey := "HOP_SSO_SECRET_" + strings.ToUpper(strings.ReplaceAll(s, "-", "_"))
			if own := os.Getenv(ownKey); len(own) >= 32 {
				c.mediaSecrets[s] = own
			}
		}
	}
	c.storeSecrets = map[string]string{}
	for _, s := range strings.Split(env("PIXELHOP_STORE_CLIENTS", ""), ",") {
		if s = strings.ToLower(strings.TrimSpace(s)); s != "" {
			c.StoreClients = append(c.StoreClients, s)
			ownKey := "HOP_STORE_SECRET_" + strings.ToUpper(strings.ReplaceAll(s, "-", "_"))
			if own := os.Getenv(ownKey); len(own) >= 32 {
				if c.secretInUse(own) {
					// A store secret must be its own: never the hub, picker or media-client secret, nor another store client's.
					slog.Warn("store secret refused: it equals another HOP secret; the client stays off", "client", s, "env", ownKey)
					continue
				}
				c.storeSecrets[s] = own
			}
		}
	}
	c.LinkURL = strings.TrimRight(env("PIXELHOP_LINK_URL", c.BaseURL), "/")
	if c.LinkURL != c.BaseURL {
		lu, err := url.Parse(c.LinkURL)
		bu, _ := url.Parse(c.BaseURL)
		if err != nil || lu.Host == "" || (lu.Scheme != "http" && lu.Scheme != "https") || lu.Path != "" || lu.RawQuery != "" {
			return nil, fmt.Errorf("PIXELHOP_LINK_URL: %q must be a site address like https://links.example.com, with no path", c.LinkURL)
		}
		if bu != nil && strings.EqualFold(lu.Host, bu.Host) {
			return nil, fmt.Errorf("PIXELHOP_LINK_URL must be on another host than PIXELHOP_BASE_URL")
		}
	}
	c.TurnstileSiteKey = env("TURNSTILE_SITE_KEY", "")
	c.TurnstileSecret = env("TURNSTILE_SECRET_KEY", "")
	c.RembgURL = strings.TrimRight(env("PIXELHOP_REMBG_URL", ""), "/")
	c.RembgPerDay = envInt("PIXELHOP_REMBG_PER_DAY", 30)
	if c.HelinkURL != "" && len(c.HelinkSecret) < 32 {
		return nil, fmt.Errorf("HELINK_SSO_SECRET must be at least 32 characters (the same value as PIXELHOP_SSO_SECRET on HEL.ink)")
	}

	if c.Storage == "s3" && (c.S3.Endpoint == "" || c.S3.Bucket == "" || c.S3.AccessKey == "") {
		return nil, fmt.Errorf("PIXELHOP_STORAGE=s3 needs S3_ENDPOINT, S3_BUCKET, S3_ACCESS_KEY and S3_SECRET_KEY")
	}
	if c.Storage != "s3" && c.Storage != "local" {
		return nil, fmt.Errorf("PIXELHOP_STORAGE must be local or s3, got %q", c.Storage)
	}
	return c, nil
}

// SecureCookies is true when the site is served over HTTPS.
func (c *Config) SecureCookies() bool { return strings.HasPrefix(c.BaseURL, "https://") }

// SSOEnabled reports whether accounts come from HEL.ink.
func (c *Config) SSOEnabled() bool { return c.HelinkURL != "" && c.HelinkSecret != "" }

// HelinkSecrets returns valid candidate secrets (current and previous) for zero-downtime rotation.
func (c *Config) HelinkSecrets() []string {
	var s []string
	if len(c.HelinkSecret) >= 32 {
		s = append(s, c.HelinkSecret)
	}
	if len(c.HelinkSecretPrev) >= 32 {
		s = append(s, c.HelinkSecretPrev)
	}
	return s
}

// MediaClient reports whether app may list members' files on their behalf.
func (c *Config) MediaClient(app string) bool {
	for _, s := range c.MediaClients {
		if s == app {
			return true
		}
	}
	return false
}

// MediaClientSecrets returns the secrets that verify a media client's calls:
// HOP_PICKER_SECRET when set, then the app's own (HOP_SSO_SECRET_<APP>) when
// the family keeps one secret per app, else the shared SSO secret and its
// predecessor. Once every picker signs with HOP_PICKER_SECRET, the copy of
// another app's SSO secret can be removed from this server.
func (c *Config) MediaClientSecrets(app string) []string {
	var s []string
	if c.PickerSecret != "" {
		s = append(s, c.PickerSecret)
	}
	if own, ok := c.mediaSecrets[app]; ok {
		return append(s, own)
	}
	return append(s, c.HelinkSecrets()...)
}

// secretInUse reports whether v equals a secret that serves another purpose: the SSO secrets (current,
// previous, shared), the picker secret, a media client's own secret or another store client's secret.
func (c *Config) secretInUse(v string) bool {
	for _, o := range c.HelinkSecrets() {
		if o == v {
			return true
		}
	}
	if c.PickerSecret == v {
		return true
	}
	for _, o := range c.mediaSecrets {
		if o == v {
			return true
		}
	}
	for _, o := range c.storeSecrets {
		if o == v {
			return true
		}
	}
	return false
}

// StoreClientsConfigured reports whether any app may store files for members.
func (c *Config) StoreClientsConfigured() bool { return len(c.storeSecrets) > 0 }

// StoreClient reports whether app may store files on a member's behalf: it is
// listed in PIXELHOP_STORE_CLIENTS and has its own secret.
func (c *Config) StoreClient(app string) bool {
	_, ok := c.storeSecrets[app]
	return ok
}

// StoreClientSecrets is the one secret that verifies a store client's calls.
func (c *Config) StoreClientSecrets(app string) []string {
	if s, ok := c.storeSecrets[app]; ok {
		return []string{s}
	}
	return nil
}

// TurnstileEnabled reports whether forms carry a Cloudflare Turnstile check.
func (c *Config) TurnstileEnabled() bool { return c.TurnstileSiteKey != "" && c.TurnstileSecret != "" }

// GoogleEnabled reports whether "Sign in with Google" is configured.
// With a hub the only way in is HOP ID, so the direct Google sign-in is off there.
func (c *Config) GoogleEnabled() bool {
	return !c.SSOEnabled() && c.GoogleID != "" && c.GoogleKey != ""
}

const SessionTTL = 30 * 24 * time.Hour

func env(k, def string) string {
	if v, ok := os.LookupEnv(k); ok && v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(k)); err == nil {
		return v
	}
	return def
}

func envBool(k string, def bool) bool {
	if v, err := strconv.ParseBool(os.Getenv(k)); err == nil {
		return v
	}
	return def
}
