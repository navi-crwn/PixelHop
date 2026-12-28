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
	"path/filepath"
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

//
// The pieces and a note about each upload are kept in DATA/uploads, so an upload carries on after a restart,
// and one that could not be stored at the end can be finished again without sending the file a second time.

const (
	chunkSize = 8 << 20
	chunkLife = 6 * time.Hour // an upload that got nothing new for this long is thrown away
)

type chunkUpload struct {
	mu     sync.Mutex
	path   string
	name   string
	size   int64
	got    int64
	owner  string
	answer map[string]any // set once it is stored: finishing again gives the same answer
	stored time.Time
}

// chunkNote is what is written next to the pieces. How much has arrived is the size of the file itself.
type chunkNote struct {
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	Owner string `json:"owner"`
}

type chunkStore struct {
	mu  sync.Mutex
	m   map[string]*chunkUpload
	dir string
}

// openChunks makes the store and takes up the uploads a restart interrupted.
func openChunks(dir string) *chunkStore {
	s := &chunkStore{m: map[string]*chunkUpload{}, dir: dir}
	files, _ := os.ReadDir(dir)
	for _, f := range files {
		id, isNote := strings.CutSuffix(f.Name(), ".json")
		if !isNote {
			_, err := os.Stat(filepath.Join(dir, id+".json"))
			if st, serr := f.Info(); err != nil && serr == nil && time.Since(st.ModTime()) > chunkLife {
				os.Remove(filepath.Join(dir, id)) // pieces without a note
			}
			continue
		}
		var n chunkNote
		b, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err == nil {
			err = json.Unmarshal(b, &n)
		}
		c := &chunkUpload{path: filepath.Join(dir, id), name: n.Name, size: n.Size, owner: n.Owner}
		st, serr := os.Stat(c.path)
		if err != nil || serr != nil || st.Size() > c.size || time.Since(st.ModTime()) > chunkLife {
			c.remove()
			continue
		}
		c.got = st.Size()
		s.m[id] = c
	}
	return s
}

// start makes the empty file and its note.
func (s *chunkStore) start(name string, size int64, owner string) (string, error) {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return "", err
	}
	id := randomToken(16)
	c := &chunkUpload{path: filepath.Join(s.dir, id), name: name, size: size, owner: owner}
	note, err := json.Marshal(chunkNote{Name: name, Size: size, Owner: owner})
	if err == nil {
		err = os.WriteFile(c.path, nil, 0o600)
	}
	if err == nil {
		err = os.WriteFile(c.path+".json", note, 0o600)
	}
	if err != nil {
		c.remove()
		return "", err
	}
	s.mu.Lock()
	s.m[id] = c
	s.mu.Unlock()
	return id, nil
}

func (c *chunkUpload) remove() {
	os.Remove(c.path)
	os.Remove(c.path + ".json")
}

func (s *chunkStore) get(id string) *chunkUpload {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m[id]
}

// drop forgets an upload whose file will never be accepted.
func (s *chunkStore) drop(id string) {
	s.mu.Lock()
	c := s.m[id]
	delete(s.m, id)
	s.mu.Unlock()
	if c != nil {
		c.remove()
	}
}

// done keeps the answer for somebody whose connection broke before it arrived, and frees the space.
func (s *chunkStore) done(c *chunkUpload, answer map[string]any) {
	s.mu.Lock()
	c.answer, c.stored = answer, time.Now()
	s.mu.Unlock()
	c.remove()
}

// open counts the uploads of one person that are not finished yet.
func (s *chunkStore) open(owner string) (n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.m {
		if c.owner == owner && c.answer == nil {
			n++
		}
	}
	return n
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
// being written to is never old, and nothing takes six hours after its last write. Older versions kept the pieces of big
// uploads here and forgot them at a restart, so those go at the start whatever their age (now: DATA/uploads).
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
}

// expired reports whether nothing happened to an upload for six hours: no new piece, or already stored.
func (c *chunkUpload) expired() bool {
	if c.answer != nil {
		return time.Since(c.stored) > chunkLife
	}
	st, err := os.Stat(c.path)
	return err != nil || time.Since(st.ModTime()) > chunkLife
}

// sweep forgets those, every ten minutes.
func (s *chunkStore) sweep(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.clean()
		}
	}
}

func (s *chunkStore) clean() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, c := range s.m {
		if c.expired() {
			c.remove()
			delete(s.m, id)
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
		apiError(w, http.StatusBadRequest, a.tr(r, "send JSON like {example}", "example", `{"name": "video.mp4", "size": 12345678}`))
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
	key := uploaderKey(r)
	if a.chunks.open(key) >= 10 {
		w.Header().Set("Retry-After", "60")
		apiError(w, http.StatusTooManyRequests, a.tr(r, "Finish your other uploads first."))
		return
	}
	id, err := a.chunks.start(trim(body.Name, 200), body.Size, key)
	if err != nil {
		a.log.Error("start upload", "err", err)
		apiError(w, http.StatusInternalServerError, a.tr(r, "couldn't start the upload"))
		return
	}
	apiOK(w, map[string]any{"id": id, "chunk_size": chunkSize})
}

func (a *App) ownChunk(w http.ResponseWriter, r *http.Request) *chunkUpload {
	c := a.chunks.get(r.PathValue("id"))
	if c == nil || c.owner != uploaderKey(r) {
		apiError(w, http.StatusNotFound, a.tr(r, "this upload expired; please start again"))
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
		apiError(w, http.StatusInternalServerError, a.tr(r, "couldn't save this piece"))
		return
	}
	limit := min(int64(chunkSize), c.size-c.got)
	n, err := io.Copy(f, io.LimitReader(r.Body, limit+1))
	if n > limit {
		f.Truncate(c.got)
		f.Close()
		apiError(w, http.StatusBadRequest, a.tr(r, "this piece is too big"))
		return
	}
	f.Close()
	if err != nil {
		os.Truncate(c.path, c.got) // throw away the half piece; the client resends it
		if errors.Is(err, errStorageLow) {
			w.Header().Set("Retry-After", "60")
			apiError(w, http.StatusInsufficientStorage, a.tr(r, storagePaused))
			return
		}
		var ours *os.PathError
		if errors.As(err, &ours) { // the disk refused it, not the line
			a.log.Error("save piece", "err", err)
			apiError(w, http.StatusInternalServerError, a.tr(r, "couldn't save this piece"))
			return
		}
		apiError(w, http.StatusBadRequest, a.tr(r, "this piece didn't arrive whole; please resend it"))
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
	c.mu.Lock() // to the end: a second finish waits for the first and gets its answer
	defer c.mu.Unlock()
	if c.answer != nil {
		apiOK(w, c.answer)
		return
	}
	if c.got != c.size {
		apiError(w, http.StatusBadRequest, fmt.Sprintf("only %d of %d bytes arrived", c.got, c.size))
		return
	}
	// The check at the start only looked at what was stored back then; other
	// uploads may have finished since. Count this file in when it lands.
	r.ParseMultipartForm(1 << 20) // before anything is held: the sender may be slow
	ctx, u := r.Context(), currentUser(r)
	if u == nil {
		key := guestKey(r)
		if !a.guests.lock(ctx, key) {
			return
		}
		defer a.guests.unlock(key)
		if a.guestDayUsedUp(w, r) {
			return
		}
	}
	done, used, fits := a.reserveQuota(ctx, u, c.size)
	if !fits {
		apiError(w, http.StatusBadRequest, a.tr(r, "Your storage is full ({used} of {quota}). Delete some files to make room.", "used", humanBytes(used), "quota", humanBytes(u.QuotaBytes)))
		return
	}
	defer done()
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
	listed := u != nil && (r.FormValue("listed") == "1" || r.FormValue("listed") == "true")
	warning := strings.ToLower(strings.TrimSpace(r.FormValue("content_warning")))
	if !validWarning(warning) {
		warning = "none"
	}
	// The file is here: store it even if the connection breaks now. Asking again then gets the answer.
	lctx := context.WithoutCancel(withLang(r))
	in := uploadInput{name: c.name, path: c.path, size: c.size, contentWarning: warning, warningReason: trim(strings.TrimSpace(r.FormValue("warning_reason")), 255)}
	im, tok, dup, err := a.storeImage(lctx, in, u, clientIP(r), albumID, expiresAt, useSlug, listed, trim(strings.TrimSpace(r.FormValue("alt")), 300))
	if err != nil {
		// Our own trouble (storage, the converter): the pieces stay, so finishing can be tried again. A file
		// that is refused is refused every time: it goes.
		var busy busyError
		if errors.As(err, &busy) {
			w.Header().Set("Retry-After", "30")
			apiError(w, busy.code, busy.msg)
			return
		}
		var ue userError
		if errors.Is(err, errBlockedFile) {
			ue.msg = a.tr(r, "This file is not allowed on this server.")
		}
		if ue.msg != "" || errors.As(err, &ue) {
			a.chunks.drop(r.PathValue("id"))
			apiError(w, http.StatusBadRequest, ue.msg)
			return
		}
		a.log.Error("finish upload", "err", err)
		apiError(w, http.StatusInternalServerError, a.tr(r, "Upload failed on our side. Please try again."))
		return
	}
	if dup && albumID != "" && im.AlbumID.String != albumID {
		im.AlbumID = sql.NullString{String: albumID, Valid: true}
		a.db.UpdateImageMeta(lctx, im)
	}
	if u == nil {
		a.countGuestUpload(r)
	}
	m := a.imageJSON(im)
	if tok != "" {
		m["delete_url"] = a.cfg.BaseURL + "/delete/" + im.ID + "/" + tok
	}
	m["duplicate"] = dup
	a.chunks.done(c, m)
	apiOK(w, m)
}
