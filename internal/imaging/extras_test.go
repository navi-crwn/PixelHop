package imaging

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"slices"
	"strings"
	"testing"
)

// secretEXIF is an EXIF part that names a camera and a place.
func secretEXIF() []byte {
	ifd := make([]byte, 2+24+4)
	binary.LittleEndian.PutUint16(ifd[0:], 2)
	binary.LittleEndian.PutUint16(ifd[2:], 0x010F)
	binary.LittleEndian.PutUint16(ifd[14:], 0x8825)
	return appSegment(0xE1, "Exif\x00\x00II*\x00\x08\x00\x00\x00"+string(ifd)+"GPS-SECRET")
}

// A picture of 48x32 in ten scans, as many websites and some phones save them.
var progressive, _ = base64.StdEncoding.DecodeString(strings.Join(strings.Fields(`
/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDABQODxIPDRQSEBIXFRQYHjIhHhwcHj0sLiQySUBMS0dARkVQWnNiUFVtVkVGZIhlbXd7gYKBTmCNl4x9lnN+gX
z/2wBDARUXFx4aHjshITt8U0ZTfHx8fHx8fHx8fHx8fHx8fHx8fHx8fHx8fHx8fHx8fHx8fHx8fHx8fHx8fHx8fHx8fHz/wgARCAAgADADASIAAhEBAxEB
/8QAGAAAAwEBAAAAAAAAAAAAAAAAAgMEAQD/xAAXAQADAQAAAAAAAAAAAAAAAAABAwQA/9oADAMBAAIQAxAAAAFQ5SlyMqASzZTObSfKYU80do2ynpu//8
QAGxAAAgMBAQEAAAAAAAAAAAAAAAEQERICITH/2gAIAQEAAQUCvRlmWZcpW14VcNXHP2Lsfkro0aNsrR//xAAdEQACAQQDAAAAAAAAAAAAAAAAAwECBBMh
EhRR/9oACAEDAQE/AXPxag7TBLobBcImueVJgb4ITi3J/8QAFBEBAAAAAAAAAAAAAAAAAAAAIP/aAAgBAgEBPwFf/8QAGxAAAQUBAQAAAAAAAAAAAAAAIg
AgMVGRMMH/2gAIAQEABj8CKb4Djy1/iGaX/8QAIBAAAQMEAgMAAAAAAAAAAAAAAQAQETFBUfAhgWFxkf/aAAgBAQABPyGOh3lEVpBobFepF7iEdIiMKGgs
AGKOTw0FDWYjKPJliDyFHBRGwXwNbCo6HWV//9oADAMBAAIAAwAAABBx5B7in//EABwRAQACAgMBAAAAAAAAAAAAAAEAESGhMUFRkf/aAAgBAwEBPxAEZn
RKm8fIgxSTtR5C6poPK6n/xAAWEQEBAQAAAAAAAAAAAAAAAAABABH/2gAIAQIBAT8QW1h2Sxgv/8QAIhABAAEDAwQDAAAAAAAAAAAAAREAITFBUWEQcZHw
gaGx/9oACAEBAAE/EMK3QSPAPLN3NimiFhP0NCF4cLQMA9mkRhEeekBoy0ogTyiR93zWbJd1/ha/7xaekSc6O1Iijko9skT1xZLsv8r3/ebRSiRPAZH3bN
KTCWegYPYojuDxWqHvagVJHMfYexpWVbqbHkvhm5m7X//Z`), ""))

// Phones put more behind the picture: a second one with its own EXIF, or the clip of a moving photo. All of it was kept,
// place and camera included, and the page said that nothing had been removed.
func TestNothingFollowsAStoredPicture(t *testing.T) {
	plain := sampleJPEG(t, 40, 20)
	second := slices.Concat([]byte{0xFF, 0xD8}, secretEXIF(), plain[2:])
	mpf := slices.Concat([]byte{0xFF, 0xD8}, appSegment(0xE2, "MPF\x00II*\x00GPS-SECRET"), plain[2:])
	eoi := len(progressive) - 2
	sos := bytes.LastIndex(progressive, []byte{0xFF, 0xDA})
	for name, c := range map[string]struct {
		in, want []byte
		found    []string
	}{
		"nothing to do":                 {plain, plain, nil},
		"progressive, nothing to do":    {progressive, progressive, nil},
		"a second picture":              {slices.Concat(mpf, second), plain, []string{"gps", "camera", "extra"}},
		"two more, and padding":         {slices.Concat(plain, make([]byte, 99), plain, second, []byte("GPS-SECRET")), plain, []string{"gps", "camera", "extra"}},
		"a moving photo":                {slices.Concat(plain, []byte("\x00\x00\x00\x18ftypmp42GPS-SECRET")), plain, []string{"extra"}},
		"a note behind a progressive":   {slices.Concat(progressive, []byte("GPS-SECRET")), progressive, nil},
		"EXIF between the scans":        {slices.Concat(progressive[:sos], secretEXIF(), progressive[sos:]), progressive, []string{"gps", "camera"}},
		"EXIF after the last scan":      {slices.Concat(progressive[:eoi], secretEXIF(), progressive[eoi:]), progressive, []string{"gps", "camera"}},
		"other parts of camera makers":  {slices.Concat([]byte{0xFF, 0xD8}, appSegment(0xE4, "GPS-SECRET"), appSegment(0xEC, "GPS-SECRET"), appSegment(0xE0, "JFXX\x00GPS-SECRET"), plain[2:]), plain, nil},
		"a comment, and a profile kept": {slices.Concat([]byte{0xFF, 0xD8}, appSegment(0xE2, "ICC_PROFILE\x00\x01\x01colours"), appSegment(0xFE, "GPS-SECRET"), plain[2:]), slices.Concat([]byte{0xFF, 0xD8}, appSegment(0xE2, "ICC_PROFILE\x00\x01\x01colours"), plain[2:]), []string{"comment"}},
	} {
		p, err := Process(c.in, 1e6)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if !bytes.Equal(p.Data, c.want) {
			t.Errorf("%s: %d bytes stored, want %d; secret kept: %v", name, len(p.Data), len(c.want), bytes.Contains(p.Data, []byte("GPS-SECRET")))
		}
		if got := MetadataFound(c.in); !slices.Equal(got, c.found) {
			t.Errorf("%s: found %v, want %v", name, got, c.found)
		}
	}
	// Damaged in a way that hides where the picture ends: saved again from its pixels.
	broken := slices.Concat(plain[:len(plain)-2], []byte{0xFF, 0x3A, 0xFF, 0xFF}, second)
	if p, err := Process(broken, 1e6); err == nil && bytes.Contains(p.Data, []byte("GPS-SECRET")) {
		t.Error("a damaged file kept its second picture")
	}
}

func TestOnlyKnownPartsOfPNGAndWebPAreKept(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	plain := buf.Bytes()
	chunk := func(typ, data string) []byte {
		b := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
		b = append(b, typ+data...)
		return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(b[4:]))
	}
	end := len(plain) - 12
	for name, in := range map[string][]byte{
		"a chunk of a camera maker":    slices.Concat(plain[:end], chunk("caMe", "GPS-SECRET"), plain[end:]),
		"a chunk behind the picture":   slices.Concat(plain, chunk("caMe", "GPS-SECRET")),
		"a second file behind it":      slices.Concat(plain, []byte("PK\x03\x04GPS-SECRET")),
		"a picture behind the picture": slices.Concat(plain, []byte{0xFF, 0xD8}, secretEXIF()),
	} {
		p, err := Process(in, 1e6)
		if err != nil {
			t.Errorf("PNG, %s: %v", name, err)
		} else if !bytes.Equal(p.Data, plain) {
			t.Errorf("PNG, %s: %d bytes stored, want %d", name, len(p.Data), len(plain))
		}
	}

	webp, _ := base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==") // one pixel, lossless
	riff := func(chunks ...[]byte) []byte {
		b := append([]byte("RIFF\x00\x00\x00\x00WEBP"), slices.Concat(chunks...)...)
		binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
		return b
	}
	part := func(typ, data string) []byte {
		return append(binary.LittleEndian.AppendUint32([]byte(typ), uint32(len(data))), data...)
	}
	for name, in := range map[string][]byte{
		"behind the file":         slices.Concat(webp, []byte("GPS-SECRET")),
		"EXIF in a simple file":   riff(webp[12:], part("EXIF", "GPS-SECRET")),
		"an unknown part":         riff(webp[12:], part("caMe", "GPS-SECRET")),
		"parts behind the ending": slices.Concat(webp, part("EXIF", "GPS-SECRET")),
	} {
		p, err := Process(in, 1e6)
		if err != nil {
			t.Errorf("WebP, %s: %v", name, err)
		} else if !bytes.Equal(p.Data, webp) {
			t.Errorf("WebP, %s: %q", name, p.Data)
		}
	}
}

// A photo that is turned is saved again; without its profile the colours of a phone came out duller.
func TestTurnedPhotoKeepsItsProfile(t *testing.T) {
	profile := appSegment(0xE2, "ICC_PROFILE\x00\x01\x01colours")
	in := withExif(sampleJPEG(t, 40, 20), 6)
	in = slices.Concat(in[:2], profile, in[2:])
	p, err := Process(in, 1e6)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(p.Data[2:], profile) || bytes.Contains(p.Data, []byte("GPS-SECRET")) {
		t.Errorf("starts with %q", p.Data[:60])
	}
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(p.Data)); err != nil || cfg.Width != 20 {
		t.Errorf("%v, %d wide", err, cfg.Width)
	}
}
