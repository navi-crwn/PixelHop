package app

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/navi-crwn/pixelhop/internal/imaging"
)

// AI tools that run on the server. PixelHop forwards the image to a small
// local service (tools/ai-server.py) that keeps the models in memory and works
// on one image at a time. Nothing is stored: results go straight back.

type aiTool struct {
	path     string        // endpoint on the AI service
	perDay   int           // per person
	wait     time.Duration // how long to queue before saying "busy"
	maxPix   int64         // input size limit (0 = none)
	needMask bool
}

// Cloudflare cuts requests at 100 s, so queue time + work must stay below it.
var aiTools = map[string]aiTool{
	"remove-background": {path: "/remove", perDay: 30, wait: 60 * time.Second},
	"faces":             {path: "/faces", perDay: 100, wait: 60 * time.Second},
	"erase":             {path: "/erase", perDay: 30, wait: 45 * time.Second, needMask: true},
	"upscale":           {path: "/upscale", perDay: 10, wait: 20 * time.Second, maxPix: 1_000_000},
}

// aiDay is the length of an AI tool's share window: from a member's first use of a tool, 24 hours.
const aiDay = 24 * time.Hour

// aiSlot lets one image through the models at a time; others wait in line.
var aiSlot = make(chan struct{}, 1)

var aiClient = &http.Client{Timeout: 3 * time.Minute}

func (a *App) apiAITool(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("tool")
	tool, ok := aiTools[name]
	if !ok {
		apiError(w, http.StatusNotFound, a.tr(r, "unknown tool"))
		return
	}
	if a.cfg.RembgURL == "" {
		apiError(w, http.StatusNotFound, a.tr(r, "server tools are not set up here"))
		return
	}
	u := currentUser(r)
	if u == nil {
		apiError(w, http.StatusUnauthorized, a.tr(r, "sign in to use the server tools"))
		return
	}
	if !a.limits.allow("ai-min:"+limitIP(r), 8, time.Minute) {
		w.Header().Set("Retry-After", "60")
		apiError(w, http.StatusTooManyRequests, a.tr(r, "one moment: too many in a row"))
		return
	}
	// Pictures for these tools are never written to disk (the privacy page says so). So they have some memory of their
	// own, one request of a member at a time, and little time to arrive.
	most := 2*a.cfg.MaxUploadBytes + 1<<20
	if r.ContentLength > most {
		apiError(w, http.StatusBadRequest, a.tr(r, "images up to {mb} MB", "mb", a.cfg.MaxUploadBytes>>20))
		return
	}
	coming := r.ContentLength
	if coming < 0 {
		coming = most
	}
	busy := func() {
		w.Header().Set("Retry-After", "60")
		apiError(w, http.StatusServiceUnavailable, a.tr(r, "the server is busy with other images; please try again in a minute"))
	}
	wait, cancel := context.WithTimeout(r.Context(), tool.wait)
	defer cancel()
	who := strconv.FormatInt(u.ID, 10)
	if !a.tooling.lock(wait, who) {
		busy()
		return
	}
	defer a.tooling.unlock(who)
	room, err := a.toolFiles.Take(wait, coming)
	if err != nil {
		busy()
		return
	}
	defer room()
	http.NewResponseController(w).SetReadDeadline(time.Now().Add(time.Minute))
	r.Body = http.MaxBytesReader(w, r.Body, most)
	r.ParseMultipartForm(most)
	img, size, err := formFile(r, "file", a.cfg.MaxUploadBytes)
	if err != nil {
		apiError(w, http.StatusBadRequest, a.localizedError(withLang(r), err.Error()))
		return
	}
	defer img.Close()
	first := make([]byte, 64)
	n, _ := img.ReadAt(first, 0)
	if _, ok := imaging.Sniff(first[:n]); !ok {
		apiError(w, http.StatusBadRequest, imaging.ErrUnsupported.Error())
		return
	}
	if tool.maxPix > 0 {
		if cfg, _, err := image.DecodeConfig(io.NewSectionReader(img, 0, size)); err == nil && int64(cfg.Width)*int64(cfg.Height) > tool.maxPix {
			apiError(w, http.StatusRequestEntityTooLarge, a.tr(r, "this image is {w}×{h}; resize it to about {mp} megapixel first", "w", cfg.Width, "h", cfg.Height, "mp", tool.maxPix/1_000_000))
			return
		}
	}
	var body io.Reader = io.NewSectionReader(img, 0, size)
	ctype := "application/octet-stream"
	if tool.needMask {
		mask, maskSize, err := formFile(r, "mask", a.cfg.MaxUploadBytes)
		if err != nil {
			apiError(w, http.StatusBadRequest, a.tr(r, "paint over what to erase first"))
			return
		}
		defer mask.Close()
		var frame bytes.Buffer
		mw := multipart.NewWriter(&frame)
		mw.CreateFormFile("image", "image")
		one := frame.String()
		frame.Reset()
		mw.CreateFormFile("mask", "mask")
		two := frame.String()
		frame.Reset()
		mw.Close()
		body = io.MultiReader(strings.NewReader(one), body, strings.NewReader(two), io.NewSectionReader(mask, 0, maskSize), &frame)
		size += int64(len(one)+len(two)+frame.Len()) + maskSize
		ctype = mw.FormDataContentType()
	}

	// The day's share counts only what gets a result: it is taken here, after the checks above, and given
	// back below when the queue or the AI service fails. Taking it first keeps racing requests from going
	// over the number; giving back only touches the window it was taken from. It is kept in the database,
	// so a restart does not hand the day back.
	perDay := tool.perDay
	if name == "remove-background" {
		perDay = a.cfg.RembgPerDay
	}
	takenAt := time.Now()
	used, allowed, err := a.db.AITake(r.Context(), u.ID, name, perDay, aiDay, takenAt)
	if err != nil {
		a.log.Error("ai tool: day share", "tool", name, "err", err)
		apiError(w, http.StatusInternalServerError, a.tr(r, "couldn't check today's share; please try again"))
		return
	}
	if !allowed {
		_, resets, _ := a.db.AIUsed(r.Context(), u.ID, name, aiDay, takenAt)
		extra := map[string]any{"limit": perDay, "remaining": 0}
		if !resets.IsZero() {
			w.Header().Set("Retry-After", strconv.Itoa(max(1, int(time.Until(resets).Seconds()))))
			extra["resets_at"] = resets.UTC().Format(time.RFC3339)
		}
		apiErrorWith(w, http.StatusTooManyRequests, a.tr(r, "you've used today's {n} of this tool; try again tomorrow", "n", perDay), extra)
		return
	}
	giveBack := func() {
		if perDay > 0 {
			if err := a.db.AIGive(context.Background(), u.ID, name, takenAt); err != nil {
				a.log.Error("ai tool: give back", "tool", name, "err", err)
			}
		}
	}

	wait, cancel = context.WithTimeout(r.Context(), tool.wait)
	defer cancel()
	select {
	case aiSlot <- struct{}{}:
		defer func() { <-aiSlot }()
	case <-wait.Done():
		giveBack()
		busy()
		return
	}

	req, _ := http.NewRequestWithContext(r.Context(), http.MethodPost, a.cfg.RembgURL+tool.path, body)
	req.ContentLength = size
	req.Header.Set("Content-Type", ctype)
	resp, err := aiClient.Do(req)
	if err != nil { // service down, timeout, or the caller went away
		giveBack()
		a.log.Error("ai tool", "tool", name, "err", err)
		apiError(w, http.StatusBadGateway, a.tr(r, "this tool is unavailable right now"))
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		giveBack()
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		a.log.Error("ai tool", "tool", name, "status", resp.Status, "body", string(msg))
		if resp.StatusCode == http.StatusUnprocessableEntity {
			apiError(w, http.StatusUnprocessableEntity, string(msg))
			return
		}
		apiError(w, http.StatusBadGateway, a.tr(r, "the tool couldn't process this image"))
		return
	}
	a.db.CountUsage(r.Context(), name)
	if perDay > 0 { // what is left of today's share, for clients that want to show it
		w.Header().Set("X-Day-Limit", strconv.Itoa(perDay))
		w.Header().Set("X-Day-Remaining", strconv.Itoa(max(perDay-used, 0)))
	}
	w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
	w.Header().Set("Cache-Control", "no-store")
	io.Copy(w, io.LimitReader(resp.Body, 300<<20))
}

func formFile(r *http.Request, field string, limit int64) (multipart.File, int64, error) {
	f, fh, err := r.FormFile(field)
	if err != nil {
		return nil, 0, fmt.Errorf("send the image in a “%s” field", field)
	}
	if fh.Size > limit {
		f.Close()
		return nil, 0, fmt.Errorf("images up to %d MB", limit>>20)
	}
	return f, fh.Size, nil
}

func formBytes(r *http.Request, field string, limit int64) ([]byte, error) {
	f, size, err := formFile(r, field, limit)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data := make([]byte, size)
	_, err = io.ReadFull(f, data)
	return data, err
}
