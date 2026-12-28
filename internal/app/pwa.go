package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"strings"
	"time"

	"github.com/navi-crwn/pixelhop/internal/db"
	"github.com/navi-crwn/pixelhop/internal/i18n"
)

// PixelHop installs as an app (PWA). On phones it then shows up in the
// share sheet: sharing photos to it uploads them and shows the links.
//
// The page asks for it with ?lang=, because browsers fetch it without cookies.
func (a *App) manifest(w http.ResponseWriter, r *http.Request) {
	lang, ok := i18n.Resolve(r.URL.Query().Get("lang"))
	if !ok {
		lang = i18n.Default
	}
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	writeJSON(w, map[string]any{
		"name": a.cfg.SiteName, "short_name": a.cfg.SiteName,
		"lang": lang, "description": i18n.T(lang, "pwa.description"),
		"id": "/", "start_url": "/?source=pwa", "scope": "/", "display": "standalone",
		"background_color": "#08090c", "theme_color": "#08090c",
		"icons": []map[string]string{
			{"src": "/static/img/icon-192.png", "sizes": "192x192", "type": "image/png", "purpose": "any maskable"},
			{"src": "/static/img/icon-512.png", "sizes": "512x512", "type": "image/png", "purpose": "any maskable"},
			{"src": "/static/img/logo.svg", "sizes": "any", "type": "image/svg+xml"},
		},
		"shortcuts": []map[string]string{
			{"name": i18n.T(lang, "dash.my_files"), "url": "/dashboard"},
			{"name": i18n.T(lang, "nav.studio"), "url": "/tools"},
		},
		"share_target": map[string]any{
			"action": "/share", "method": "POST", "enctype": "multipart/form-data",
			"params": map[string]any{"title": "title", "files": []map[string]any{
				{"name": "file", "accept": []string{"image/*", "video/*", "application/pdf", ".jpg", ".jpeg", ".png", ".gif", ".webp", ".heic", ".avif", ".mp4", ".mov", ".pdf"}},
			}},
		},
	})
}

// The service worker caches the look of the site (CSS, JS, icons) and shows
// a small offline page; it never caches uploads, images, pages or API answers.
//
// A page that gives no answer for 4 seconds (a connection that hangs) counts as offline too. The next try of the same
// address waits as long as the browser does, so a slow connection gets there with "Try again". Sign-in links work only
// once, and big files take their time: those are left to the browser.
const serviceWorker = `const V = {{version}}, OFFLINE = {{page}}, WAIT = 4000;
const SHELL = ['/static/css/app.css', '/static/js/app.js', '/static/js/theme.js', '/static/img/logo.svg'].map(f => f + '?v=' + {{asset}}).concat('/static/img/icon-192.png');
const OWN = /^\/(auth|i|t|qr|avatar|api|hop|metrics)\/|\.zip$/;
let late = '';
self.addEventListener('install', e => { e.waitUntil(caches.open(V).then(c => c.addAll(SHELL)).then(() => self.skipWaiting())); });
self.addEventListener('activate', e => { e.waitUntil(caches.keys().then(ks => Promise.all(ks.filter(k => k !== V).map(k => caches.delete(k)))).then(() => self.clients.claim())); });
self.addEventListener('fetch', e => {
  const r = e.request, u = new URL(r.url);
  if (r.method !== 'GET' || u.origin !== location.origin) return;
  if (u.pathname.startsWith('/static/')) { e.respondWith(caches.match(r).then(m => m || fetch(r))); return; }
  if (r.mode === 'navigate' && !OWN.test(u.pathname)) e.respondWith(page(r));
});
async function page(r) {
  const again = late === r.url; late = '';
  let timer;
  const answers = [fetch(r).catch(() => null)];
  if (!again) answers.push(new Promise(ok => { timer = setTimeout(() => { late = r.url; ok(null); }, WAIT); }));
  const answer = await Promise.race(answers);
  clearTimeout(timer);
  return answer || new Response(OFFLINE, { status: 503, headers: { 'Content-Type': 'text/html; charset=utf-8', 'Cache-Control': 'no-store' } });
}
`

// offlinePage stands on its own: nothing it needs can be loaded.
var offlinePage = template.Must(template.New("offline").Parse(`<!doctype html><html lang="{{.Lang}}"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>{{.Title}}</title>
<style>:root{color-scheme:light dark}body{margin:0;min-height:100vh;display:grid;place-items:center;text-align:center;font:16px/1.5 system-ui,sans-serif;background:light-dark(#f6f7fb,#08090c);color:light-dark(#10121a,#e8eaf0)}main{max-width:32rem;padding:24px}h1{font-size:1.5rem;margin:0 0 8px}a{display:inline-block;margin-top:12px;padding:10px 18px;border-radius:10px;background:light-dark(#0b6a83,#22d3ee);color:light-dark(#fff,#08090c);font-weight:600;text-decoration:none}a:focus-visible{outline:2px solid;outline-offset:3px;outline-color:light-dark(#0b6a83,#22d3ee)}</style>
<main><h1>{{.Title}}</h1><p>{{.Text}}</p><a href="">{{.Again}}</a></main>`))

// serviceWorkerFile is /sw.js in the language of the visitor.
func (a *App) serviceWorkerFile(r *http.Request) (string, error) {
	lang, _, _ := requestLang(r)
	var page bytes.Buffer
	if err := offlinePage.Execute(&page, map[string]string{"Lang": lang, "Title": a.tr(r, "offline.title"),
		"Text": a.tr(r, "offline.text", "site", a.cfg.SiteName), "Again": a.tr(r, "upload.try_again")}); err != nil {
		return "", err
	}
	quote := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	v := Version + "-" + startedAt
	return strings.NewReplacer("{{version}}", quote("ph-"+v), "{{asset}}", quote(v), "{{page}}", quote(page.String())).Replace(serviceWorker), nil
}

func (a *App) serviceWorker(w http.ResponseWriter, r *http.Request) {
	js, err := a.serviceWorkerFile(r)
	if err != nil {
		a.log.Error("service worker", "err", err)
		http.Error(w, "service worker", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-cache") // in the language of the visitor
	w.Write([]byte(js))
}

// share receives photos from the phone's share sheet.
func (a *App) share(w http.ResponseWriter, r *http.Request) {
	results, albumID, err := a.handleUpload(r)
	var ue userError
	if err != nil {
		if !errors.As(err, &ue) {
			a.log.Error("share upload", "err", err)
			ue.msg = a.tr(r, "Upload failed on our side. Please try again.")
		}
		a.renderPage(w, r, "uploaded", page{Title: "Upload failed", NoIndex: true, Data: map[string]any{"Error": ue.msg}})
		return
	}
	var items []resultItem
	for _, res := range results {
		if res.Err != nil {
			msg := a.tr(r, "couldn't save this file")
			if errors.As(res.Err, &ue) {
				msg = ue.msg
			}
			items = append(items, resultItem{Name: res.Name, Error: msg})
			continue
		}
		it := a.resultItem(res.Image)
		if res.DeleteToken != "" {
			it.Delete = a.cfg.BaseURL + "/delete/" + res.Image.ID + "/" + res.DeleteToken
		}
		items = append(items, it)
	}
	album := ""
	if albumID != "" {
		album = a.albumURL(albumID)
	}
	a.renderPage(w, r, "uploaded", page{Title: "Uploaded", NoIndex: true, Data: map[string]any{"Items": items, "Album": album}})
}

type resultItem struct {
	ID, Page, Direct, Thumb, Delete, Name, Error, Kind string
}

func (a *App) resultItem(im *db.Image) resultItem {
	name := im.Title
	if name == "" {
		name = im.ID
	}
	return resultItem{ID: im.ID, Page: a.pageURL(im.ID), Direct: a.directURL(im), Thumb: a.thumbURL(im), Name: name, Kind: im.Kind()}
}

// uploadedPage is the results page phones go to after uploading several
// files: just these files, their links and "copy all", nothing else.
// GET /uploaded?id=a,b,c
func (a *App) uploadedPage(w http.ResponseWriter, r *http.Request) {
	var items []resultItem
	var albumID string
	same := true
	now := time.Now().Unix()
	for _, id := range strings.FieldsFunc(r.URL.Query().Get("id"), func(c rune) bool { return c == ',' || c == ' ' }) {
		if len(items) >= 50 || !validID(id) {
			continue
		}
		im, err := a.db.Image(r.Context(), id)
		if err != nil || im.Hidden || (im.ExpiresAt > 0 && im.ExpiresAt <= now) || !a.canSee(r, im) {
			continue
		}
		if len(items) == 0 {
			albumID = im.AlbumID.String
		} else if im.AlbumID.String != albumID {
			same = false
		}
		items = append(items, a.resultItem(im))
	}
	if len(items) == 0 {
		a.notFound(w, r)
		return
	}
	data := map[string]any{"Items": items}
	if same && albumID != "" {
		if al, err := a.db.Album(r.Context(), albumID); err == nil {
			data["Album"] = a.albumURL(al.ID)
			data["Title"], data["Note"] = al.Title, al.Description
			// The note for the admin is the uploader's (and the moderators'): this page opens for anyone who
			// has the ids, so everyone else gets the public description only.
			if u := currentUser(r); u != nil && (u.IsAdmin() || al.UserID.Valid && al.UserID.Int64 == u.ID) {
				data["AdminNote"] = al.AdminNote
			}
		}
	}
	a.renderPage(w, r, "uploaded", page{Title: "Uploaded", NoIndex: true, Data: data})
}
