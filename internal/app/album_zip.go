package app

import (
	"archive/zip"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/navi-crwn/pixelhop/internal/db"
)

// albumZipMax is the most an album download may hold. Bigger albums are refused before anything is
// sent (download the files one by one instead), so one request never streams gigabytes.
var albumZipMax int64 = 1 << 30

// albumZipFiles is what one person may download of an album as a ZIP. The owner (and a moderator) get
// every file that is not hidden or expired. A visitor gets nothing from an album with a content warning,
// and from any other album only the files anyone with the link can open: no private or password files,
// no files with their own warning.
func (a *App) albumZipFiles(r *http.Request, al *db.Album, ims []*db.Image) []*db.Image {
	u := currentUser(r)
	owner := u != nil && (al.UserID.Valid && al.UserID.Int64 == u.ID || u.IsAdmin())
	if !owner && al.HasWarning() {
		return nil
	}
	now := time.Now().Unix()
	var out []*db.Image
	for _, im := range ims {
		if im.Hidden || (im.ExpiresAt > 0 && im.ExpiresAt <= now) {
			continue
		}
		if !owner && (im.Locked() || im.HasWarning()) {
			continue
		}
		out = append(out, im)
	}
	return out
}

// albumZip sends /a/{id}/download.zip: the album's files in one ZIP, written while it is read (files are
// stored as they are; pictures and videos are compressed already).
func (a *App) albumZip(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID(id) {
		a.notFound(w, r)
		return
	}
	al, err := a.db.Album(r.Context(), id)
	if err != nil {
		a.notFound(w, r)
		return
	}
	ims, _, _ := a.db.Images(r.Context(), db.ImageQuery{AlbumID: id, Sort: "album", Limit: 200})
	files := a.albumZipFiles(r, al, ims)
	if len(files) == 0 {
		a.notFound(w, r)
		return
	}
	var total int64
	for _, im := range files {
		total += im.Size
	}
	if total > albumZipMax {
		a.fail(w, r, http.StatusRequestEntityTooLarge, a.tr(r, "This album is too big to download in one go (more than {size}). Open the files and download them one by one.", "size", humanBytes(albumZipMax)))
		return
	}
	if !a.limits.allow("zip:"+clientIP(r), 20, time.Hour) {
		a.fail(w, r, http.StatusTooManyRequests, a.tr(r, "Too many downloads. Please wait a while and try again."))
		return
	}

	name := zipName(al.Title, al.ID)
	h := w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", `attachment; filename="`+name+`.zip"`)
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Robots-Tag", "noindex")
	zw := zip.NewWriter(w)
	used := map[string]int{}
	for _, im := range files {
		b := a.backends[im.Backend]
		if b == nil {
			continue
		}
		obj, err := b.Get(r.Context(), im.KeyFull, "")
		if err != nil {
			a.log.Error("album zip", "album", al.ID, "id", im.ID, "err", err)
			continue
		}
		entry := zipEntryName(im, used)
		fw, err := zw.CreateHeader(&zip.FileHeader{Name: entry, Method: zip.Store, Modified: time.Unix(im.CreatedAt, 0).UTC()})
		if err == nil {
			_, err = io.Copy(fw, io.LimitReader(obj.Body, albumZipMax))
		}
		obj.Body.Close()
		if err != nil { // the visitor went away, or a file broke mid-way: stop, the ZIP is unusable anyway
			a.log.Info("album zip stopped", "album", al.ID, "err", err)
			return
		}
	}
	zw.Close()
}

// zipName is a safe file name from the album title (letters, digits, - and _), or "album-<id>".
func zipName(title, id string) string {
	var b strings.Builder
	for _, c := range strings.TrimSpace(title) {
		switch {
		case unicode.IsLetter(c) || unicode.IsDigit(c):
			if c < 128 {
				b.WriteRune(c)
			}
		case c == ' ' || c == '-' || c == '_':
			if !strings.HasSuffix(b.String(), "-") {
				b.WriteByte('-')
			}
		}
		if b.Len() >= 60 {
			break
		}
	}
	n := strings.Trim(b.String(), "-")
	if n == "" {
		return "album-" + id
	}
	return n
}

// zipEntryName names a file inside the ZIP after its title (or original name), with its real extension,
// never a path, and made unique with " (2)", " (3)".
func zipEntryName(im *db.Image, used map[string]int) string {
	base := strings.TrimSpace(im.Title)
	if base == "" {
		base = strings.TrimSuffix(path.Base(strings.ReplaceAll(im.OrigName, `\`, "/")), path.Ext(im.OrigName))
	}
	base = strings.Map(func(c rune) rune {
		if c < 32 || strings.ContainsRune(`/\:*?"<>|`, c) {
			return '_'
		}
		return c
	}, base)
	base = strings.Trim(base, ". ")
	if len(base) > 100 {
		base = base[:100]
	}
	if base == "" {
		base = im.ID
	}
	name := base + "." + im.Ext
	key := strings.ToLower(name)
	if n := used[key]; n > 0 {
		used[key] = n + 1
		name = base + " (" + strconv.Itoa(n+1) + ")." + im.Ext
	} else {
		used[key] = 1
	}
	return name
}
