package i18n

import (
	"strings"
	"testing"
	"time"
)

func TestDate(t *testing.T) {
	at := time.Date(2026, 12, 8, 23, 59, 0, 0, time.UTC).Unix()
	for code, want := range map[string]string{"en": "8 Dec 2026", "id": "8 Des 2026", "de": "8. Dez. 2026", "es": "8 dic 2026", "fr": "8 déc. 2026",
		"ja": "2026年12月8日", "pt-BR": "8 de dez. de 2026", "ru": "8 дек. 2026 г.", "zh-CN": "2026年12月8日"} {
		if got := (Locale{Get(code)}).Date(at); got != want {
			t.Errorf("%s: %q, want %q", code, got, want)
		}
	}
	for _, l := range Langs {
		if n := len(strings.Fields(months[l.Code])); n != 12 && l.Code != "ja" && l.Code != "zh-CN" {
			t.Errorf("%s has %d months", l.Code, n)
		}
	}
}

// One of a thing has its own text in the languages that need it, and every text for one has the text for many.
func TestTextForOne(t *testing.T) {
	for _, x := range [][3]string{{"en", "1 image", "2 images"}, {"de", "1 Bild", "2 Bilder"}, {"fr", "1 image", "2 images"}, {"ru", "1 изображение", "Изображений: 2"}} {
		if one, two := T(x[0], "album.n_images", "n", 1), T(x[0], "album.n_images", "n", int64(2)); one != x[1] || two != x[2] {
			t.Errorf("%s: %q, %q", x[0], one, two)
		}
	}
	for k := range Catalog(Default) {
		if many, ok := strings.CutSuffix(k, ".one"); ok && !Known(many) {
			t.Errorf("%q has no text for more than one", many)
		}
	}
}
