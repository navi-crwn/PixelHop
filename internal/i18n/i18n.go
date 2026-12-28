// Package i18n holds PixelHop's interface text. Each language is a flat JSON
// catalog in web/i18n (key → text, "{name}" placeholders). English is the
// default and the fallback for any key a translation lacks.
package i18n

import (
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"strings"
	"time"

	"github.com/navi-crwn/pixelhop/web"
)

const Default = "en"

// Lang is one supported language, in the order the picker shows them.
type Lang struct {
	Code  string // BCP 47 tag, also the catalog file name
	Name  string // in its own language (menu, left)
	Short string // short label (menu, right)
}

// The nine languages every HOP app ships, in the order the menu shows them.
// Right-to-left languages are not part of the set.
var Langs = []Lang{
	{"en", "English", "EN"},
	{"zh-CN", "简体中文", "中文"},
	{"de", "Deutsch", "DE"},
	{"id", "Bahasa Indonesia", "ID"},
	{"ja", "日本語", "日本語"},
	{"pt-BR", "Português (Brasil)", "PT"},
	{"es", "Español", "ES"},
	{"fr", "Français", "FR"},
	{"ru", "Русский", "RU"},
}

// legacy are the codes stored before the set was fixed (cookies) and what they mean now.
var legacy = map[string]string{"zh": "zh-CN", "pt": "pt-BR"}

// Resolve maps a requested or stored code to a supported one: "zh" and "pt"
// mean "zh-CN" and "pt-BR", case does not matter, and anything else (such as
// the retired "ar") is not supported.
func Resolve(code string) (string, bool) {
	code = strings.TrimSpace(code)
	if l, ok := legacy[strings.ToLower(code)]; ok {
		code = l
	}
	for _, l := range Langs {
		if strings.EqualFold(l.Code, code) {
			return l.Code, true
		}
	}
	return "", false
}

// catalogs are complete per language: English first, the translation on
// top, so a missing translation shows English rather than a key.
var catalogs = map[string]map[string]string{}

func init() {
	base := load(Default)
	for _, l := range Langs {
		m := make(map[string]string, len(base))
		for k, v := range base {
			m[k] = v
		}
		if l.Code != Default {
			for k, v := range load(l.Code) {
				if v != "" || base[k] == "" {
					m[k] = v
				}
			}
		}
		catalogs[l.Code] = m
	}
}

func load(code string) map[string]string {
	b, err := fs.ReadFile(web.I18n, "i18n/"+code+".json")
	if err != nil {
		panic(fmt.Sprintf("i18n: %s: %v", code, err))
	}
	m := map[string]string{}
	if err := json.Unmarshal(b, &m); err != nil {
		panic(fmt.Sprintf("i18n: %s: %v", code, err))
	}
	return m
}

// Supported reports whether code is one of Langs (or an old code for one).
func Supported(code string) bool {
	_, ok := Resolve(code)
	return ok
}

// Get returns the language for code, or the default.
func Get(code string) Lang {
	if c, ok := Resolve(code); ok {
		code = c
	}
	for _, l := range Langs {
		if l.Code == code {
			return l
		}
	}
	return Langs[0]
}

// Catalog returns the raw catalog (for the browser scripts).
func Catalog(code string) map[string]string {
	if r, ok := Resolve(code); ok {
		code = r
	}
	if c, ok := catalogs[code]; ok {
		return c
	}
	return catalogs[Default]
}

// T looks up key in lang (falling back to English, then the key itself) and
// fills "{name}" placeholders from name/value pairs. A value that is a
// time.Time is written as a UTC date.
func T(lang, key string, kv ...any) string {
	if r, ok := Resolve(lang); ok {
		lang = r
	}
	c, ok := catalogs[lang]
	if !ok {
		c = catalogs[Default]
	}
	s, ok := "", false
	for i := 0; i+1 < len(kv); i += 2 { // "1 image", not "1 images": the text for one has .one after its key
		if kv[i] == "n" && fmt.Sprint(kv[i+1]) == "1" {
			s, ok = c[key+".one"]
		}
	}
	if !ok {
		s, ok = c[key]
	}
	if !ok {
		// A language that lacks this key reads in English, never as the key.
		if s, ok = catalogs[Default][key]; !ok {
			s = key
		}
	}
	for i := 0; i+1 < len(kv); i += 2 {
		name, _ := kv[i].(string)
		var v string
		switch x := kv[i+1].(type) {
		case time.Time:
			v = x.UTC().Format("2006-01-02 15:04 UTC")
		case int64:
			if name == "time" {
				v = time.Unix(x, 0).UTC().Format("2006-01-02 15:04 UTC")
			} else {
				v = fmt.Sprint(x)
			}
		default:
			v = fmt.Sprint(x)
		}
		s = strings.ReplaceAll(s, "{"+name+"}", v)
	}
	return s
}

// Locale binds a language for templates: {{.L.T "key"}}, and {{.L.H "key"}}
// for catalog entries that contain markup.
type Locale struct{ Lang }

func (l Locale) T(key string, kv ...any) string { return T(l.Code, key, kv...) }

// H trusts the catalog text but escapes the values filled into it.
func (l Locale) H(key string, kv ...any) template.HTML {
	esc := make([]any, len(kv))
	for i, v := range kv {
		if i%2 == 1 {
			if _, isTime := v.(time.Time); !isTime {
				v = template.HTMLEscapeString(fmt.Sprint(v))
			}
		}
		esc[i] = v
	}
	return template.HTML(T(l.Code, key, esc...))
}

// Dir is the text direction for <html dir>: always left to right, the set has no right-to-left language.
func (l Locale) Dir() string { return "ltr" }

// Known reports whether the English catalog has this key, so callers can
// translate fixed page titles and descriptions without touching user text.
func Known(key string) bool {
	_, ok := catalogs[Default][key]
	return ok
}
