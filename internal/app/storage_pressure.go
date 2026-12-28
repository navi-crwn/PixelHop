package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/navi-crwn/pixelhop/internal/imaging"
)

const (
	// sendingAtOnce is how many files one member or address may be sending at the same time; more wait.
	sendingAtOnce = 8
	// fileMemory is what the files being stored may take in memory together, on top of the pictures decoded from them
	// (imaging.Memory). Files wait on disk until there is room.
	fileMemory = 192 << 20
	// toolMemory is what pictures sent to the server tools may take together.
	toolMemory = 64 << 20
	// mediaMemory is set aside from imaging.Memory while ffmpeg or Ghostscript works on an upload.
	mediaMemory = 160 << 20
)

const maintenancePaused = "Uploads are paused for maintenance. Everything already online keeps working."

const storagePaused = "Uploads are temporarily paused because server storage is low or unavailable. Please try again later."

// Check both permanent and temporary storage, including multipart spill files.
// Failure to measure capacity is not permission to write blindly.
func (a *App) storageAvailable(incoming int64) bool {
	mb, percent := a.cfg.MinFreeMB, a.cfg.MinFreePercent
	if mb <= 0 {
		mb = 1024
	}
	if percent <= 0 {
		percent = 5
	}
	for _, dir := range []string{a.cfg.DataDir, os.TempDir()} {
		free, total := a.space(dir)
		reserve := max(int64(mb)<<20, total/100*int64(percent))
		if total <= 0 || free <= reserve || incoming > (free-reserve)/3 {
			return false
		}
	}
	return true
}

// readOnly tells whether the site is in maintenance: set PIXELHOP_READ_ONLY=true, or switch it in the control center.
func (a *App) readOnly(r *http.Request) bool {
	return a.db.Setting(r.Context(), "read_only", fmt.Sprint(a.cfg.ReadOnly)) == "true"
}

func (a *App) uploadStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	available := a.storageAvailable(0)
	message := ""
	if a.readOnly(r) {
		available, message = false, a.tr(r, maintenancePaused)
	} else if !available {
		message = a.tr(r, storagePaused)
	}
	apiOK(w, map[string]any{"available": available, "message": message})
}

func (a *App) storageGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		upload := (r.Method == "POST" || r.Method == "PUT") &&
			(p == "/api/v1/upload" || p == "/api/upload.php" || p == "/share" ||
				p == "/settings/avatar" || p == "/api/v1/uploads" || strings.HasPrefix(p, "/api/v1/uploads/") || strings.HasPrefix(p, "/api/v1/tools/"))
		if !upload {
			next.ServeHTTP(w, r)
			return
		}
		if a.readOnly(r) {
			w.Header().Set("Retry-After", "300")
			apiError(w, http.StatusServiceUnavailable, a.tr(r, maintenancePaused))
			return
		}
		// One person's uploads share a few places, and nobody waits for somebody else's: a slow sender only slows
		// down itself. Memory is shared out later, once a file is here (storeImage).
		wait, cancel := context.WithTimeout(r.Context(), imaging.Patience)
		defer cancel()
		who := uploaderKey(r)
		if !a.sending.lock(wait, who) {
			w.Header().Set("Retry-After", "30")
			apiError(w, http.StatusServiceUnavailable, a.tr(r, "Finish your other uploads first."))
			return
		}
		defer a.sending.unlock(who)
		incoming := r.ContentLength
		if incoming < 0 {
			incoming = max(a.cfg.MaxMediaBytes, a.cfg.MaxUploadBytes*int64(a.cfg.MaxBatch))
		}
		// Chunk finalisation and URL imports have small request bodies but write media.
		if strings.HasSuffix(p, "/finish") || p == "/api/v1/upload" || p == "/api/upload.php" {
			incoming = max(incoming, a.cfg.MaxMediaBytes)
		}
		if !a.storageAvailable(incoming) {
			w.Header().Set("Retry-After", "60")
			apiError(w, http.StatusInsufficientStorage, a.tr(r, storagePaused))
			return
		}
		r.Body = &watchedBody{ReadCloser: r.Body, a: a}
		next.ServeHTTP(w, r)
	})
}

// errStorageLow ends a request whose body would eat into the free space that is kept back.
var errStorageLow = errors.New("storage is low")

// watchedBody looks at the free space again every few megabytes: several uploads that each fit when they began must not
// fill the disk together.
type watchedBody struct {
	io.ReadCloser
	a    *App
	read int64
}

func (b *watchedBody) Read(p []byte) (int, error) {
	if b.read >= 4<<20 {
		if b.read = 0; !b.a.storageAvailable(0) {
			return 0, errStorageLow
		}
	}
	n, err := b.ReadCloser.Read(p)
	b.read += int64(n)
	return n, err
}

// storageLow is what the person reads then.
func (a *App) storageLow(ctx context.Context) error {
	return busyError{userError{a.trc(ctx, storagePaused)}, http.StatusInsufficientStorage}
}

// busy turns the answer of a budget into one for the person; other errors stay as they are.
func (a *App) busy(ctx context.Context, err error) error {
	if errors.Is(err, imaging.ErrBusy) {
		return busyError{userError{a.trc(ctx, err.Error())}, http.StatusServiceUnavailable}
	}
	return err
}
