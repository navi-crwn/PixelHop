package app

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/navi-crwn/pixelhop/internal/db"
	"github.com/navi-crwn/pixelhop/internal/hop"
)

// fakeHub answers POST /api/hop/tokens/introspect the way the hub does.
type fakeHub struct {
	*httptest.Server
	mu    sync.Mutex
	keys  map[string]map[string]any // by hash: the answer
	down  bool
	asked int
	onAsk func()
}

func (f *fakeHub) set(key string, answer map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keys[hashToken(key)] = answer
}

func (f *fakeHub) setDown(v bool) { f.mu.Lock(); f.down = v; f.mu.Unlock() }
func (f *fakeHub) count() int     { f.mu.Lock(); defer f.mu.Unlock(); return f.asked }

func hubKeyApp(t *testing.T) (*App, http.Handler, *fakeHub) {
	t.Helper()
	a, _ := ssoApp(t)
	f := &fakeHub{keys: map[string]map[string]any{}}
	var nonces hop.Nonces
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != introspectPath {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		if err := nonces.Verify(r, body, "pixelhop", []string{testSecret}, 5*time.Minute); err != nil || r.Method != "POST" || r.Header.Get("X-HOP-App") != "pixelhop" {
			t.Errorf("the hub would refuse this call: %v", err)
		}
		if bytes.Contains(body, []byte("hlk_")) {
			t.Error("the key itself was sent to the hub")
		}
		var q struct {
			TokenHash string `json:"token_hash"`
		}
		json.Unmarshal(body, &q)
		f.mu.Lock()
		f.asked++
		down, ans, hook := f.down, f.keys[q.TokenHash], f.onAsk
		f.mu.Unlock()
		if down {
			http.Error(w, "<html>bad gateway", http.StatusBadGateway)
			return
		}
		if ans == nil {
			ans = map[string]any{"active": false, "reason": "unknown"}
		}
		if hook != nil {
			hook()
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(ans)
	}))
	t.Cleanup(f.Close)
	a.cfg.HelinkURL = f.URL
	return a, a.Handler(), f
}

func hubKeyNamed(c string) string { return "hlk_" + strings.Repeat(c, 40) }

func activeKey(sub, email string, scopes ...string) map[string]any {
	return map[string]any{"active": true,
		"token": map[string]any{"id": "12", "name": "ShareX", "scopes": scopes, "expires_at": nil},
		"account": map[string]any{"sub": sub, "hop_id": sub, "username": "hopper" + sub, "name": "Hopper", "email": email, "avatar": "", "avatar_url": "",
			"bio": nil, "website": nil, "show_owner": true, "roles": []string{}, "status": "active", "verified": true},
		"limits": map[string]any{"per_minute": 60, "per_hour": 600, "writes_per_minute": 30, "writes_per_hour": 300, "key_per_hour": nil}}
}

func withKeyReq(h http.Handler, method, path, key string, body io.Reader) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, body)
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func uploadWith(h http.Handler, key string) *httptest.ResponseRecorder {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", "pic.png")
	fw.Write(testPNG(40, 30))
	mw.Close()
	req := httptest.NewRequest("POST", "/api/v1/upload", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+key)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// A HOP ID key works for someone who never opened PixelHop: the account is the one a sign-in would make.
func TestHubKeyMakesTheAccountOnFirstUse(t *testing.T) {
	a, h, hub := hubKeyApp(t)
	key := hubKeyNamed("a")
	hub.set(key, activeKey("501", "first@example.com", "pixel:upload"))
	// The first account of an empty install is not made an admin by a key.
	if rec := uploadWith(h, key); rec.Code != 200 {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body)
	}
	u, err := a.db.UserByHelink(t.Context(), "501")
	if err != nil || u.Email != "first@example.com" || !u.Username.Valid || u.Role != "user" {
		t.Fatalf("account: %+v (%v)", u, err)
	}
	if ims, n, _ := a.db.Images(t.Context(), db.ImageQuery{UserID: u.ID}); n != 1 || ims[0].UserID.Int64 != u.ID {
		t.Errorf("%d files on the account, want 1", n)
	}
	if !a.db.HubKeyUsed(t.Context(), u.ID) {
		t.Error("the use of a hub key is not remembered")
	}
	// Signing in afterwards lands on the same account.
	same, err := a.linkHelinkUser(t.Context(), &helinkTicket{Sub: "501", Email: "first@example.com", Roles: []string{}})
	if err != nil || same.ID != u.ID {
		t.Errorf("sign-in gives account %v (%v), want %d", same, err, u.ID)
	}
}

func TestHubKeyFindsLinkedAndMergedAccounts(t *testing.T) {
	a, h, hub := hubKeyApp(t)
	// Linked before: the row is used as it is.
	old := linked(t, a, "601", "linked@example.com")
	old.Name, old.QuotaBytes = "My own name", 5<<30
	a.db.UpdateUser(t.Context(), old)
	key := hubKeyNamed("b")
	hub.set(key, activeKey("601", "linked@example.com", "pixel:read"))
	me := func(k string) (int, string) {
		rec := withKeyReq(h, "GET", "/api/v1/me", k, nil)
		return rec.Code, rec.Body.String()
	}
	if code, body := me(key); code != 200 || !strings.Contains(body, "My own name") {
		t.Errorf("linked account: %d %s", code, body)
	}
	// Not linked yet, same verified e-mail: linked now, and the old key and sessions end like at a sign-in.
	local, oldKey := member(t, a, "local@example.com")
	session := sessionFor(t, a, local.ID)
	key2 := hubKeyNamed("c")
	hub.set(key2, activeKey("602", "local@example.com", "pixel:read"))
	if code, body := me(key2); code != 200 {
		t.Fatalf("account linked by its e-mail: %d %s", code, body)
	}
	if u, err := a.db.UserByHelink(t.Context(), "602"); err != nil || u.ID != local.ID {
		t.Errorf("linked to %v (%v), want the existing account", u, err)
	}
	if code, _ := me(oldKey); code != 401 {
		t.Errorf("the old key of an account that changed hands: %d, want 401", code)
	}
	if rec := fetch(h, "/dashboard", session); rec.Code != http.StatusSeeOther {
		t.Errorf("the old session of an account that changed hands: %d", rec.Code)
	}
	// Merged into another row: the key still finds the row that kept the HOP ID.
	into := linked(t, a, "603", "merged@example.com")
	from, _ := member(t, a, "older@example.com")
	if _, err := a.db.MergeUsers(t.Context(), from.ID, into.ID); err != nil {
		t.Fatal(err)
	}
	key3 := hubKeyNamed("d")
	hub.set(key3, activeKey("603", "merged@example.com", "pixel:upload"))
	if rec := uploadWith(h, key3); rec.Code != 200 {
		t.Fatalf("merged account: %d %s", rec.Code, rec.Body)
	}
	if _, n, _ := a.db.Images(t.Context(), db.ImageQuery{UserID: into.ID}); n != 1 {
		t.Errorf("%d files on the merged account, want 1", n)
	}
	// An address that is not confirmed links nothing, and makes nothing.
	un := activeKey("604", "someone@example.com", "pixel:read")
	un["account"].(map[string]any)["verified"] = false
	key4 := hubKeyNamed("e")
	hub.set(key4, un)
	if code, _ := me(key4); code != 403 {
		t.Errorf("unverified e-mail: %d, want 403", code)
	}
}

// Every API route has a scope, and each scope opens exactly its own routes.
func TestScopesOnEveryRoute(t *testing.T) {
	src, err := os.ReadFile("app.go")
	if err != nil {
		t.Fatal(err)
	}
	routes := regexp.MustCompile(`mux\.HandleFunc\("([A-Z]+) (/api/[^"]+|/oembed|/share)"`).FindAllStringSubmatch(string(src), -1)
	if len(routes) < 25 {
		t.Fatalf("only %d routes found", len(routes))
	}
	a, h, hub := hubKeyApp(t)
	keys := map[string]string{"pixel:read": hubKeyNamed("r"), "pixel:upload": hubKeyNamed("u"), "pixel:write": hubKeyNamed("w")}
	for s, k := range keys {
		x := activeKey("700", "scopes@example.com", s)
		x["limits"] = map[string]any{"per_minute": 5000, "per_hour": 5000, "writes_per_minute": 5000, "writes_per_hour": 5000}
		hub.set(k, x)
	}
	param := regexp.MustCompile(`\{[a-z]+\}`)
	found := map[string]bool{}
	for _, m := range routes {
		pattern := m[1] + " " + m[2]
		found[pattern] = true
		need, ok := apiScopes[pattern]
		if !ok {
			t.Errorf("%s has no scope in apiScopes", pattern)
			continue
		}
		for s, k := range keys {
			want := need == scopeAny || need == s || need == scopeUpload && s == scopeWrite
			rec := withKeyReq(h, m[1], param.ReplaceAllString(m[2], "nothing"), k, strings.NewReader("{}"))
			refused := rec.Code == http.StatusForbidden && strings.Contains(rec.Body.String(), "This key")
			if refused == want {
				t.Errorf("%s with %s: %d %s, want allowed=%v", pattern, s, rec.Code, strings.TrimSpace(rec.Body.String()), want)
			}
		}
	}
	for p := range apiScopes {
		if !found[p] {
			t.Errorf("apiScopes names %s, which is not a route", p)
		}
	}
	// The member pages take no key at all, or a leaked key could make more keys or delete the account.
	_, ph := member(t, a, "pages@example.com")
	for _, k := range []string{keys["pixel:read"], keys["pixel:write"], ph} {
		for _, p := range []string{"GET /dashboard", "GET /settings", "POST /settings/keys", "POST /settings/delete-account", "POST /settings/export"} {
			method, path, _ := strings.Cut(p, " ")
			if rec := withKeyReq(h, method, path, k, nil); rec.Code != http.StatusForbidden {
				t.Errorf("%s with a key: %d, want 403", p, rec.Code)
			}
		}
	}
	// A key reads your own private file; an upload-only key reads nothing.
	u, _ := a.db.UserByHelink(t.Context(), "700")
	id := upload(t, h, ph, 1)[0]
	a.db.ExecContext(t.Context(), `UPDATE images SET user_id=?, private=1 WHERE id=?`, u.ID, id)
	if rec := withKeyReq(h, "GET", "/i/"+id+".png", keys["pixel:read"], nil); rec.Code != 200 {
		t.Errorf("own private file with pixel:read: %d", rec.Code)
	}
	if rec := withKeyReq(h, "GET", "/i/"+id+".png", keys["pixel:upload"], nil); rec.Code != 403 {
		t.Errorf("own private file with pixel:upload: %d", rec.Code)
	}
}

func TestHubKeyAnswersAreKeptAndOutlastAnOutage(t *testing.T) {
	a, h, hub := hubKeyApp(t)
	now := time.Now()
	a.hubKeys.now = func() time.Time { return now }
	good, bad, unseen := hubKeyNamed("g"), hubKeyNamed("x"), hubKeyNamed("n")
	hub.set(good, activeKey("801", "cache@example.com", "pixel:read"))
	get := func(k string) *httptest.ResponseRecorder { return withKeyReq(h, "GET", "/api/v1/me", k, nil) }
	step := func(what, k string, want, asked int) {
		t.Helper()
		if rec := get(k); rec.Code != want || hub.count() != asked {
			t.Errorf("%s: %d after %d questions, want %d after %d", what, rec.Code, hub.count(), want, asked)
		}
	}
	step("first use", good, 200, 1)
	now = now.Add(59 * time.Second)
	step("within a minute", good, 200, 1)
	now = now.Add(2 * time.Second)
	step("after a minute", good, 200, 2)
	step("unknown key", bad, 401, 3)
	now = now.Add(29 * time.Second)
	step("unknown key within 30 s", bad, 401, 3)
	now = now.Add(2 * time.Second)
	step("unknown key after 30 s", bad, 401, 4)

	hub.setDown(true)
	now = now.Add(time.Minute)
	step("hub down, key known", good, 200, 5)
	step("hub down, not asked again at once", good, 200, 5)
	if rec := get(unseen); rec.Code != 503 || rec.Header().Get("Retry-After") == "" || !strings.Contains(rec.Body.String(), `"success":false`) {
		t.Errorf("hub down, key never seen: %d %q %s, want 503 with Retry-After", rec.Code, rec.Header().Get("Retry-After"), rec.Body)
	}
	now = now.Add(7 * time.Minute)
	step("eight minutes down", good, 200, 6)
	now = now.Add(3 * time.Minute)
	step("more than ten minutes down", good, 503, 7)
	hub.setDown(false)
	now = now.Add(hubKeyRetry)
	step("hub back", good, 200, 8)

	// Suspended and scope are 403, expired is 401, and none of them lives on through an outage.
	for reason, want := range map[string]int{"suspended": 403, "scope": 403, "expired": 401} {
		now = now.Add(2 * time.Minute)
		hub.set(good, map[string]any{"active": false, "reason": reason})
		if rec := get(good); rec.Code != want {
			t.Errorf("%s: %d, want %d", reason, rec.Code, want)
		}
		hub.setDown(true)
		now = now.Add(2 * time.Minute)
		if rec := get(good); rec.Code != 503 {
			t.Errorf("%s, then hub down: %d, want 503", reason, rec.Code)
		}
		hub.setDown(false)
		now = now.Add(hubKeyRetry)
	}
	// A key that ends while its answer is kept stops on time.
	ending := activeKey("801", "cache@example.com", "pixel:read")
	ending["token"].(map[string]any)["expires_at"] = now.Add(20 * time.Second).UTC().Format(time.RFC3339)
	hub.set(unseen, ending)
	if rec := get(unseen); rec.Code != 200 {
		t.Errorf("a key about to end: %d", rec.Code)
	}
	now = now.Add(21 * time.Second)
	if rec := get(unseen); rec.Code != 401 {
		t.Errorf("a key that has ended: %d, want 401", rec.Code)
	}
	// Text that cannot be a key costs no question.
	n := hub.count()
	for _, k := range []string{"hlk_", "hlk_short", "hlk_" + strings.Repeat("!", 40), "hlk_" + strings.Repeat("a", 5000)} {
		if rec := get(k); rec.Code != 401 {
			t.Errorf("%.20s: %d, want 401", k, rec.Code)
		}
	}
	if hub.count() != n {
		t.Error("the hub was asked about text that cannot be a key")
	}
}

func TestRevokedHubKeyStopsAtOnce(t *testing.T) {
	a, h, hub := hubKeyApp(t)
	one, two, other := hubKeyNamed("1"), hubKeyNamed("2"), hubKeyNamed("3")
	hub.set(one, activeKey("901", "rev@example.com", "pixel:read"))
	hub.set(two, activeKey("901", "rev@example.com", "pixel:read"))
	hub.set(other, activeKey("902", "rev2@example.com", "pixel:read"))
	code := func(k string) int { return withKeyReq(h, "GET", "/api/v1/me", k, nil).Code }
	event := func(id, typ string, data any) {
		t.Helper()
		if rec, _ := hopCall(t, h, "helink", "POST", "/hop/events", map[string]any{"id": id, "type": typ, "data": data}); rec.Code/100 != 2 {
			t.Fatalf("event %s: %d %s", typ, rec.Code, rec.Body)
		}
	}
	for _, k := range []string{one, two, other} {
		if c := code(k); c != 200 {
			t.Fatalf("before: %d", c)
		}
	}
	hub.setDown(true) // proves the kept answer is gone: without it there is nothing to go on
	event("e1", "api_tokens.revoked", map[string]any{"sub": "901", "hop_id": "901", "token_hashes": []string{hashToken(one)}})
	if a, b, c := code(one), code(two), code(other); a != 503 || b != 200 || c != 200 {
		t.Errorf("one key revoked: %d %d %d, want 503 200 200", a, b, c)
	}
	event("e2", "api_tokens.revoked", map[string]any{"sub": "901", "hop_id": "901", "token_hashes": []string{}})
	if b, c := code(two), code(other); b != 503 || c != 200 {
		t.Errorf("all keys revoked: %d %d, want 503 200", b, c)
	}
	event("e3", "account.deleted", map[string]any{"sub": "902", "hop_id": "902"})
	if c := code(other); c != 503 {
		t.Errorf("deleted account: %d, want 503", c)
	}
	if _, err := a.db.UserByHelink(t.Context(), "902"); err == nil {
		t.Error("the kept answer made the deleted account again")
	}
	// Events this version does not know are accepted whatever they carry.
	for i, data := range []any{nil, map[string]any{"sub": 5}, []int{1}, "text"} {
		event("u"+strconv.Itoa(i), "something.new", data)
	}

	// Revoked while the hub was still answering "active": that answer is not kept.
	hub.setDown(false)
	a.hubKeys.downUntil = time.Time{}
	hub.set(one, activeKey("901", "rev@example.com", "pixel:read"))
	hub.mu.Lock()
	hub.onAsk = func() {
		hub.mu.Lock()
		hub.onAsk = nil
		hub.keys[hashToken(one)] = map[string]any{"active": false, "reason": "unknown"}
		hub.mu.Unlock()
		a.hubKeys.drop("901", nil)
	}
	hub.mu.Unlock()
	if c := code(one); c != 401 {
		t.Errorf("revoked during the question: %d, want 401", c)
	}
}

func TestAPILimitsPerAccount(t *testing.T) {
	a, h, hub := hubKeyApp(t)
	u := linked(t, a, "950", "limits@example.com")
	mine := hubKeyNamed("m")
	ans := activeKey("950", "limits@example.com", "pixel:read", "pixel:write")
	ans["limits"] = map[string]any{"per_minute": 10, "per_hour": 100, "writes_per_minute": 3, "writes_per_hour": 50, "key_per_hour": nil}
	hub.set(mine, ans)
	ph := "ph_" + randomToken(24)
	a.db.InsertAPIKey(t.Context(), u.ID, "old", ph[:9], hashToken(ph))
	a.cfg.APIPerMinute, a.cfg.APIPerHour, a.cfg.APIWritesPerMinute, a.cfg.APIWritesPerHour = 10, 100, 3, 50

	num := func(rec *httptest.ResponseRecorder, name string) int {
		n, err := strconv.Atoi(rec.Header().Get(name))
		if err != nil {
			t.Errorf("header %s: %q", name, rec.Header().Get(name))
		}
		return n
	}
	rec := withKeyReq(h, "GET", "/api/v1/images", mine, nil)
	if num(rec, "RateLimit-Limit") != 10 || num(rec, "RateLimit-Remaining") != 9 || num(rec, "X-RateLimit-Limit") != 10 || num(rec, "X-RateLimit-Remaining") != 9 {
		t.Errorf("headers: %v", rec.Header())
	}
	if s := num(rec, "RateLimit-Reset"); s < 1 || s > 60 {
		t.Errorf("RateLimit-Reset %d, want seconds", s)
	}
	if at := int64(num(rec, "X-RateLimit-Reset")); at < time.Now().Unix() || at > time.Now().Unix()+61 {
		t.Errorf("X-RateLimit-Reset %d, want a Unix time", at)
	}
	if e := rec.Header().Get("Access-Control-Expose-Headers"); !strings.Contains(e, "RateLimit-Remaining") || !strings.Contains(e, "Retry-After") {
		t.Errorf("a page on another site cannot read the headers: %q", e)
	}
	// Writes with both kinds of key draw on the same three.
	for i, k := range []string{mine, ph, mine} {
		if rec := withKeyReq(h, "POST", "/api/v1/albums", k, strings.NewReader(`{"title":"x"}`)); rec.Code != 200 {
			t.Fatalf("write %d: %d %s", i, rec.Code, rec.Body)
		} else if num(rec, "RateLimit-Remaining") != 2-i {
			t.Errorf("write %d: %d left, want %d", i, num(rec, "RateLimit-Remaining"), 2-i)
		}
	}
	for _, k := range []string{mine, ph} {
		rec := withKeyReq(h, "POST", "/api/v1/albums", k, strings.NewReader(`{"title":"too many"}`))
		var out struct {
			Success    *bool
			Error      string
			RetryAfter int `json:"retry_after"`
		}
		json.Unmarshal(rec.Body.Bytes(), &out)
		if rec.Code != 429 || out.Success == nil || *out.Success || out.Error == "" || out.RetryAfter < 1 || num(rec, "Retry-After") != out.RetryAfter || num(rec, "RateLimit-Remaining") != 0 {
			t.Errorf("fourth write: %d %s %v", rec.Code, rec.Body, rec.Header())
		}
	}
	if al, _ := a.db.Albums(t.Context(), u.ID); len(al) != 3 {
		t.Errorf("%d albums: a request over the limit was run", len(al))
	}
	// Reading still works (4 of 10 used, refusals did not count); a 403 does not use anything up.
	hub.set(hubKeyNamed("o"), activeKey("950", "limits@example.com", "pixel:upload"))
	for range 5 {
		if rec := withKeyReq(h, "GET", "/api/v1/me", hubKeyNamed("o"), nil); rec.Code != 403 {
			t.Fatalf("scope: %d", rec.Code)
		}
	}
	for i := range 7 {
		rec := withKeyReq(h, "GET", "/api/v1/me", ph, nil)
		if want := map[bool]int{true: 200, false: 429}[i < 6]; rec.Code != want {
			t.Errorf("read %d: %d, want %d", i, rec.Code, want)
		}
	}
	// The site itself (session cookie) is not held to it, nor is another account.
	c := sessionFor(t, a, u.ID)
	for range 15 {
		if rec := fetch(h, "/api/v1/me", c); rec.Code != 200 || rec.Header().Get("RateLimit-Limit") != "" {
			t.Fatalf("with the session cookie: %d %v", rec.Code, rec.Header())
		}
	}
	_, theirs := member(t, a, "limits2@example.com")
	if rec := withKeyReq(h, "GET", "/api/v1/me", theirs, nil); rec.Code != 200 {
		t.Errorf("another account: %d", rec.Code)
	}
}

// A key may carry a lower cap of its own; it never raises the account's.
func TestHubKeyOwnHourlyCap(t *testing.T) {
	_, h, hub := hubKeyApp(t)
	capped, free := hubKeyNamed("p"), hubKeyNamed("q")
	x := activeKey("960", "cap@example.com", "pixel:read")
	x["limits"].(map[string]any)["key_per_hour"] = 2
	hub.set(capped, x)
	hub.set(free, activeKey("960", "cap@example.com", "pixel:read"))
	for i, want := range []int{200, 200, 429} {
		if rec := withKeyReq(h, "GET", "/api/v1/me", capped, nil); rec.Code != want {
			t.Errorf("request %d: %d, want %d", i+1, rec.Code, want)
		}
	}
	if rec := withKeyReq(h, "GET", "/api/v1/me", free, nil); rec.Code != 200 {
		t.Errorf("the account's other key: %d", rec.Code)
	}
}

// The pieces of a big file are not writes; starting and finishing are.
func TestChunksAreNotCountedAsWrites(t *testing.T) {
	a, h := ssoApp(t)
	a.cfg.APIWritesPerMinute = 2
	_, key := member(t, a, "chunks@example.com")
	data := testPNG(300, 200)
	rec := withKeyReq(h, "POST", "/api/v1/uploads", key, strings.NewReader(`{"name":"big.png","size":`+strconv.Itoa(len(data))+`}`))
	var start struct{ Data struct{ ID string } }
	json.Unmarshal(rec.Body.Bytes(), &start)
	const pieces = 8
	step := len(data)/pieces + 1
	for off := 0; off < len(data); off += step {
		rec := withKeyReq(h, "PUT", "/api/v1/uploads/"+start.Data.ID+"?offset="+strconv.Itoa(off), key, bytes.NewReader(data[off:min(off+step, len(data))]))
		if rec.Code != 200 || rec.Header().Get("RateLimit-Limit") != strconv.Itoa(chunksPerMinute) {
			t.Fatalf("piece at %d: %d %s %v", off, rec.Code, rec.Body, rec.Header())
		}
	}
	if rec := withKeyReq(h, "POST", "/api/v1/uploads/"+start.Data.ID+"/finish", key, nil); rec.Code != 200 || rec.Header().Get("RateLimit-Remaining") != "0" {
		t.Errorf("finish: %d %s, %q writes left", rec.Code, rec.Body, rec.Header().Get("RateLimit-Remaining"))
	}
	if rec := withKeyReq(h, "POST", "/api/v1/uploads", key, strings.NewReader(`{"name":"b.png","size":9}`)); rec.Code != 429 {
		t.Errorf("a third write: %d, want 429", rec.Code)
	}
}

// Refused keys are limited per address; a working key from the same address is not.
func TestRefusedKeysPerAddress(t *testing.T) {
	a, h, hub := hubKeyApp(t)
	_, ph := member(t, a, "nat@example.com")
	mine := hubKeyNamed("z")
	hub.set(mine, activeKey("970", "nat2@example.com", "pixel:read"))
	bad := []string{"ph_wrong", "", "hlk_nonsense"}
	for i := range refusedPerMinute {
		if rec := withKeyReq(h, "GET", "/api/v1/me", bad[i%3], nil); rec.Code != 401 {
			t.Fatalf("refusal %d: %d", i+1, rec.Code)
		}
	}
	for _, k := range bad {
		rec := withKeyReq(h, "GET", "/api/v1/me", k, nil)
		if rec.Code != 429 || rec.Header().Get("Retry-After") == "" || !strings.Contains(rec.Body.String(), "retry_after") {
			t.Errorf("%q after 30 refusals: %d %s", k, rec.Code, rec.Body)
		}
	}
	for _, k := range []string{ph, mine} { // mine was never seen here before
		if rec := withKeyReq(h, "GET", "/api/v1/me", k, nil); rec.Code != 200 {
			t.Errorf("a working key from the same address: %d %s", rec.Code, rec.Body)
		}
	}
}

func TestTakeCountsAllOrNothing(t *testing.T) {
	l := &limiter{m: map[string]*window{}}
	now := time.Now()
	minute, hour := rule{"m", 2, time.Minute}, rule{"h", 3, time.Hour}
	for i, want := range []bool{true, true, false, false} {
		if _, ok := l.take(now, minute, hour); ok != want {
			t.Fatalf("request %d: %v", i, ok)
		}
	}
	now = now.Add(time.Minute)
	if left, ok := l.take(now, minute, hour); !ok || left.left != 0 || left.max != 3 {
		t.Errorf("a new minute: %v %+v, want the third of the hour", ok, left)
	}
	if left, ok := l.take(now, minute, hour); ok || left.seconds() != 59*60 {
		t.Errorf("hour used up: %v, %d s, want 3540", ok, left.seconds())
	}
	if left, ok := l.take(now, rule{"none", 0, time.Hour}); !ok || left.max != 0 {
		t.Error("0 is not \"no limit\"")
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	n := 0
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, ok := l.take(now, rule{"race", 20, time.Hour}); ok {
				mu.Lock()
				n++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if n != 20 {
		t.Errorf("%d let through at once, want 20", n)
	}
}
