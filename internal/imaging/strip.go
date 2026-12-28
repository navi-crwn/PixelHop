package imaging

import (
	"bytes"
	"encoding/binary"
	"image"
	"slices"
	"strings"
)

// Metadata stripping works on the file's container structure, so the pixels
// are never re-encoded and the image keeps its exact quality.

// stripJPEG keeps what is needed to show the picture: the picture itself, its colour profile and the JFIF and Adobe
// markers. EXIF, XMP, IPTC, comments and every other extra go, and so does all that follows the end of the picture:
// phones put a second picture there (with an EXIF, and so a location, of its own), or the clip of a moving photo.
// stripJPEG returns the stripped file, or the original bytes when its structure can't be parsed
// (Process never stores those: see stripJPEGOK).
func stripJPEG(b []byte) []byte {
	if out, ok := stripJPEGOK(b); ok {
		return out
	}
	return b
}

func stripJPEGOK(b []byte) ([]byte, bool) {
	out := make([]byte, 0, len(b))
	_, ok := walkJPEG(b, func(m byte, part []byte) {
		if m >= 0xE0 && m <= 0xEF || m == 0xFE {
			body := part[4:]
			keep := m == 0xE0 && bytes.HasPrefix(body, []byte("JFIF\x00")) || m == 0xEE && bytes.HasPrefix(body, []byte("Adobe")) ||
				m == 0xE2 && bytes.HasPrefix(body, []byte("ICC_PROFILE\x00"))
			if !keep {
				return
			}
		}
		out = append(out, part...)
	})
	if !ok {
		return b, false
	}
	return out, true
}

// withProfile gives a JPEG that was saved again the colour profile of the original: without it a photo of a phone looks
// duller.
func withProfile(saved, original []byte) []byte {
	out := bytes.Clone(saved[:2])
	walkJPEG(original, func(m byte, part []byte) {
		if m == 0xE2 && bytes.HasPrefix(part[4:], []byte("ICC_PROFILE\x00")) {
			out = append(out, part...)
		}
	})
	return append(out, saved[2:]...)
}

// walkJPEG hands over the parts of a JPEG in order: each marker with its body, and after the header of a scan the scan's
// data (as marker 0). It stops at the end of the picture and returns what follows. ok is false when the structure
// can't be followed, so that nobody can say what is in the file.
func walkJPEG(b []byte, part func(marker byte, part []byte)) (rest []byte, ok bool) {
	if len(b) < 4 || b[0] != 0xFF || b[1] != 0xD8 {
		return nil, false
	}
	part(0xD8, b[:2])
	scanned := false
	for i := 2; i < len(b); {
		if i+1 >= len(b) || b[i] != 0xFF {
			return nil, false // not where a marker should be
		}
		m := b[i+1]
		switch {
		case m == 0xFF: // fill byte
			i++
			continue
		case m == 0xD9:
			part(m, b[i:i+2])
			return b[i+2:], scanned
		case m >= 0xD0 && m <= 0xD7 || m == 0x01: // markers without a length
			part(m, b[i:i+2])
			i += 2
			continue
		}
		if i+4 > len(b) {
			return nil, false
		}
		end := i + 2 + int(binary.BigEndian.Uint16(b[i+2:]))
		if end < i+4 || end > len(b) {
			return nil, false
		}
		part(m, b[i:end])
		if i = end; m != 0xDA {
			continue
		}
		// The data of a scan goes on to the next real marker: FF 00 is a byte of the data, FF D0 to D7 a restart point.
		scanned = true
		for i < len(b) && !(b[i] == 0xFF && i+1 < len(b) && b[i+1] != 0 && !(b[i+1] >= 0xD0 && b[i+1] <= 0xD7)) {
			i++
		}
		part(0, b[end:i])
	}
	return nil, scanned // cut off before its end: all that is there is the picture
}

// jpegOrientation reads the EXIF orientation tag (1 when absent).
func jpegOrientation(b []byte) int {
	i := 2
	for i+4 <= len(b) && b[i] == 0xFF {
		m := b[i+1]
		if m == 0xDA {
			break
		}
		n := int(binary.BigEndian.Uint16(b[i+2:]))
		end := i + 2 + n
		if n < 2 || end > len(b) {
			break
		}
		seg := b[i+4 : end]
		if m == 0xE1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			return tiffOrientation(seg[6:])
		}
		i = end
	}
	return 1
}

func tiffOrientation(t []byte) int {
	if len(t) < 8 {
		return 1
	}
	var bo binary.ByteOrder
	switch string(t[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 1
	}
	off := int(bo.Uint32(t[4:]))
	if off+2 > len(t) {
		return 1
	}
	count := int(bo.Uint16(t[off:]))
	for k := 0; k < count; k++ {
		e := off + 2 + k*12
		if e+12 > len(t) {
			return 1
		}
		if bo.Uint16(t[e:]) == 0x0112 {
			return int(bo.Uint16(t[e+8:]))
		}
	}
	return 1
}

// pngKeep are the chunks that are needed to show a PNG, moving ones included. The rest can hold anything.
var pngKeep = map[string]bool{"IHDR": true, "PLTE": true, "IDAT": true, "IEND": true, "tRNS": true, "gAMA": true, "cHRM": true, "sRGB": true,
	"iCCP": true, "cICP": true, "mDCV": true, "cLLI": true, "mDCv": true, "cLLi": true, "sBIT": true, "bKGD": true, "hIST": true, "pHYs": true, "sPLT": true,
	"acTL": true, "fcTL": true, "fdAT": true}

// stripPNG drops text, EXIF, timestamps, unknown chunks and whatever follows the end of the picture.
// stripPNG returns the stripped file, or the original bytes when its structure can't be parsed
// (Process never stores those: see stripPNGOK).
func stripPNG(b []byte) []byte {
	if out, ok := stripPNGOK(b); ok {
		return out
	}
	return b
}

func stripPNGOK(b []byte) ([]byte, bool) {
	const sig = 8
	if len(b) < sig {
		return b, false
	}
	out := make([]byte, 0, len(b))
	out = append(out, b[:sig]...)
	for i := sig; i+12 <= len(b); {
		n := int(binary.BigEndian.Uint32(b[i:]))
		end := i + 12 + n
		if n < 0 || end > len(b) {
			return b, false
		}
		typ := string(b[i+4 : i+8])
		if pngKeep[typ] {
			out = append(out, b[i:end]...)
		}
		if typ == "IEND" {
			return out, true
		}
		i = end
	}
	return b, false
}

// webpKeep are the chunks that are needed to show a WebP, moving ones included.
var webpKeep = map[string]bool{"VP8X": true, "VP8 ": true, "VP8L": true, "ALPH": true, "ANIM": true, "ANMF": true, "ICCP": true}

// stripWebP drops EXIF, XMP and unknown chunks, clears the flags for them, and drops whatever follows the picture.
// stripWebP returns the stripped file, or the original bytes when its structure can't be parsed
// (Process never stores those: see stripWebPOK).
func stripWebP(b []byte) []byte {
	if out, ok := stripWebPOK(b); ok {
		return out
	}
	return b
}

func stripWebPOK(b []byte) ([]byte, bool) {
	if len(b) < 20 {
		return b, false
	}
	if size := int(binary.LittleEndian.Uint32(b[4:])) + 8; size >= 20 && size < len(b) {
		b = b[:size] // the file says where it ends
	}
	out := make([]byte, 12, len(b))
	copy(out, b[:12])
	i := 12
	for i+8 <= len(b) {
		n := int(binary.LittleEndian.Uint32(b[i+4:]))
		end := i + 8 + n + n%2
		if end > len(b) {
			if i+8+n == len(b) { // missing pad byte on the last chunk
				end = len(b)
			} else {
				return b, false
			}
		}
		typ := string(b[i : i+4])
		at := len(out)
		if webpKeep[typ] {
			out = append(out, b[i:end]...)
		}
		if typ == "VP8X" && n > 0 {
			out[at+8] &^= 0x08 | 0x04 // EXIF and XMP flags
		}
		i = end
		if at == 12 && typ != "VP8X" {
			break // a simple WebP is one chunk
		}
	}
	binary.LittleEndian.PutUint32(out[4:], uint32(len(out)-8))
	return out, true
}

// Container recognises formats Go can't decode but the AI service can turn
// into JPEG/PNG: iPhone photos (HEIC/HEIF) and AVIF.
func Container(b []byte) string {
	if len(b) < 12 || string(b[4:8]) != "ftyp" {
		return ""
	}
	switch string(b[8:12]) {
	case "heic", "heix", "hevc", "hevx", "heim", "heis", "mif1", "msf1":
		return "heic"
	case "avif", "avis":
		return "avif"
	}
	return ""
}

// MetadataFound lists the kinds of private data a file carries, by name only
// (gps, camera, date, software, xmp, iptc, comment, text, extra), so the uploader can
// be told what was removed. Values are never read out.
func MetadataFound(b []byte) []string {
	found := map[string]bool{}
	kind, _ := Sniff(b)
	switch kind {
	case "jpeg":
		rest := jpegKinds(b, found)
		for n := 0; len(rest) > 0 && n < 16; n++ { // the pictures behind the first one
			i := bytes.Index(rest, []byte{0xFF, 0xD8, 0xFF})
			if i > 0 && bytes.Contains(rest[:i], []byte("ftyp")) || i < 0 && bytes.Contains(rest, []byte("ftyp")) {
				found["extra"] = true // the clip of a moving photo
			}
			if i < 0 {
				break
			}
			found["extra"] = true
			next := jpegKinds(rest[i:], found)
			if next == nil {
				next = rest[i+3:]
			}
			rest = next
		}
	case "png":
		for i := 8; i+12 <= len(b); {
			n := int(binary.BigEndian.Uint32(b[i:]))
			end := i + 12 + n
			if end > len(b) || n < 0 {
				break
			}
			switch typ := string(b[i+4 : i+8]); typ {
			case "eXIf":
				tiffKinds(b[i+8:i+8+n], found)
			case "tEXt", "zTXt", "iTXt":
				if bytes.HasPrefix(b[i+8:i+8+n], []byte("XML:com.adobe.xmp")) {
					found["xmp"] = true
				} else {
					found["text"] = true
				}
			case "tIME":
				found["date"] = true
			}
			i = end
		}
	case "webp":
		for i := 12; i+8 <= len(b); {
			n := int(binary.LittleEndian.Uint32(b[i+4:]))
			end := i + 8 + n + n%2
			if i+8+n > len(b) {
				break
			}
			switch string(b[i : i+4]) {
			case "EXIF":
				data := b[i+8 : i+8+n]
				tiffKinds(bytes.TrimPrefix(data, []byte("Exif\x00\x00")), found)
			case "XMP ":
				found["xmp"] = true
			}
			i = end
		}
	}
	var out []string
	for _, k := range kinds {
		if found[k] {
			out = append(out, k)
		}
	}
	return out
}

// kinds is every kind of data that is reported, in the order it is shown.
var kinds = []string{"gps", "camera", "date", "software", "xmp", "iptc", "comment", "text", "extra"}

// JoinKinds adds found to a list as it is stored with a picture ("gps,camera").
func JoinKinds(stored string, found []string) string {
	have := strings.Split(stored, ",")
	var out []string
	for _, k := range kinds {
		if slices.Contains(have, k) || slices.Contains(found, k) {
			out = append(out, k)
		}
	}
	return strings.Join(out, ",")
}

// Clean takes out of a stored picture what Process takes out of a new one. The kind of file and its size in pixels stay;
// the pixels are only saved again when the structure of the file can't be followed.
func Clean(data []byte) ([]byte, error) {
	kind, _ := Sniff(data)
	switch kind {
	case "jpeg":
		if out, ok := stripJPEGOK(data); ok {
			return out, nil
		}
	case "png":
		if out, ok := stripPNGOK(data); ok {
			return out, nil
		}
	case "webp":
		if out, ok := stripWebPOK(data); ok {
			return out, nil
		}
		return nil, ErrUnsupported // Go can't write WebP
	default:
		return nil, ErrUnsupported
	}
	var out []byte
	err := Decode(data, 0, func(img image.Image) (err error) {
		out, err = reencode(img, kind, data)
		return err
	})
	return out, err
}

// jpegKinds looks through one JPEG and returns what follows it (nil when its end can't be found).
func jpegKinds(b []byte, found map[string]bool) (rest []byte) {
	rest, _ = walkJPEG(b, func(m byte, part []byte) {
		if len(part) < 4 {
			return
		}
		switch seg := part[4:]; {
		case m == 0xE1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")):
			tiffKinds(seg[6:], found)
		case m == 0xE1 && bytes.HasPrefix(seg, []byte("http://ns.adobe.com/xap/")):
			found["xmp"] = true
		case m == 0xED:
			found["iptc"] = true
		case m == 0xFE:
			found["comment"] = true
		}
	})
	return rest
}

// tiffKinds looks at IFD0 (and the Exif sub-IFD for the capture date).
func tiffKinds(t []byte, found map[string]bool) {
	if len(t) < 8 {
		return
	}
	var bo binary.ByteOrder = binary.LittleEndian
	if string(t[:2]) == "MM" {
		bo = binary.BigEndian
	} else if string(t[:2]) != "II" {
		return
	}
	walk := func(off int, sub bool) int {
		exifIFD := 0
		if off+2 > len(t) {
			return 0
		}
		count := int(bo.Uint16(t[off:]))
		for k := 0; k < count; k++ {
			e := off + 2 + k*12
			if e+12 > len(t) {
				break
			}
			switch tag := bo.Uint16(t[e:]); tag {
			case 0x8825:
				found["gps"] = true
			case 0x010F, 0x0110, 0xA431, 0xA434: // make, model, body & lens serials
				found["camera"] = true
			case 0x0132, 0x9003, 0x9004:
				found["date"] = true
			case 0x0131:
				found["software"] = true
			case 0x8769:
				if !sub {
					exifIFD = int(bo.Uint32(t[e+8:]))
				}
			}
		}
		return exifIFD
	}
	if sub := walk(int(bo.Uint32(t[4:])), false); sub > 0 {
		walk(sub, true)
	}
}
