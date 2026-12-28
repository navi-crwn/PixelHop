package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/navi-crwn/pixelhop/internal/db"
	"github.com/navi-crwn/pixelhop/internal/imaging"
)

// Image transformations by URL, like a small Cloudinary:
//   /i/{id}.jpg?w=800                  fit inside 800 px wide
//   /i/{id}.jpg?w=400&h=400&fit=cover  crop to fill 400×400
//   /i/{id}.jpg?format=webp&q=75       convert (webp and avif need the AI service)
// Each variant is made once and stored; later requests are served from storage.

const maxVariants = 24 // per image, so nobody can fill the disk with sizes

var transformSlot = make(chan struct{}, 2)

func (a *App) transformRequested(r *http.Request) bool {
	q := r.URL.Query()
	return q.Has("w") || q.Has("h") || q.Has("format") || q.Has("q") || q.Has("fit")
}

type transformSpec struct {
	W, H, Q int
	Fit     string // inside | cover
	Format  string // jpeg | png | webp | avif
}

func parseTransform(r *http.Request, im *db.Image) (transformSpec, error) {
	q := r.URL.Query()
	num := func(k string, lo, hi int) (int, error) {
		if !q.Has(k) {
			return 0, nil
		}
		v, err := strconv.Atoi(q.Get(k))
		if err != nil || v < lo || v > hi {
			return 0, fmt.Errorf("%s must be between %d and %d", k, lo, hi)
		}
		return v, nil
	}
	var s transformSpec
	var err error
	if s.W, err = num("w", 16, 4096); err != nil {
		return s, err
	}
	if s.H, err = num("h", 16, 4096); err != nil {
		return s, err
	}
	if s.Q, err = num("q", 30, 95); err != nil {
		return s, err
	}
	if s.Q == 0 {
		s.Q = 82
	}
	s.Fit = "inside"
	if q.Get("fit") == "cover" {
		if s.W == 0 || s.H == 0 {
			return s, fmt.Errorf("fit=cover needs both w and h")
		}
		s.Fit = "cover"
	}
	s.Format = strings.ToLower(q.Get("format"))
	if s.Format == "jpg" {
		s.Format = "jpeg"
	}
	if s.Format == "" {
		s.Format = map[string]string{"jpg": "jpeg", "png": "png", "webp": "webp"}[im.Ext]
		if s.Format == "" {
			s.Format = "png"
		}
	}
	if s.Format != "jpeg" && s.Format != "png" && s.Format != "webp" && s.Format != "avif" {
		return s, fmt.Errorf("format is jpeg, png, webp or avif")
	}
	// Never make an image bigger than it is.
	if s.W > im.Width {
		s.W = im.Width
	}
	if s.H > im.Height {
		s.H = im.Height
	}
	return s, nil
}

func (s transformSpec) key(id string) string {
	ext := map[string]string{"jpeg": "jpg"}[s.Format]
	if ext == "" {
		ext = s.Format
	}
	return fmt.Sprintf("variants/%s/%dx%d-%s-q%d.%s", id, s.W, s.H, s.Fit, s.Q, ext)
}

func (a *App) serveTransformed(w http.ResponseWriter, r *http.Request, im *db.Image) {
	spec, err := parseTransform(r, im)
	if err != nil {
		http.Error(w, a.localizedError(withLang(r), err.Error()), http.StatusBadRequest)
		return
	}
	if spec.Format == "webp" && !r.URL.Query().Has("format") && a.cfg.RembgURL == "" {
		// Go can't write WebP. The thumbnail tells whether the picture has see-through parts.
		spec.Format = "jpeg"
		if strings.HasSuffix(im.KeyThumb, ".png") {
			spec.Format = "png"
		}
	}
	key := spec.key(im.ID)
	mime := "image/" + spec.Format
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	h.Set("X-Robots-Tag", "noindex") // never in a search index
	a.setImageCache(w, r, im)
	etag := keyETag(key)
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		h.Set("ETag", etag)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if obj, err := a.store.Get(r.Context(), key, ""); err == nil {
		defer obj.Body.Close()
		h.Set("Content-Type", mime)
		h.Set("ETag", etag)
		io.Copy(w, obj.Body)
		return
	}
	if !a.limits.allow("transform:"+limitIP(r), 30, time.Minute) {
		http.Error(w, a.tr(r, "too many new sizes at once; try again in a minute"), http.StatusTooManyRequests)
		return
	}
	select {
	case transformSlot <- struct{}{}:
	case <-time.After(20 * time.Second):
		http.Error(w, a.tr(r, "busy, try again"), http.StatusServiceUnavailable)
		return
	}
	out, err := func() ([]byte, error) {
		defer func() { <-transformSlot }() // before the answer is sent: a slow reader must not keep the others waiting
		return a.makeVariant(r.Context(), im, spec)
	}()
	if gone := (missingError{}); errors.As(err, &gone) {
		a.missingObject(w, r, im, gone.error)
		return
	}
	if errors.Is(err, imaging.ErrBusy) {
		h.Set("Retry-After", "30")
		http.Error(w, a.tr(r, "busy, try again"), http.StatusServiceUnavailable)
		return
	}
	if err != nil {
		http.Error(w, a.localizedError(withLang(r), err.Error()), http.StatusUnprocessableEntity)
		return
	}
	// The oldest sizes make room: anybody can ask for new ones, and the owner's must go on working. One that is asked
	// for again is made again.
	if have := a.db.Variants(r.Context(), im.ID); len(have) >= maxVariants {
		for _, old := range have[:len(have)-maxVariants+1] {
			if err := a.store.Delete(r.Context(), old); err == nil {
				a.db.DeleteVariant(r.Context(), im.ID, old)
			}
		}
	}
	size := len(out)
	var body io.Reader = bytes.NewReader(out)
	if err := a.store.Put(r.Context(), key, bytes.NewReader(out), int64(size), mime); err == nil {
		a.db.AddVariant(r.Context(), im.ID, key, size)
		// Sent from storage: a slow reader does not keep it in memory.
		if obj, err := a.store.Get(r.Context(), key, ""); err == nil {
			defer obj.Body.Close()
			out, body = nil, obj.Body
		}
	}
	h.Set("Content-Type", mime)
	h.Set("ETag", etag)
	h.Set("Content-Length", strconv.Itoa(size))
	io.Copy(w, body)
}

// missingError is an original that storage does not have or give.
type missingError struct{ error }

// makeVariant uses the AI service when it's there (any format, best
// quality); without it, JPEG and PNG are made in Go.
func (a *App) makeVariant(ctx context.Context, im *db.Image, s transformSpec) ([]byte, error) {
	b := a.backends[im.Backend]
	if b == nil {
		return nil, fmt.Errorf("no storage")
	}
	obj, err := b.Get(ctx, im.KeyFull, "")
	if err != nil {
		return nil, missingError{err}
	}
	defer obj.Body.Close()
	if a.cfg.RembgURL != "" {
		u := fmt.Sprintf("%s/transform?w=%d&h=%d&fit=%s&format=%s&q=%d", a.cfg.RembgURL, s.W, s.H, s.Fit, s.Format, s.Q)
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, u, io.NopCloser(obj.Body)) // straight from storage
		req.ContentLength = obj.Size
		if resp, err := aiClient.Do(req); err == nil {
			defer resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return io.ReadAll(io.LimitReader(resp.Body, 100<<20))
			}
		}
		if s.Format != "webp" && s.Format != "avif" {
			obj.Body.Close()
			if obj, err = b.Get(ctx, im.KeyFull, ""); err != nil {
				return nil, missingError{err}
			}
			defer obj.Body.Close()
		}
	}
	if s.Format == "webp" || s.Format == "avif" {
		return nil, fmt.Errorf("%s output needs the AI service on this server; use format=jpeg or png", s.Format)
	}
	done, err := a.files.Take(ctx, im.Size)
	if err != nil {
		return nil, err
	}
	defer done()
	src, err := io.ReadAll(io.LimitReader(obj.Body, 200<<20))
	if err != nil {
		return nil, err
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(src))
	if err != nil {
		return nil, err
	}
	sw, sh := cfg.Width, cfg.Height
	dw, dh := s.W, s.H
	srcRect := image.Rect(0, 0, sw, sh)
	switch {
	case s.Fit == "cover":
		// crop the source to the target's shape, centred
		if sw*dh > sh*dw {
			cw := max(1, sh*dw/dh)
			srcRect = image.Rect((sw-cw)/2, 0, (sw-cw)/2+cw, sh)
		} else {
			ch := max(1, sw*dh/dw)
			srcRect = image.Rect(0, (sh-ch)/2, sw, (sh-ch)/2+ch)
		}
	case dw == 0 && dh == 0:
		dw, dh = sw, sh
	case dw == 0:
		dw = max(1, sw*dh/sh)
	case dh == 0:
		dh = max(1, sh*dw/sw)
	default: // fit inside the box, keep the shape
		if sw*dh > sh*dw {
			dh = max(1, sh*dw/sw)
		} else {
			dw = max(1, sw*dh/sh)
		}
	}
	var buf bytes.Buffer
	scaled := dw != sw || dh != sh
	extra := int64(0)
	if scaled {
		extra = 8 * int64(dw) * int64(dh) // the new picture, and the file made of it
	}
	err = imaging.Decode(src, extra, func(img image.Image) error {
		if scaled {
			dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
			imaging.Resize(dst, img, srcRect)
			img = dst
		}
		if s.Format == "png" {
			return png.Encode(&buf, img)
		}
		return jpeg.Encode(&buf, img, &jpeg.Options{Quality: s.Q})
	})
	return buf.Bytes(), err
}
