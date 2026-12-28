package app

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

// Who the visitor is, for each way PixelHop can be reached. 104.16.0.9 and 2606:4700::9 are Cloudflare's.
func TestVisitorAddress(t *testing.T) {
	loop := []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}
	withCF := append([]netip.Prefix{netip.MustParsePrefix("104.16.0.0/13"), netip.MustParsePrefix("2606:4700::/32")}, loop...)
	for name, tc := range map[string]struct {
		trusted            []netip.Prefix
		peer, xff, cf, xri string
		want               string
	}{
		"no proxy, headers typed":                       {nil, "203.0.113.5:1", "1.1.1.1", "2.2.2.2", "", "203.0.113.5"},
		"nginx":                                         {loop, "127.0.0.1:1", "203.0.113.5", "", "", "203.0.113.5"},
		"nginx, CF-Connecting-IP typed":                 {loop, "127.0.0.1:1", "203.0.113.5", "2.2.2.2", "", "203.0.113.5"},
		"nginx, both typed":                             {loop, "127.0.0.1:1", "104.16.0.9, 203.0.113.5", "2.2.2.2", "", "203.0.113.5"},
		"nginx, both typed, cloudflare listed":          {withCF, "127.0.0.1:1", "104.16.0.9, 203.0.113.5", "2.2.2.2", "", "203.0.113.5"},
		"Cloudflare, nginx":                             {loop, "127.0.0.1:1", "203.0.113.5, 104.16.0.9", "203.0.113.5", "", "203.0.113.5"},
		"Cloudflare, nginx, cloudflare listed":          {withCF, "127.0.0.1:1", "203.0.113.5, 104.16.0.9", "203.0.113.5", "", "203.0.113.5"},
		"Cloudflare over IPv6, nginx":                   {loop, "127.0.0.1:1", "203.0.113.5, 2606:4700::9", "2001:db8::5", "", "2001:db8::5"},
		"Cloudflare, X-Forwarded-For typed":             {loop, "127.0.0.1:1", "9.9.9.9, 203.0.113.5, 104.16.0.9", "203.0.113.5", "", "203.0.113.5"},
		"Cloudflare without its header":                 {loop, "127.0.0.1:1", "9.9.9.9, 203.0.113.5, 104.16.0.9", "", "", "203.0.113.5"},
		"Cloudflare, nginx that restores the address":   {loop, "127.0.0.1:1", "203.0.113.5, 203.0.113.5", "203.0.113.5", "", "203.0.113.5"},
		"Cloudflare straight to PixelHop":               {withCF, "104.16.0.9:1", "203.0.113.5", "203.0.113.5", "", "203.0.113.5"},
		"Cloudflare straight to PixelHop, not listed":   {nil, "104.16.0.9:1", "203.0.113.5", "203.0.113.5", "", "104.16.0.9"},
		"a tunnel on this machine":                      {loop, "127.0.0.1:1", "203.0.113.5", "203.0.113.5", "", "203.0.113.5"},
		"nginx that only sets X-Real-IP":                {loop, "127.0.0.1:1", "", "2.2.2.2", "203.0.113.5", "203.0.113.5"},
		"Cloudflare, nginx that only sets X-Real-IP":    {loop, "127.0.0.1:1", "", "203.0.113.5", "104.16.0.9", "203.0.113.5"},
		"an IPv4 address written as IPv6":               {loop, "127.0.0.1:1", "::ffff:203.0.113.5", "", "", "203.0.113.5"},
		"nginx passes nothing and a header is typed in": {loop, "127.0.0.1:1", "", "2.2.2.2", "", "127.0.0.1"},
	} {
		a, _ := ssoApp(t)
		a.cfg.TrustedProxies = tc.trusted
		req := httptest.NewRequest("GET", "/", nil)
		req.RemoteAddr = tc.peer
		for k, v := range map[string]string{"X-Forwarded-For": tc.xff, "CF-Connecting-IP": tc.cf, "X-Real-IP": tc.xri} {
			if v != "" {
				req.Header.Set(k, v)
			}
		}
		var got string
		a.withIP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = clientIP(r) })).ServeHTTP(httptest.NewRecorder(), req)
		if got != tc.want {
			t.Errorf("%s: %s, want %s", name, got, tc.want)
		}
	}
}

func TestAddressesCountPerConnection(t *testing.T) {
	for in, want := range map[string]string{
		"203.0.113.5": "203.0.113.5", "::ffff:203.0.113.5": "203.0.113.5", "2001:db8:1:2:3:4:5:6": "2001:db8:1:2::/64",
		"2001:db8:1:2::1": "2001:db8:1:2::/64", "2001:db8:1:3::1": "2001:db8:1:3::/64", "fe80::1%eth0": "fe80::/64", "strange": "strange",
	} {
		if got := limitKey(in); got != want {
			t.Errorf("limitKey(%s) = %s, want %s", in, got, want)
		}
	}
	a, h := ssoApp(t)
	from := func(ip string) int {
		req := httptest.NewRequest("POST", "/api/v1/uploads", nil)
		req.RemoteAddr = "[" + ip + "]:1"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	// A ban from before (one full address) holds for the whole connection, and no further.
	a.db.Ban(t.Context(), "2001:db8:1:2::1", "spam", 0)
	a.db.Ban(t.Context(), "2001:db8:1:2::7", "spam again", 0)
	a.db.Ban(t.Context(), "203.0.113.5", "spam", 0)
	a.invalidateBans()
	for ip, banned := range map[string]bool{"2001:db8:1:2::1": true, "2001:db8:1:2:9:9:9:9": true, "2001:db8:1:3::1": false} {
		if code := from(ip); (code == http.StatusForbidden) != banned {
			t.Errorf("%s: %d, banned should be %v", ip, code, banned)
		}
	}
	// The control center sees the address as it was banned, with what the ban covers, and lifts it.
	var list struct {
		Bans []struct{ IP, Covers string }
	}
	_, out := hopCall(t, h, "imperium", "GET", "/hop/x/ip", nil)
	decode(t, out.Data, &list)
	covers := map[string]string{}
	for _, b := range list.Bans {
		covers[b.IP] = b.Covers
	}
	if covers["2001:db8:1:2::1"] != "2001:db8:1:2::/64" || covers["203.0.113.5"] != "203.0.113.5" {
		t.Errorf("bans listed: %v", covers)
	}
	hopPost(t, h, "/hop/x/ip/actions", map[string]any{"action": "unban", "reason": "x", "params": map[string]any{"ip": "2001:db8:1:2::1"}})
	if code := from("2001:db8:1:2::1"); code == http.StatusForbidden {
		t.Error("still blocked after the ban was lifted")
	}
	if bans, _ := a.db.Bans(t.Context()); len(bans) != 1 || bans[0].IP != "203.0.113.5" {
		t.Errorf("bans left: %v", bans)
	}
}

// The guest limit counts a connection, not each of the addresses it can pick.
func TestGuestLimitCountsAnIPv6ConnectionOnce(t *testing.T) {
	a, h := ssoApp(t)
	a.db.SetSetting(t.Context(), "guest_uploads", "true")
	a.db.SetSetting(t.Context(), "guest_daily_max", "3")
	stored := 0
	for i := range 8 {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		fw, _ := mw.CreateFormFile("file", "a.png")
		fw.Write(testPNG(20+i, 20))
		mw.Close()
		req := httptest.NewRequest("POST", "/api/v1/upload", &body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.RemoteAddr = "[2001:db8:1:2::" + string(rune('1'+i)) + "]:1"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code < 300 {
			stored++
		}
	}
	if stored != 3 {
		t.Errorf("%d files stored from one connection, the limit is 3", stored)
	}
}
