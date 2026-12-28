package video

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func u32(v ...uint32) (b []byte) {
	for _, x := range v {
		b = binary.BigEndian.AppendUint32(b, x)
	}
	return b
}

func bx(kind string, parts ...[]byte) []byte {
	in := bytes.Join(parts, nil)
	return append(append(u32(uint32(len(in)+8)), kind...), in...)
}

// phone is what a phone or an action camera records: a turned picture, a track with positions, and more of them around it.
func phone(wide bool) (file, picture []byte) {
	ftyp := bx("ftyp", []byte("qt  "), u32(0), []byte("qt  "))
	picture = bytes.Repeat([]byte("picture!"), 40)
	first, second := []byte("GPS5 52.5200,13.4050"), []byte("GPS5 52.5201,13.4051 and more")
	media := bytes.Join([][]byte{first[:10], first[10:], picture, second}, nil)
	mdat := bx("mdat", media)
	start := uint32(len(ftyp) + 8)
	hdlr := func(kind, name string) []byte {
		return bx("hdlr", u32(0), []byte("mhlr"), []byte(kind), u32(0, 0, 0), []byte(name))
	}
	dates := func(kind string, rest ...[]byte) []byte {
		return bx(kind, append([][]byte{u32(0, 0xE1234567, 0xE1234568)}, rest...)...)
	}
	places := bx("stco", u32(0, 2, start, start+uint32(len(first)+len(picture))))
	if wide {
		places = bx("co64", u32(0, 2, 0, start, 0, start+uint32(len(first)+len(picture))))
	}
	matrix := u32(0, 0x10000, 0, 0xFFFF0000, 0, 0, 0, 0, 0x40000000)
	moov := bx("moov",
		dates("mvhd", make([]byte, 88)),
		bx("trak",
			dates("tkhd", u32(1, 0, 0, 0, 0, 0, 0), matrix, u32(1920<<16, 1080<<16)),
			bx("mdia", dates("mdhd", u32(600, 600, 0)), hdlr("vide", "Pocket Cam 7"),
				bx("minf", bx("stbl", bx("stsd", u32(0, 0)), bx("stsz", u32(0, uint32(len(picture)), 1)),
					bx("stsc", u32(0, 1, 1, 1, 1)), bx("stco", u32(0, 1, start+uint32(len(first))))))),
			bx("udta", bx("name", []byte("Pocket Cam 7"))),
		),
		bx("trak", dates("tkhd", make([]byte, 72)), bx("mdia", dates("mdhd", u32(600, 600, 0)), hdlr("meta", "GPS"),
			bx("minf", bx("stbl", bx("stsd", u32(0, 1), bx("gpmd")),
				bx("stsz", u32(0, 0, 3, 10, uint32(len(first)-10), uint32(len(second)))),
				bx("stsc", u32(0, 2, 1, 2, 1, 2, 1, 1)), places)))),
		bx("udta", bx("\xa9xyz", []byte("\x00\x12\x15\xc7+52.5200+013.4050/")), u32(0)),
		bx("meta", hdlr("mdta", ""), []byte("com.apple.quicktime.location.ISO6709 com.apple.quicktime.make Pocket")),
	)
	file = bytes.Join([][]byte{ftyp, mdat, bx("uuid", []byte("0123456789abcdef<x:xmpmeta>52.52</x:xmpmeta>")), moov,
		[]byte("\x00\x00\x00\x00\x01\x0aSEFH 52.5200 behind the end SEFT")}, nil)
	return file, picture
}

type memory struct{ b []byte }

func (m *memory) ReadAt(p []byte, at int64) (int, error) {
	if n := copy(p, m.b[min(at, int64(len(m.b))):]); n < len(p) {
		return n, io.EOF
	}
	return len(p), nil
}

func (m *memory) WriteAt(p []byte, at int64) (int, error) {
	if at+int64(len(p)) > int64(len(m.b)) {
		return 0, errors.New("written behind the end")
	}
	return copy(m.b[at:], p), nil
}

func (m *memory) Truncate(n int64) error { m.b = m.b[:n]; return nil }

func clean(t *testing.T, data []byte) ([]byte, Info, error) {
	m := &memory{bytes.Clone(data)}
	info, err := Clean(m, int64(len(data)))
	return m.b, info, err
}

func checkClean(t *testing.T, out []byte, secrets ...string) {
	t.Helper()
	for _, s := range secrets {
		if bytes.Contains(out, []byte(s)) {
			t.Errorf("%q is still in the file", s)
		}
	}
	again, info, err := clean(t, out)
	if err != nil || info.Changed || !bytes.Equal(again, out) {
		t.Errorf("a clean file is changed again: %v %+v", err, info)
	}
}

func TestCleanMP4(t *testing.T) {
	for _, wide := range []bool{false, true} {
		file, picture := phone(wide)
		out, info, err := clean(t, file)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Join(info.Found, ",") != "gps,camera,date" || !info.Changed || info.Width != 1080 || info.Height != 1920 {
			t.Errorf("%+v", info)
		}
		checkClean(t, out, "52.52", "GPS", "xyz", "Pocket", "location", "SEFT", "xmpmeta", "\xE1\x23\x45")
		if at := bytes.Index(file, picture); !bytes.Equal(out[at:at+len(picture)], picture) {
			t.Error("the picture changed")
		}
		if n := bytes.Count(out, []byte("trak")); n != 1 {
			t.Errorf("%d tracks", n)
		}
	}
}

func TestCleanMP4Refuses(t *testing.T) {
	good, _ := phone(false)
	moov, behind := bytes.Index(good, []byte("moov"))-4, bytes.Index(good, []byte("SEFH"))-6
	for name, data := range map[string][]byte{
		"no index":                  good[:moov],
		"index cut off":             good[:moov+200],
		"nothing":                   []byte("\x00\x00\x00\x08ftyp"),
		"packed index":              bytes.Join([][]byte{bx("ftyp"), bx("mdat"), bx("moov", bx("cmov", []byte("x")))}, nil),
		"positions in many parts":   append(good[:behind:behind], bx("moof", bx("mfhd"))...),
		"a track without an owner":  bytes.Join([][]byte{bx("ftyp"), bx("mdat"), bx("moov", bx("trak", bx("tkhd")))}, nil),
		"a table longer than it is": bytes.Replace(good, u32(0, 2, 1, 2, 1, 2, 1, 1), u32(0, 0xFFFFFFFF, 1, 2, 1, 2, 1, 1), 1),
	} {
		if _, info, err := clean(t, data); !errors.Is(err, ErrFormat) {
			t.Errorf("%s: %v %+v", name, err, info)
		}
	}
	cut, _, err := clean(t, bytes.Join([][]byte{bx("ftyp"), bx("moov", bx("udta", []byte("\xa9xyz+52.52"))), u32(1 << 20), []byte("mdat the start")}, nil))
	if err != nil || bytes.Contains(cut, []byte("52.52")) || !bytes.Contains(cut, []byte("the start")) {
		t.Errorf("a recording that was cut off: %v %q", err, cut)
	}
}

func eb(id uint64, parts ...[]byte) []byte {
	in := bytes.Join(parts, nil)
	return append(append(name(id), 0x40|byte(len(in)>>8), byte(len(in))), in...)
}

func name(id uint64) (b []byte) {
	for s := 24; s >= 0; s -= 8 {
		if x := byte(id >> s); x != 0 || len(b) > 0 {
			b = append(b, x)
		}
	}
	return b
}

func TestCleanMKV(t *testing.T) {
	const tags, attachments, title = 0x1254C367, 0x1941A469, 0x7BA9
	track := func(n, kind byte, more ...[]byte) []byte {
		return eb(idTrack, append([][]byte{eb(idNumber, []byte{n}), eb(idType, []byte{kind}), eb(idName, []byte("Pocket Cam 7"))}, more...)...)
	}
	head := eb(0x1A45DFA3, []byte("webm"))
	about := [][]byte{
		eb(idInfo, eb(idScale, []byte{1}), eb(idDate, []byte("12345678")), eb(title, []byte("At home")), eb(idMuxer, []byte("Lavf")), eb(idWriter, []byte("Pocket"))),
		eb(idTracks, track(1, 1, eb(idVideo, eb(idWidth, []byte{5, 0}), eb(idHeight, []byte{2, 0xD0}))), track(2, 0x21)),
	}
	blocks := [][]byte{eb(idTime, []byte{0}), eb(idSimpleBlock, []byte("\x81\x00\x00\x80picture one")), eb(idSimpleBlock, []byte("\x82\x00\x00\x80 52.5200")),
		eb(idGroup, eb(idBlock, []byte("\x82\x00\x00\x00 52.5201"))), eb(idGroup, eb(idBlock, []byte("\x81\x00\x00\x00picture two")))}
	end := bytes.Join([][]byte{eb(tags, []byte("LOCATION 52.5200 MAKE Pocket ENCODER x")), eb(attachments, []byte("cover.jpg 52.5200"))}, nil)
	open := []byte{0x01, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}
	for kind, file := range map[string][]byte{
		"finished": append(append([]byte{}, head...), eb(idSegment, append(append([][]byte{}, about...), eb(idCluster, blocks...), end)...)...),
		"live": bytes.Join([][]byte{head, name(idSegment), open, bytes.Join(about, nil), name(idCluster), open, bytes.Join(blocks, nil),
			name(idCluster), open, bytes.Join(blocks, nil), end}, nil),
	} {
		out, info, err := clean(t, file)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if len(out) != len(file) || strings.Join(info.Found, ",") != "gps,camera,date,software" || info.Width != 1280 || info.Height != 720 {
			t.Errorf("%s: %+v", kind, info)
		}
		checkClean(t, out, "52.52", "Pocket", "At home", "12345678", "LOCATION", "cover")
		if !bytes.Contains(out, []byte("picture one")) || !bytes.Contains(out, []byte("picture two")) {
			t.Errorf("%s: the picture is gone", kind)
		}
	}
	if _, _, err := clean(t, append(head, "no segment"...)); !errors.Is(err, ErrFormat) {
		t.Error(err)
	}
}

// Whatever is sent, the answer comes, and nothing is written outside the file.
func FuzzClean(f *testing.F) {
	a, _ := phone(true)
	f.Add(a)
	f.Add(append(eb(0x1A45DFA3), eb(idSegment, eb(idTracks), eb(idCluster))...))
	f.Fuzz(func(t *testing.T, data []byte) {
		if _, _, err := clean(t, data); err != nil && !errors.Is(err, ErrFormat) {
			t.Error(err)
		}
	})
}

// With ffmpeg at hand: real files play the same, frame by frame.
func TestCleanRealFiles(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	for _, name := range []string{"a.mp4", "a.mov", "part.mp4", "a.3gp", "a.webm", "a.mkv", "live.webm"} {
		p := filepath.Join(dir, name)
		args := []string{"-v", "error", "-f", "lavfi", "-i", "testsrc=size=176x144:rate=15:duration=2", "-f", "lavfi", "-i", "sine=duration=2",
			"-metadata", "location=+52.5200+013.4050/", "-metadata", "title=At home", "-metadata", "creation_time=2026-05-01T10:00:00Z", "-metadata", "make=Pocket"}
		switch name {
		case "part.mp4":
			args = append(args, "-movflags", "frag_keyframe+empty_moov", "-g", "10")
		case "a.3gp":
			args = append(args, "-c:v", "mpeg4", "-c:a", "aac")
		case "live.webm":
			args = append(args, "-live", "1")
		}
		if b, err := exec.Command("ffmpeg", append(args, p)...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", name, err, b)
		}
		frames := func(p string) string {
			b, err := exec.Command("ffmpeg", "-v", "warning", "-i", p, "-f", "framemd5", "-").CombinedOutput()
			if err != nil {
				t.Errorf("%s: %v %s", name, err, b)
			}
			return string(b)
		}
		before, _ := os.ReadFile(p)
		was := frames(p)
		out, info, err := clean(t, before)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		checkClean(t, out, "52.52", "At home", "Pocket")
		os.WriteFile(p, out, 0o600)
		if now := frames(p); now != was {
			t.Errorf("%s plays differently:\n%.600s\n%.600s", name, was, now)
		}
		if info.Width != 176 || info.Height != 144 {
			t.Errorf("%s: %+v", name, info)
		}
		tags, _ := exec.Command("ffprobe", "-v", "error", "-show_entries", "format_tags:stream_tags", p).CombinedOutput()
		if s := string(tags); strings.Contains(s, "2026") || strings.Contains(s, "location") {
			t.Errorf("%s: %s", name, s)
		}
	}
}
