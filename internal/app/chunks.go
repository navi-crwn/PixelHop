package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Big files (phone videos can be hundreds of MB) are sent in pieces, so no
// single request hits the proxy's size limit and a dropped connection only
// costs one piece:
//
//	POST /api/v1/uploads            {"name": "rec.mp4", "size": 123456789} -> {"id", "chunk_size"}
//	PUT  /api/v1/uploads/{id}?offset=N   (raw bytes, at most chunk_size)  -> {"received"}
//	POST /api/v1/uploads/{id}/finish     (same options as /api/v1/upload) -> the image

const chunkSize = 8 << 20

type chunkUpload struct {
	mu    sync.Mutex
	path  string
	name  string
	size  int64
	got   int64
	owner string
}

type chunkStore struct {
	mu sync.Mutex
	m  map[string]*chunkUpload
}

func newChunkStore() *chunkStore { return &chunkStore{m: map[string]*chunkUpload{}} }

func (s *chunkStore) get(id string) *chunkUpload {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m[id]
}

func (s *chunkStore) drop(id string) {
	s.mu.Lock()
	c := s.m[id]
	delete(s.m, id)
	s.mu.Unlock()
	if c != nil {
		os.Remove(c.path)
	}
}

// sweepTmp clears the folder for files being worked on, every ten minutes.
func (a *App) sweepTmp(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.cleanTmp(false)
		}
	}
}

// tmpPrefixes are the names this program gives its temporary files; nothing else in the folder is touched.
var tmpPrefixes = []string{"chunk-", "up-", "media-", "opt-"}

const tmpMaxAge = 6 * time.Hour

// cleanTmp removes what an upload that was never finished, or a stop halfway, left behind. A file that is
// being written to is never old, and nothing takes six hours after its last write. At the start of the server
// the pieces of big uploads go whatever their age: what they belonged to was only in memory.
func (a *App) cleanTmp(starting bool) {
	root, err := os.OpenRoot(a.tmpDir()) // a link inside it cannot lead the deleting outside
	if err != nil {
		a.log.Warn("clean tmp", "err", err)
		return
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		a.log.Warn("clean tmp", "err", err)
		return
	}
	for _, e := range entries {
		if !slices.ContainsFunc(tmpPrefixes, func(p string) bool { return strings.HasPrefix(e.Name(), p) }) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if time.Since(info.ModTime()) > tmpMaxAge || starting && strings.HasPrefix(e.Name(), "chunk-") {
			if err := root.RemoveAll(e.Name()); err != nil {
				a.log.Warn("clean tmp", "file", e.Name(), "err", err)
			}
		}
	}
	a.chunks.mu.Lock()
	defer a.chunks.mu.Unlock()
	for id, c := range a.chunks.m {
		if _, err := os.Lstat(c.path); errors.Is(err, fs.ErrNotExist) {
			delete(a.chunks.m, id)
		}
	}
}

func uploaderKey(r *http.Request) string {
	if u := currentUser(r); u != nil {
		return "u:" + strconv.FormatInt(u.ID, 10)
	}
	return "ip:" + limitIP(r)
}

func (a *App) apiStartUpload(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	if u == nil && a.db.Setting(r.Context(), "guest_uploads", fmt.Sprint(a.cfg.GuestUploads)) != "true" {
		apiError(w, http.StatusUnauthorized, a.tr(r, "Please sign in to upload on this server."))
		return
	}
	var body struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil || body.Size <= 0 {
		apiError(w, http.StatusBadRequest, `send JSON like {"name": "video.mp4", "size": 12345678}`)
		return
	}
	if limit := a.mediaLimit(u); body.Size > limit {
		apiError(w, http.StatusBadRequest, a.tooLarge(withLang(r), body.Name, u, limit).msg)
		return
	}
	if u != nil {
		if used, _ := a.db.UserStorage(r.Context(), u.ID); used+body.Size > u.QuotaBytes {
			apiError(w, http.StatusBadRequest, a.tr(r, "Your storage is full ({used} of {quota}). Delete some files to make room.", "used", humanBytes(used), "quota", humanBytes(u.QuotaBytes)))
			return
		}
	} else if a.guestDayUsedUp(w, r) {
		return
	}
	if !a.limits.allow("bigup:"+limitIP(r), 60, time.Hour) {
		w.Header().Set("Retry-After", "600")
		apiError(w, http.StatusTooManyRequests, a.tr(r, "You're uploading very fast. Please wait a little."))
		return
	}
	a.chunks.mu.Lock()
	open := 0
	key := uploaderKey(r)
	for _, c := range a.chunks.m {
		if c.owner == key {
			open++
		}
	}
	a.chunks.mu.Unlock()
	if open >= 10 {
		w.Header().Set("Retry-After", "60")
		apiError(w, http.StatusTooManyRequests, a.tr(r, "Finish your other uploads first."))
		return
	}
	f, err := os.CreateTemp(a.tmpDir(), "chunk-")
	if err != nil {
		apiError(w, http.StatusInternalServerError, "couldn't start the upload")
		return
	}
	f.Close()
	id := randomToken(16)
	a.chunks.mu.Lock()
	a.chunks.m[id] = &chunkUpload{path: f.Name(), name: trim(body.Name, 200), size: body.Size, owner: key}
	a.chunks.mu.Unlock()
	apiOK(w, map[string]any{"id": id, "chunk_size": chunkSize})
}

func (a *App) ownChunk(w http.ResponseWriter, r *http.Request) *chunkUpload {
	c := a.chunks.get(r.PathValue("id"))
	if c == nil || c.owner != uploaderKey(r) {
		apiError(w, http.StatusNotFound, "this upload expired; please start again")
		return nil
	}
	return c
}

func (a *App) apiPutChunk(w http.ResponseWriter, r *http.Request) {
	c := a.ownChunk(w, r)
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	off, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil || off != c.got {
		// Tell the client where to continue (after a retry or a lost answer).
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		writeJSON(w, map[string]any{"success": false, "error": "wrong offset", "received": c.got})
		return
	}
	f, err := os.OpenFile(c.path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "couldn't save this piece")
		return
	}
	limit := min(int64(chunkSize), c.size-c.got)
	n, err := io.Copy(f, io.LimitReader(r.Body, limit+1))
	if n > limit {
		f.Truncate(c.got)
		f.Close()
		apiError(w, http.StatusBadRequest, "this piece is too big")
		return
	}
	f.Close()
	if err != nil {
		os.Truncate(c.path, c.got) // throw away the half piece; the client resends it
		apiError(w, http.StatusBadRequest, "this piece didn't arrive whole; please resend it")
		return
	}
	c.got += n
	apiOK(w, map[string]any{"received": c.got})
}

func (a *App) apiFinishUpload(w http.ResponseWriter, r *http.Request) {
	c := a.ownChunk(w, r)
	if c == nil {
		return
	}
	c.mu.Lock()
	complete := c.got == c.size
	c.mu.Unlock()
	if !complete {
		apiError(w, http.StatusBadRequest, fmt.Sprintf("only %d of %d bytes arrived", c.got, c.size))
		return
	}
	// The check at the start only looked at what was stored back then; other
	// uploads may have finished since. Count this file in when it lands.
	ctx, u := r.Context(), currentUser(r)
	if u == nil && a.guestDayUsedUp(w, r) {
		return
	}
	done, used, fits := a.reserveQuota(ctx, u, c.size)
	if !fits {
		apiError(w, http.StatusBadRequest, a.tr(r, "Your storage is full ({used} of {quota}). Delete some files to make room.", "used", humanBytes(used), "quota", humanBytes(u.QuotaBytes)))
		return
	}
	defer done()
	id := r.PathValue("id")
	a.chunks.mu.Lock()
	delete(a.chunks.m, id) // storeImage removes the file when done
	a.chunks.mu.Unlock()

	r.ParseMultipartForm(1 << 20)
	var expiresAt int64
	if d, ok := expiries[r.FormValue("expire")]; ok {
		expiresAt = time.Now().Add(d).Unix()
	}
	expiresAt = a.guestExpiry(ctx, u, expiresAt)
	albumID := ""
	if aid := r.FormValue("album_id"); aid != "" && u != nil && validID(aid) {
		if al, err := a.db.Album(ctx, aid); err == nil && al.UserID.Valid && al.UserID.Int64 == u.ID {
			albumID = aid
		}
	}
	useSlug := r.FormValue("slug") != "0" && r.FormValue("slug") != "false"
	warning := strings.ToLower(strings.TrimSpace(r.FormValue("content_warning")))
	if !validWarning(warning) {
		warning = "none"
	}
	in := uploadInput{name: c.name, path: c.path, size: c.size, contentWarning: warning, warningReason: trim(strings.TrimSpace(r.FormValue("warning_reason")), 255)}
	im, tok, dup, err := a.storeImage(withLang(r), in, u, clientIP(r), albumID, expiresAt, useSlug, false, trim(strings.TrimSpace(r.FormValue("alt")), 300))
	if err != nil {
		var ue userError
		if errors.As(err, &ue) {
			apiError(w, http.StatusBadRequest, ue.msg)
			return
		}
		a.log.Error("finish upload", "err", err)
		apiError(w, http.StatusInternalServerError, a.tr(r, "Upload failed on our side. Please try again."))
		return
	}
	if dup && albumID != "" && im.AlbumID.String != albumID {
		im.AlbumID = sql.NullString{String: albumID, Valid: true}
		a.db.UpdateImageMeta(ctx, im)
	}
	if u == nil {
		a.countGuestUpload(r)
	}
	m := a.imageJSON(im)
	if tok != "" {
		m["delete_url"] = a.cfg.BaseURL + "/delete/" + im.ID + "/" + tok
	}
	m["duplicate"] = dup
	apiOK(w, m)
}
