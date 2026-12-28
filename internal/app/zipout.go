package app

import (
	"archive/zip"
	"bufio"
	"context"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/navi-crwn/pixelhop/internal/db"
	"github.com/navi-crwn/pixelhop/internal/storage"
)

// zipOut sends stored files as one ZIP, written while they are read (as they are: pictures and videos are
// compressed already), so memory use does not grow with the album.
//
// A download must never look complete when it is not. A file that cannot be opened is listed in MISSING.txt
// inside the ZIP. An error after a file's first bytes went out cannot be taken back, so the connection is cut
// and the browser reports a failed download.
type zipOut struct {
	a       *App
	r       *http.Request
	zw      *zip.Writer
	missing []string
}

func (a *App) newZip(w http.ResponseWriter, r *http.Request, name string) *zipOut {
	h := w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", `attachment; filename="`+name+`.zip"`)
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Robots-Tag", "noindex")
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Time{}) // the request is read; its time limit would cut a long download
	return &zipOut{a: a, r: r, zw: zip.NewWriter(&patientWriter{w: w, rc: rc})}
}

// zipStall is how long a download may take to accept the next bytes. The server's own limit is for the whole
// answer, which cut every big ZIP on a slow line after five minutes.
const zipStall = 5 * time.Minute

type patientWriter struct {
	w    io.Writer
	rc   *http.ResponseController
	next time.Time
}

func (p *patientWriter) Write(b []byte) (int, error) {
	if now := time.Now(); now.After(p.next) {
		p.rc.SetWriteDeadline(now.Add(zipStall))
		p.next = now.Add(10 * time.Second)
	}
	return p.w.Write(b)
}

// add puts one file in the ZIP under the name that entry gives it. False means the file could not be read
// and is in the MISSING.txt list instead.
func (z *zipOut) add(im *db.Image, entry func(*db.Image) string) bool {
	body, im, err := z.a.openStored(z.r.Context(), im)
	if err != nil {
		z.stopIfGone()
		z.a.log.Error("zip: file left out", "id", im.ID, "err", err)
		name := strings.TrimSpace(im.Title)
		if name == "" {
			name = im.OrigName
		}
		z.miss(name, im.ID)
		return false
	}
	defer body.Close()
	fw, err := z.zw.CreateHeader(&zip.FileHeader{Name: entry(im), Method: zip.Store, Modified: time.Unix(im.CreatedAt, 0).UTC()})
	if err == nil {
		_, err = io.Copy(fw, body)
	}
	if err != nil {
		z.abort(im.ID, err)
	}
	return true
}

// miss notes a file that is not in the ZIP.
func (z *zipOut) miss(name, id string) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		name = id
	}
	z.missing = append(z.missing, name+"  "+z.a.pageURL(id))
}

// close writes MISSING.txt when something was left out, and the end of the ZIP.
func (z *zipOut) close() {
	var err error
	if len(z.missing) > 0 {
		var fw io.Writer
		if fw, err = z.zw.CreateHeader(&zip.FileHeader{Name: "MISSING.txt", Method: zip.Store, Modified: time.Now().UTC()}); err == nil {
			_, err = io.WriteString(fw, "\ufeff"+z.a.tr(z.r, "zip.missing", "n", len(z.missing))+"\r\n\r\n"+strings.Join(z.missing, "\r\n")+"\r\n")
		}
	}
	if err == nil {
		err = z.zw.Close()
	}
	if err != nil {
		z.abort("", err)
	}
}

func (z *zipOut) stopIfGone() {
	if err := z.r.Context().Err(); err != nil {
		z.abort("", err)
	}
}

// abort cuts the connection, so the half ZIP counts as a failed download.
func (z *zipOut) abort(id string, err error) {
	z.a.log.Warn("zip stopped half-way", "path", z.r.URL.Path, "id", id, "err", err)
	panic(http.ErrAbortHandler)
}

// openStored opens an image's stored file and makes sure it gives bytes. A video may have been replaced by
// its smaller copy since the list was read; then the row says where the file is now, and that row is returned.
func (a *App) openStored(ctx context.Context, im *db.Image) (io.ReadCloser, *db.Image, error) {
	body, err := a.openKey(ctx, im)
	if err != nil {
		if now, dberr := a.db.Image(ctx, im.ID); dberr == nil && now.KeyFull != im.KeyFull {
			im = now
			body, err = a.openKey(ctx, im)
		}
	}
	return body, im, err
}

func (a *App) openKey(ctx context.Context, im *db.Image) (io.ReadCloser, error) {
	b := a.backends[im.Backend]
	if b == nil {
		return nil, storage.ErrNotFound
	}
	obj, err := b.Get(ctx, im.KeyFull, "")
	if err != nil {
		return nil, err
	}
	br := bufio.NewReader(obj.Body)
	if _, err := br.Peek(1); err != nil { // unreadable or empty
		obj.Body.Close()
		return nil, err
	}
	return struct {
		io.Reader
		io.Closer
	}{br, obj.Body}, nil
}
