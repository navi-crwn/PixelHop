package app

import (
	"bytes"
	"encoding/binary"
	"mime/multipart"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

// film is a small MP4 with the place where it was filmed, as a phone writes it.
func film() []byte {
	box := func(kind string, parts ...[]byte) []byte {
		in := slices.Concat(parts...)
		return append(append(binary.BigEndian.AppendUint32(nil, uint32(len(in)+8)), kind...), in...)
	}
	none := func(n int) []byte { return make([]byte, n) }
	size := []byte{7, 0x80, 0, 0, 4, 0x38, 0, 0} // 1920 x 1080
	return slices.Concat(box("ftyp", []byte("isom\x00\x00\x02\x00isom")), box("mdat", []byte("moving picture")),
		box("moov", box("mvhd", none(100)),
			box("trak", box("tkhd", none(76), size), box("mdia", box("mdhd", none(24)), box("hdlr", none(8), []byte("vide"), none(13)), box("minf"))),
			box("udta", box("\xa9xyz", []byte("\x00\x10\x15\xc7+52.5200+013.4050/")))))
}

// The pages promise that the location goes. That holds on a server without ffmpeg too, such as the Docker image.
func TestVideoWithoutFFmpeg(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	a, h := guestApp(t)
	_, key := member(t, a, "film@example.com")
	d := uploadFile(t, h, key, "holiday.mp4", film())
	id := d["id"].(string)
	if rm, _ := d["removed"].([]any); len(rm) != 1 || rm[0] != "GPS location" {
		t.Errorf("removed: %v", d["removed"])
	}
	got := fetch(h, "/i/"+id+".mp4").Body.Bytes()
	if bytes.Contains(got, []byte("52.52")) || !bytes.Contains(got, []byte("moving picture")) {
		t.Errorf("served: %q", got)
	}
	if page := fetch(h, "/"+id).Body.String(); !strings.Contains(page, "1920 × 1080") || !strings.Contains(page, "GPS location") {
		t.Error("the page does not say its size, or what was removed")
	}

	// One whose structure nobody can follow may carry anything: it is not published.
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", "odd.mp4")
	fw.Write(append(film()[:60], "+52.5200+013.4050/"...))
	mw.Close()
	req := httptest.NewRequest("POST", "/api/v1/upload", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+key)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 422 && rec.Code != 400 && rec.Code != 415 {
		t.Errorf("a file that can't be followed: %d %s", rec.Code, rec.Body)
	}
}

func TestCleanMediaTakesVideosToo(t *testing.T) {
	a, h := guestApp(t)
	ctx := t.Context()
	_, key := member(t, a, "film@example.com")
	id := upload(t, h, key, 1)[0]
	im, _ := a.db.Image(ctx, id)
	old := film()
	a.store.Put(ctx, "old.mp4", bytes.NewReader(old), int64(len(old)), "video/mp4")
	a.db.Exec(`UPDATE images SET mime='video/mp4', ext='mp4', key_full='old.mp4', size=? WHERE id=?`, len(old), id)
	for i, cleaned := range []int{1, 0} {
		a.db.SetSetting(ctx, cleanDone, "")
		c := &cleaner{db: a.db, tmp: t.TempDir(), backends: a.backends, grace: time.Millisecond, report: CleanReport{Kinds: map[string]int{}}}
		if err := c.run(ctx, false, func(CleanReport) {}); err != nil || c.report.Cleaned != cleaned || c.report.Kinds["gps"] != cleaned || len(c.report.Failed) > 0 {
			t.Fatalf("run %d: %v %+v", i, err, c.report)
		}
	}
	im, _ = a.db.Image(ctx, id)
	if im.KeyFull != "old_c.mp4" || im.Stripped != "gps" || hasObject(a, "old.mp4") {
		t.Errorf("%+v", im)
	}
	if got := fetch(h, "/i/"+id+".mp4").Body.Bytes(); bytes.Contains(got, []byte("52.52")) || int64(len(got)) != im.Size {
		t.Errorf("served: %q", got)
	}
}
