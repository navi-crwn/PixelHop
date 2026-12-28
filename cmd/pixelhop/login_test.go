package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// `pixelhop login` takes both kinds of key, and one that may only upload, but not one that does not work.
func TestLoginAcceptsKeysThatCanUpload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		say := func(code int, body string) { w.WriteHeader(code); w.Write([]byte(body)) }
		switch key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "); {
		case strings.HasSuffix(key, "full"):
			say(200, `{"success":true,"data":{"email":"a@example.com"}}`)
		case strings.HasSuffix(key, "upload") && r.URL.Path == "/api/v1/upload-status":
			say(200, `{"success":true,"data":{}}`)
		case strings.HasSuffix(key, "upload"), strings.HasSuffix(key, "readnothing"):
			say(403, `{"success":false,"error":"This key does not have the pixel:read scope."}`)
		case strings.HasSuffix(key, "proxy"):
			say(502, `<html>bad gateway</html>`)
		default:
			say(401, `{"success":false,"error":"no such key"}`)
		}
	}))
	defer srv.Close()
	for key, want := range map[string]string{
		"ph_full": "", "hlk_full": "", "ph_upload": "", "hlk_upload": "",
		"hlk_readnothing": "scope", "hlk_wrong": "no such key", "hlk_proxy": "502", "xyz_full": "give your API key",
	} {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		t.Setenv("HOME", t.TempDir())
		err := loginCmd([]string{"--server", srv.URL, "--key", key})
		_, stat := os.Stat(clientConfigPath())
		if want == "" && (err != nil || stat != nil) {
			t.Errorf("%s: %v (saved: %v)", key, err, stat == nil)
		}
		if want != "" && (err == nil || !strings.Contains(err.Error(), want) || stat == nil) {
			t.Errorf("%s: %v, want an error with %q (saved: %v)", key, err, want, stat == nil)
		}
	}
}
