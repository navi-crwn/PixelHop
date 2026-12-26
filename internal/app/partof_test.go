package app

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// Every page footer says the app belongs to HEL.ink, in the reader's language, and links to the HOP ID
// site this copy is connected to. A copy without one shows no such row.
func TestFooterPartOfFamily(t *testing.T) {
	a, h := ssoApp(t)
	for _, lang := range []string{"en", "id", "de", "es", "fr", "ja", "pt-BR", "ru", "zh-CN"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/about?lang="+lang, nil))
		body := rec.Body.String()
		if !strings.Contains(body, `class="part-of" href="`+a.cfg.HelinkURL+`"`) || !strings.Contains(body, "<b>HEL.ink</b>") {
			t.Fatalf("%s: footer row missing or not linked to the hub", lang)
		}
		if strings.Contains(body, "Hop Easy Link") {
			t.Fatalf("%s: the page still says Hop Easy Link", lang)
		}
	}
	for lang, want := range map[string]string{"en": "Part of <b>HEL.ink</b>", "de": "Teil von <b>HEL.ink</b>"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/about?lang="+lang, nil))
		if !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("%s: want %q", lang, want)
		}
	}
}

// A copy that is not connected to a HOP ID site has no "Part of HEL.ink" row to link anywhere.
func TestFooterPartOfNeedsHub(t *testing.T) {
	t.Setenv("HELINK_URL", "")
	rec := httptest.NewRecorder()
	newTestApp(t).ServeHTTP(rec, httptest.NewRequest("GET", "/about", nil))
	if strings.Contains(rec.Body.String(), `class="part-of"`) {
		t.Fatal("a copy without a HOP ID site links to one")
	}
}
