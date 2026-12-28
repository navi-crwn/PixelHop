package app

import (
	"bytes"
	"encoding/json"
	"image"
	"image/jpeg"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/navi-crwn/pixelhop/internal/imaging"
)

// slowUpload begins an upload and stops halfway; finish sends the rest and returns the answer.
func slowUpload(t *testing.T, url string, header http.Header, data []byte) (finish func() int) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", "slow.png")
	fw.Write(data)
	mw.Close()
	pr, pw := io.Pipe()
	req, _ := http.NewRequest("POST", url, pr)
	req.Header = header.Clone()
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.ContentLength = int64(body.Len())
	code := make(chan int, 1)
	go func() {
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			code <- 0
			return
		}
		resp.Body.Close()
		code <- resp.StatusCode
	}()
	pw.Write(body.Next(body.Len() / 2))
	return func() int {
		pw.Write(body.Bytes())
		pw.Close()
		return <-code
	}
}

// One slow sender used to hold up every upload of the site until its own was through.
func TestSlowSenderHoldsUpNobodyElse(t *testing.T) {
	a, h := guestApp(t)
	srv := httptest.NewServer(h)
	defer srv.Close()
	_, key := member(t, a, "quick@example.com")
	_, other := member(t, a, "slow@example.com")

	var finish []func() int
	for i := range 3 { // three pictures of one member, on a bad line
		finish = append(finish, slowUpload(t, srv.URL+"/api/v1/upload", http.Header{"Authorization": {"Bearer " + other}}, noisePNG(int64(100+i))))
	}
	time.Sleep(100 * time.Millisecond)

	client := &http.Client{Timeout: 5 * time.Second}
	send := func(path, key string, data []byte) int {
		req := uploadRequest(t, srv.URL+path, data)
		req.RequestURI = ""
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			return 0
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := send("/api/v1/upload", key, noisePNG(1)); code != 200 {
		t.Errorf("another member: %d", code)
	}
	if code := send("/api/v1/upload", "", noisePNG(2)); code != 200 {
		t.Errorf("a guest: %d", code)
	}
	if code := send("/api/v1/upload", other, noisePNG(3)); code != 200 {
		t.Errorf("the same member on a better line: %d", code)
	}
	for i, f := range finish {
		if code := f(); code != 200 {
			t.Errorf("slow upload %d: %d", i, code)
		}
	}
	if n := len(a.sending.m) + len(a.guests.m) + len(a.quota.m); n != 0 {
		t.Errorf("%d places still taken", n)
	}
}

// The files of one guest still count exactly, now that uploads no longer wait for each other.
func TestGuestDayHoldsUnderParallelUploads(t *testing.T) {
	a, h := guestApp(t)
	a.db.SetSetting(t.Context(), "guest_daily_max", "3")
	var ok atomic.Int32
	var wg sync.WaitGroup
	for i := range 12 {
		req := uploadRequest(t, "/api/v1/upload", noisePNG(int64(i+1)))
		wg.Go(func() {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			switch rec.Code {
			case 200:
				ok.Add(1)
			case 429:
			case 400: // refused as a file of the batch: the share ran out while it waited
			default:
				t.Errorf("%d %s", rec.Code, rec.Body)
			}
		})
	}
	wg.Wait()
	if ok.Load() != 3 {
		t.Errorf("%d files stored, the day's share is 3", ok.Load())
	}
}

// Several uploads that each fit when they began must not fill the disk together.
func TestUploadStopsWhenTheDiskRunsLow(t *testing.T) {
	a, h := guestApp(t)
	var asked atomic.Int32
	a.space = func(string) (int64, int64) {
		if asked.Add(1) > 2 { // the look before the upload: two folders
			return 1 << 20, 20 << 30
		}
		return 10 << 30, 20 << 30
	}
	_, key := member(t, a, "disk@example.com")
	req := uploadRequest(t, "/api/v1/upload", bytes.Repeat([]byte("x"), 9<<20))
	req.Header.Set("Authorization", "Bearer "+key)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusInsufficientStorage || rec.Header().Get("Retry-After") == "" || !strings.Contains(rec.Body.String(), storagePaused) {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}

	asked.Store(-100)
	rec, r := call(t, h, "POST", "/api/v1/uploads", key, map[string]any{"name": "v.mp4", "size": 8 << 20})
	if rec.Code != 200 {
		t.Fatalf("start: %d %s", rec.Code, r.Error)
	}
	var start struct{ ID string }
	json.Unmarshal(r.Data, &start)
	asked.Store(0)
	req = httptest.NewRequest("PUT", "/api/v1/uploads/"+start.ID+"?offset=0", bytes.NewReader(make([]byte, 8<<20)))
	req.Header.Set("Authorization", "Bearer "+key)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusInsufficientStorage || a.chunks.get(start.ID).got != 0 {
		t.Errorf("piece: %d %s, %d kept", rec.Code, rec.Body, a.chunks.get(start.ID).got)
	}
}

// When everything is taken the answer is that the server is busy, not a refusal of the file, and not a wait without end.
func TestBusyIsNotTheFilesFault(t *testing.T) {
	a, h := guestApp(t)
	_, key := member(t, a, "busy@example.com")
	a.files.Patience = 20 * time.Millisecond
	done, err := a.files.Take(t.Context(), fileMemory)
	if err != nil {
		t.Fatal(err)
	}
	send := func() *httptest.ResponseRecorder {
		req := uploadRequest(t, "/api/v1/upload", noisePNG(5))
		req.Header.Set("Authorization", "Bearer "+key)
		req.AddCookie(&http.Cookie{Name: langCookie, Value: "de"})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := send(); rec.Code != 503 || rec.Header().Get("Retry-After") == "" || !strings.Contains(rec.Body.String(), "beschäftigt") {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	done()
	if rec := send(); rec.Code != 200 {
		t.Errorf("afterwards: %d %s", rec.Code, rec.Body)
	}
	if all := int64(imaging.Memory + fileMemory + toolMemory); all > imaging.GoLimit(80_000_000) || imaging.GoLimit(80_000_000) > 900<<20 {
		t.Errorf("%d MB for pictures and files, Go cleans up from %d MB, the service gets 1024 MB", all>>20, imaging.GoLimit(80_000_000)>>20)
	}
}

// Sizes made on request: a new one always works, the oldest goes; and a WebP needs no AI service for it.
func TestSizesOnRequest(t *testing.T) {
	a, h := guestApp(t)
	_, key := member(t, a, "sizes@example.com")
	id := upload(t, h, key, 1)[0]
	im, _ := a.db.Image(t.Context(), id)
	for i := range maxVariants {
		a.db.AddVariant(t.Context(), id, "variants/"+id+"/old-"+strconv.Itoa(i), 1)
	}
	if rec := fetch(h, "/i/"+id+"."+im.Ext+"?w=20"); rec.Code != 200 {
		t.Fatalf("one more size: %d %s", rec.Code, rec.Body)
	}
	have := a.db.Variants(t.Context(), id)
	if len(have) != maxVariants || strings.HasSuffix(have[0], "/old-0") || !strings.HasSuffix(have[0], "/old-1") {
		t.Errorf("%d kept, the oldest is %s", len(have), have[0])
	}

	webp := []byte("RIFF\x1a\x00\x00\x00WEBPVP8L\x0d\x00\x00\x00/\x00\x00\x00\x10\x07\x10\x11\x11\x88\x88\xfe\x07\x00")
	req := uploadRequest(t, "/api/v1/upload", webp)
	req.Header.Set("Authorization", "Bearer "+key)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out struct{ Data struct{ ID string } }
	json.Unmarshal(rec.Body.Bytes(), &out)
	if rec = fetch(h, "/i/"+out.Data.ID+".webp?w=100"); rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "image/") {
		t.Errorf("WebP: %d %s", rec.Code, rec.Body)
	}
	if rec = fetch(h, "/i/"+out.Data.ID+".webp?w=100&format=webp"); rec.Code != 422 {
		t.Errorf("WebP asked for by name: %d", rec.Code)
	}
}

// The page of a picture names what was taken out of it, in the visitor's language.
func TestPageNamesWhatWasRemoved(t *testing.T) {
	a, h := guestApp(t)
	_, key := member(t, a, "removed@example.com")
	var plain bytes.Buffer
	jpeg.Encode(&plain, image.NewGray(image.Rect(0, 0, 40, 30)), nil)
	exif := "\xff\xe1\x00\x28Exif\x00\x00II*\x00\x08\x00\x00\x00\x02\x00\x0f\x01\x02\x00\x01\x00\x00\x00A\x00\x00\x00\x25\x88\x04\x00\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00"
	exif = "\xff\xe1" + string([]byte{0, byte(len(exif) - 2)}) + exif[4:]
	second := append([]byte("\xff\xd8"+exif), plain.Bytes()[2:]...)
	req := uploadRequest(t, "/api/v1/upload", append(bytes.Clone(plain.Bytes()), second...))
	req.Header.Set("Authorization", "Bearer "+key)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out struct {
		Data struct {
			ID      string
			Removed []string
		}
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if len(out.Data.Removed) != 3 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if file := fetch(h, "/i/"+out.Data.ID+".jpg").Body.Bytes(); !bytes.Equal(file, plain.Bytes()) {
		t.Errorf("%d bytes stored, the picture alone has %d", len(file), plain.Len())
	}
	r := httptest.NewRequest("GET", "/"+out.Data.ID, nil)
	r.AddCookie(&http.Cookie{Name: langCookie, Value: "de"})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if !strings.Contains(rec.Body.String(), "GPS-Standort, Kameradaten, zweites Bild oder Clip in der Datei") {
		t.Error("the page does not name what was removed")
	}
}

// The magic eraser sends the picture and the painted mask to the AI service as they came.
func TestEraserSendsPictureAndMask(t *testing.T) {
	a, h := guestApp(t)
	_, key := member(t, a, "eraser@example.com")
	picture, mask := noisePNG(1), noisePNG(2)
	ai := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength <= 0 {
			t.Error("the AI service needs to know the length")
		}
		for name, want := range map[string][]byte{"image": picture, "mask": mask} {
			f, _, err := r.FormFile(name)
			if err != nil {
				t.Errorf("%s: %v", name, err)
				continue
			}
			if got, _ := io.ReadAll(f); !bytes.Equal(got, want) {
				t.Errorf("%s: %d bytes arrived, want %d", name, len(got), len(want))
			}
		}
		w.Header().Set("Content-Type", "image/png")
		w.Write(picture)
	}))
	defer ai.Close()
	a.cfg.RembgURL = ai.URL
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for name, data := range map[string][]byte{"file": picture, "mask": mask} {
		fw, _ := mw.CreateFormFile(name, name+".png")
		fw.Write(data)
	}
	mw.Close()
	req := httptest.NewRequest("POST", "/api/v1/tools/erase", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+key)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), picture) {
		t.Errorf("%d %.200s", rec.Code, rec.Body)
	}
}
