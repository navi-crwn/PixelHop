package app

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/navi-crwn/pixelhop/web"
)

// Every message the server words with a.tr / a.trc must be a key of the English catalog: a message that
// is not reaches people in English whatever their language (the defect this guards: a text written in
// Go and never added to the nine catalogs).
func TestEveryTranslatedMessageIsInTheCatalog(t *testing.T) {
	raw, err := fs.ReadFile(web.I18n, "i18n/en.json")
	if err != nil {
		t.Fatal(err)
	}
	en := map[string]string{}
	if err := json.Unmarshal(raw, &en); err != nil {
		t.Fatal(err)
	}
	call := regexp.MustCompile("a\\.trc?\\((?:r|ctx), \"((?:[^\"\\\\]|\\\\.)*)\"")
	files, _ := filepath.Glob("*.go")
	checked := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range call.FindAllStringSubmatch(string(src), -1) {
			key := strings.NewReplacer(`\"`, `"`, `\\`, `\`).Replace(m[1])
			checked++
			if _, ok := en[key]; !ok {
				t.Errorf("%s: %q is not in the catalog (web/i18n/*.json)", f, key)
			}
		}
	}
	if checked < 80 {
		t.Fatalf("only %d messages found: the pattern no longer matches the code", checked)
	}
}

// The same for the scripts of the pages: what they show goes through T, and T has it in the catalog.
func TestScriptsShowNoPlainEnglish(t *testing.T) {
	raw, _ := fs.ReadFile(web.I18n, "i18n/en.json")
	en := map[string]string{}
	json.Unmarshal(raw, &en)
	const lit = `'((?:[^'\\\n]|\\.)*)'`
	// calls and properties whose text is translated on the way to the page
	shown := regexp.MustCompile(`(?:\b(?:T|tx|toast|busy|btn|serverBtn|field)\(|\brunTool\('[a-z-]+', |\b(?:text|title|desc|placeholder): )` + lit)
	// text put on the page as it is written here
	plain := regexp.MustCompile(`(?:\b(?:textContent|innerText|title|placeholder)\s*=(?:[^;\n]*?[?:])?\s*|new Error\(|createTextNode\()` + lit)
	word := regexp.MustCompile(`[A-Za-z]{3}`)
	files, _ := fs.Glob(web.Static, "static/js/*.js")
	checked := 0
	for _, f := range files {
		src, err := fs.ReadFile(web.Static, f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range shown.FindAllStringSubmatch(string(src), -1) {
			key := strings.NewReplacer(`\'`, `'`, `\\`, `\`).Replace(m[1])
			if !word.MatchString(key) {
				continue
			}
			checked++
			if _, ok := en[key]; !ok {
				t.Errorf("%s: %q is not in the catalog (web/i18n/*.json)", f, key)
			}
		}
		for _, m := range plain.FindAllStringSubmatch(string(src), -1) {
			if word.MatchString(m[1]) {
				t.Errorf("%s: %q is shown without T", f, m[1])
			}
		}
	}
	if checked < 200 {
		t.Fatalf("only %d texts found: the pattern no longer matches the code", checked)
	}
}

// The messages of the server AI tools, of the upload errors and of the image API reach people in their
// own language; what the imaging and download code writes with numbers is worded by its pattern.
func TestToolAndUploadMessagesAreTranslated(t *testing.T) {
	a, h := ssoApp(t)
	_, key := member(t, a, "msgs@example.com")
	get := func(method, path, k string) map[string]any {
		req := httptest.NewRequest(method, path, strings.NewReader(""))
		req.Header.Set("Authorization", "Bearer "+k)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	// No AI service on this server: the tool's refusal in Indonesian.
	if got := get("POST", "/api/v1/tools/upscale?lang=id", key)["error"]; got != "alat server belum disiapkan di sini" {
		t.Errorf("tools, not set up: %v", got)
	}
	// An image that is not there (image API), in German.
	if got := get("GET", "/api/v1/images/nope?lang=de", key)["error"]; got != "Bild nicht gefunden" {
		t.Errorf("image not found: %v", got)
	}

	ctx := context.WithValue(context.Background(), ctxLang{}, "id")
	for in, want := range map[string]string{
		"image is too large (9000×7000); the limit is 40 megapixels": "Gambar ini terlalu besar (9000×7000); batasnya 40 megapiksel.",
		"this file looks damaged: unexpected EOF":                    "File ini tampaknya rusak.",
		"that link answered 404 Not Found":                           "Tautan itu menjawab 404 Not Found.",
		"that image is larger than 20 MB":                            "Gambar itu lebih besar dari 20 MB.",
		"image has no pixels":                                        "gambar tidak memiliki piksel",
		"some message nobody wrote a key for":                        "some message nobody wrote a key for",
	} {
		if got := a.localizedError(ctx, in); got != want {
			t.Errorf("localizedError(%q) = %q, want %q", in, got, want)
		}
	}
	if got := a.tooLarge(ctx, "foto.png", nil, 20<<20).msg; !strings.HasPrefix(got, "foto.png lebih besar dari 20 MB.") {
		t.Errorf("tooLarge: %q", got)
	}
}

// /docs and openapi.json tell API users about the AI share (ai_day) and the X-Day-* headers.
func TestAPIDocsMentionTheAIShare(t *testing.T) {
	_, h := ssoApp(t)
	page := fetch(h, "/docs").Body.String()
	spec, err := fs.ReadFile(web.Static, "static/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ai_day", "X-Day-Limit", "X-Day-Remaining"} {
		if !strings.Contains(page, want) {
			t.Errorf("/docs does not mention %s", want)
		}
		if !strings.Contains(string(spec), want) {
			t.Errorf("openapi.json does not mention %s", want)
		}
	}
	var parsed map[string]any
	if err := json.Unmarshal(spec, &parsed); err != nil {
		t.Fatalf("openapi.json is not valid JSON: %v", err)
	}
	if _, ok := parsed["paths"].(map[string]any)["/api/v1/tools/{tool}"]; !ok {
		t.Error("openapi.json has no /api/v1/tools/{tool}")
	}
}

// What the server answers to people is in their language: no answer is written in plain English, and every text it
// translates is in the catalog. A single word (bad_request) is a code for programs; hop*.go talks to the hub only.
func TestAnswersAreNotPlainEnglish(t *testing.T) {
	raw, _ := fs.ReadFile(web.I18n, "i18n/en.json")
	en := map[string]string{}
	json.Unmarshal(raw, &en)
	files, _ := filepath.Glob("*.go")
	translated := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, "hop") {
			continue
		}
		set := token.NewFileSet()
		f, err := parser.ParseFile(set, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		text := func(e ast.Expr) (string, bool) { // a literal, also as the first part of a sum
			for {
				if b, ok := e.(*ast.BinaryExpr); ok {
					e = b.X
					continue
				}
				break
			}
			l, ok := e.(*ast.BasicLit)
			if !ok || l.Kind != token.STRING {
				return "", false
			}
			s, _ := strconv.Unquote(l.Value)
			return s, true
		}
		plain := func(n ast.Node, e ast.Expr) {
			if s, ok := text(e); ok && regexp.MustCompile(`[A-Za-z]{2}.* .*[A-Za-z]{2}`).MatchString(s) && s != "service worker" {
				t.Errorf("%s: %q reaches people without a.tr", set.Position(n.Pos()), s)
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CallExpr:
				fn := ""
				switch c := x.Fun.(type) {
				case *ast.Ident:
					fn = c.Name
				case *ast.SelectorExpr:
					fn = c.Sel.Name
				}
				switch {
				case (fn == "tr" || fn == "trc") && len(x.Args) > 1:
					if s, ok := text(x.Args[1]); ok {
						translated++
						if _, known := en[s]; !known {
							t.Errorf("%s: %q is not in the catalog (web/i18n/*.json)", set.Position(x.Pos()), s)
						}
					}
				case (fn == "apiError" || fn == "apiErrorWith" || fn == "refuse" || fn == "settingsError") && len(x.Args) > 2:
					plain(x, x.Args[2])
				case fn == "Error" && len(x.Args) == 3: // http.Error
					plain(x, x.Args[1])
				}
			case *ast.CompositeLit:
				if id, ok := x.Type.(*ast.Ident); ok && id.Name == "userError" && len(x.Elts) == 1 {
					plain(x, x.Elts[0])
				}
			case *ast.AssignStmt: // texts for the page and for link previews
				if id, ok := x.Lhs[0].(*ast.Ident); ok && len(x.Lhs) == 1 && (id.Name == "desc" || id.Name == "title" || id.Name == "msg") {
					plain(x, x.Rhs[0])
				}
			}
			return true
		})
	}
	if translated < 100 {
		t.Fatalf("only %d texts found: the test no longer matches the code", translated)
	}
	// what the download and picture code says goes through localizedError
	for _, dir := range []string{"../netsafe", "../imaging"} {
		files, _ := filepath.Glob(dir + "/*.go")
		for _, name := range files {
			src, _ := os.ReadFile(name)
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			for _, m := range regexp.MustCompile(`(?:errors\.New|fmt\.Errorf)\("([^"%]*)"`).FindAllStringSubmatch(string(src), -1) {
				if _, known := en[m[1]]; !known {
					t.Errorf("%s: %q is not in the catalog", name, m[1])
				}
			}
		}
	}
}
