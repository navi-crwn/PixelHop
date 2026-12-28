package app

import (
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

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

// albumZip sends /a/{id}/download.zip: every file of the album in one ZIP (zipout.go).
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
	ims, _, err := a.db.Images(r.Context(), db.ImageQuery{AlbumID: id, Sort: "album", All: true})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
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
	if !a.limits.allow("zip:"+limitIP(r), 20, time.Hour) {
		a.fail(w, r, http.StatusTooManyRequests, a.tr(r, "Too many downloads. Please wait a while and try again."))
		return
	}

	z := a.newZip(w, r, zipName(al.Title, al.ID))
	used := map[string]bool{}
	for _, im := range files {
		z.add(im, func(im *db.Image) string { return zipEntryName(im, used) })
	}
	z.close()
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
func zipEntryName(im *db.Image, used map[string]bool) string {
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
	base = strings.Trim(shorten(strings.Trim(base, ". "), 200), ". ") // with " (2)" and .webp below the 255 bytes of most disks
	if base == "" {
		base = im.ID
	}
	name := base + "." + im.Ext
	for n := 2; used[strings.ToLower(name)]; n++ {
		name = base + " (" + strconv.Itoa(n) + ")." + im.Ext
	}
	used[strings.ToLower(name)] = true
	return name
}

// shorten cuts s to n bytes at most, never inside a letter.
func shorten(s string, n int) string {
	if s = strings.ToValidUTF8(s, "_"); len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
