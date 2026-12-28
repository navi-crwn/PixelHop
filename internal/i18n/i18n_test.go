package i18n

import (
	"encoding/json"
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/navi-crwn/pixelhop/web"
)

var (
	placeholderRe = regexp.MustCompile(`\{[a-z_]+\}`)
	tagRe         = regexp.MustCompile(`</?[a-z]+[^>]*>`)
)

func raw(t *testing.T, code string) map[string]string {
	b, err := fs.ReadFile(web.I18n, "i18n/"+code+".json")
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("%s: %v", code, err)
	}
	return m
}

func sorted(re *regexp.Regexp, s string) []string {
	x := re.FindAllString(s, -1)
	slices.Sort(x)
	return x
}

func TestCatalogs(t *testing.T) {
	en := raw(t, Default)
	if len(en) == 0 {
		t.Fatal("empty default catalog")
	}
	for _, l := range Langs {
		if l.Code == Default {
			continue
		}
		c := raw(t, l.Code)
		for k := range c {
			if _, ok := en[k]; !ok {
				t.Errorf("%s: unknown key %q", l.Code, k)
			}
		}
		for k, e := range en {
			v, ok := c[k]
			if !ok {
				t.Errorf("%s: missing %q", l.Code, k)
				continue
			}
			if !slices.Equal(sorted(placeholderRe, e), sorted(placeholderRe, v)) {
				t.Errorf("%s: %q placeholders differ: %q vs %q", l.Code, k, e, v)
			}
			if !slices.Equal(sorted(tagRe, e), sorted(tagRe, v)) {
				t.Errorf("%s: %q markup differs: %q vs %q", l.Code, k, e, v)
			}
			if e != "" && strings.TrimSpace(v) == "" {
				t.Errorf("%s: %q is empty", l.Code, k)
			}
		}
	}
}

func TestT(t *testing.T) {
	if got := T("en", "about.title", "site", "PixelHop"); got != "About PixelHop" {
		t.Fatalf("T = %q", got)
	}
	if got := T("xx", "nav.upload"); got != "Upload" {
		t.Fatalf("unknown language should fall back to English, got %q", got)
	}
	if got := T("en", "no.such.key"); got != "no.such.key" {
		t.Fatalf("missing key = %q", got)
	}
	l := Locale{Get("en")}
	if got := string(l.H("about.title", "site", "<b>x</b>")); !strings.Contains(got, "&lt;b&gt;x&lt;/b&gt;") {
		t.Fatalf("H must escape values: %q", got)
	}
	for _, code := range []string{"en", "ar", "de", "ru"} {
		if (Locale{Get(code)}).Dir() != "ltr" {
			t.Fatalf("%s must be left to right", code)
		}
	}
}

func TestLangs(t *testing.T) {
	expected := []string{"en", "zh-CN", "de", "id", "ja", "pt-BR", "es", "fr", "ru"}
	if len(Langs) != len(expected) {
		t.Fatalf("expected %d languages, got %d", len(expected), len(Langs))
	}
	for i, code := range expected {
		if Langs[i].Code != code {
			t.Errorf("Langs[%d] = %q, want %q", i, Langs[i].Code, code)
		}
		if Langs[i].Name == "" || Langs[i].Short == "" {
			t.Errorf("%s has no menu name or short code", code)
		}
	}
}

func TestResolve(t *testing.T) {
	for in, want := range map[string]string{"en": "en", "EN": "en", "zh": "zh-CN", "zh-cn": "zh-CN", "pt": "pt-BR", "PT-br": "pt-BR", " de ": "de", "ru": "ru"} {
		if got, ok := Resolve(in); !ok || got != want {
			t.Errorf("Resolve(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "ar", "xx", "zh-TW", "pt-PT"} {
		if got, ok := Resolve(in); ok {
			t.Errorf("Resolve(%q) = %q; a retired or unknown language must not resolve", in, got)
		}
	}
	if Get("ar").Code != "en" || Get("zh").Code != "zh-CN" {
		t.Error("Get must fall back to English and map the old short codes")
	}
	if T("zh", "nav.upload") != T("zh-CN", "nav.upload") {
		t.Error("T must treat zh as zh-CN")
	}
}

func TestHomepageTemplateKeys(t *testing.T) {
	keys := regexp.MustCompile(`\.L\.[TH] "([^"]+)"`)
	for _, path := range []string{"templates/home.html", "templates/base.html", "templates/partials/uploader.html"} {
		body, err := fs.ReadFile(web.Templates, path)
		if err != nil {
			t.Fatal(err)
		}
		for _, language := range Langs {
			catalog := raw(t, language.Code)
			for _, match := range keys.FindAllSubmatch(body, -1) {
				if strings.TrimSpace(catalog[string(match[1])]) == "" {
					t.Errorf("%s: %s missing %q", path, language.Code, match[1])
				}
			}
		}
	}
}

// The app speaks to people informally: "kamu" in Indonesian, "du" in German. Only the legal pages may be formal, and
// then from start to end.
func TestFormOfAddress(t *testing.T) {
	anda, kamu := regexp.MustCompile(`(?i)\banda\b`), regexp.MustCompile(`(?i)\bkamu\b`)
	for k, v := range raw(t, "id") {
		if strings.HasPrefix(k, "legal.") {
			if kamu.MatchString(v) {
				t.Errorf("id: %q says kamu on a legal page: %q", k, v)
			}
		} else if anda.MatchString(v) {
			t.Errorf("id: %q says Anda: %q", k, v)
		}
	}
	formal := regexp.MustCompile(`\b(Ihnen|Ihrem|Ihren|Ihrer|Ihres)\b`)
	for k, v := range raw(t, "de") {
		if formal.MatchString(v) {
			t.Errorf("de: %q is formal: %q", k, v)
		}
	}
}
