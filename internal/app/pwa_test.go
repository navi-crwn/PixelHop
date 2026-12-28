package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/navi-crwn/pixelhop/internal/i18n"
)

// The service worker is put together from parts, so the finished file is what must be right, in every language.
func TestServiceWorkerFile(t *testing.T) {
	h := newTestApp(t)
	get := func(path, lang string) (*httptest.ResponseRecorder, string) {
		r := httptest.NewRequest("GET", path, nil)
		r.AddCookie(&http.Cookie{Name: langCookie, Value: lang})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w, w.Body.String()
	}
	node, _ := exec.LookPath("node")
	for _, l := range i18n.Langs {
		res, js := get("/sw.js", l.Code)
		if ct := res.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/javascript") || strings.Contains(js, "{{") {
			t.Fatalf("%s: %s\n%s", l.Code, ct, js)
		}
		for _, key := range []string{"offline.title", "upload.try_again"} {
			if !strings.Contains(js, i18n.T(l.Code, key)) {
				t.Errorf("%s: the offline page lacks %q", l.Code, i18n.T(l.Code, key))
			}
		}
		if node != "" {
			f := filepath.Join(t.TempDir(), "sw.js")
			os.WriteFile(f, []byte(js), 0o600)
			if out, err := exec.Command(node, "--check", f).CombinedOutput(); err != nil {
				t.Errorf("%s: %s", l.Code, out)
			}
		}
		_, body := get("/manifest.webmanifest?lang="+l.Code, "")
		var m struct {
			Lang, Description string
			Shortcuts         []struct{ Name string }
		}
		if err := json.Unmarshal([]byte(body), &m); err != nil || m.Lang != l.Code || len(m.Shortcuts) != 2 || m.Shortcuts[0].Name != i18n.T(l.Code, "dash.my_files") || m.Description != i18n.T(l.Code, "pwa.description") {
			t.Errorf("%s: %v %+v", l.Code, err, m)
		}
	}
	if node == "" && os.Getenv("CI") != "" {
		t.Error("node is not here, so nobody checked the file")
	}
}
