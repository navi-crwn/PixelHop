// Package video takes hidden data out of a video file on a server that has no ffmpeg: the location, the camera, dates and
// whatever else is not needed to play it. It works in the file itself. What goes is overwritten with zeros and marked as
// free space, so nothing moves, and picture and sound stay as they are, byte for byte.
package video

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"slices"
)

// File is an open file that may be changed.
type File interface {
	io.ReaderAt
	io.WriterAt
	Truncate(size int64) error
}

type Info struct {
	Width, Height int      // as it is shown, 0 when the file does not say
	Found         []string // what was removed: gps, camera, date, software
	Changed       bool     // more was removed than the name of the program that wrote the file
}

// ErrFormat is for a file whose structure can't be followed. Nobody knows what it carries then.
var ErrFormat = errors.New("this is not a video whose structure we know")

// Clean cleans an MP4, MOV or 3GP, or a WebM or MKV.
func Clean(f File, size int64) (Info, error) {
	c := &cleaner{File: f, size: size, left: 2 * size, found: map[string]bool{}}
	head := make([]byte, 4)
	if _, err := f.ReadAt(head, 0); err != nil {
		return Info{}, ErrFormat
	}
	do := c.mp4
	if bytes.Equal(head, []byte{0x1A, 0x45, 0xDF, 0xA3}) {
		do = c.mkv
	}
	if err := do(); err != nil {
		return Info{}, err
	}
	for _, k := range []string{"gps", "camera", "date", "software"} {
		if c.found[k] {
			c.info.Found = append(c.info.Found, k)
		}
	}
	return c.info, nil
}

type cleaner struct {
	File
	size  int64
	left  int64 // bytes that may still be overwritten: a file made to keep us busy must end
	reads int
	found map[string]bool
	info  Info
	gone  []uint64 // tracks that were taken out (WebM and MKV: their numbers)
}

func (c *cleaner) bytes(at int64, n int) ([]byte, error) {
	b := make([]byte, n)
	if c.reads++; c.reads > 10_000_000 || at < 0 || at+int64(n) > c.size {
		return nil, ErrFormat
	}
	_, err := c.ReadAt(b, at)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return b, err
}

func (c *cleaner) u32(at int64) (int64, error) {
	b, err := c.bytes(at, 4)
	if err != nil {
		return 0, err
	}
	return int64(binary.BigEndian.Uint32(b)), nil
}

// wipe overwrites a part with zeros and says whether there was anything else.
func (c *cleaner) wipe(at, end int64) (had bool, err error) {
	if end = min(end, c.size); at < 0 || at >= end {
		return false, nil
	}
	if c.left -= end - at; c.left < 0 {
		return false, ErrFormat
	}
	zero := make([]byte, min(end-at, 64<<10))
	for at < end {
		b, err := c.bytes(at, int(min(end-at, int64(len(zero)))))
		if err != nil {
			return had, err
		}
		if !bytes.Equal(b, zero[:len(b)]) {
			had = true
			if _, err := c.WriteAt(zero[:len(b)], at); err != nil {
				return had, err
			}
		}
		at += int64(len(b))
	}
	return had, nil
}

var words = []struct {
	kind string
	in   []string
}{
	{"gps", []string{"\xa9xyz", "loci", "location", "gps", "gpmd", "camm"}},
	{"camera", []string{"\xa9mak", "\xa9mod", "make", "model", "manu", "modl", "camera"}},
	{"date", []string{"\xa9day", "creat", "date"}},
	{"software", []string{"\xa9swr", "\xa9too", "software", "encoder"}},
}

// remove looks what a part says and wipes it.
func (c *cleaner) remove(at, end int64) error {
	b, err := c.bytes(at, int(max(0, min(end-at, 1<<20))))
	if err != nil {
		return err
	}
	for i, x := range b {
		if x >= 'A' && x <= 'Z' {
			b[i] = x + 'a' - 'A'
		}
	}
	program, other := false, false
	for _, w := range words {
		if slices.ContainsFunc(w.in, func(s string) bool { return bytes.Contains(b, []byte(s)) }) {
			c.found[w.kind] = true
			if w.kind == "software" {
				program = true
			} else {
				other = true
			}
		}
	}
	had, err := c.wipe(at, end)
	if had && (other || !program) {
		c.info.Changed = true
	}
	return err
}

// cut ends the file here: some phones put data of their own behind the video.
func (c *cleaner) cut(at int64) error {
	if err := c.remove(at, c.size); err != nil {
		return err
	}
	c.size, c.info.Changed = at, true
	return c.Truncate(at)
}

// ---- MP4, MOV and 3GP ----

type box struct {
	kind          string
	at, body, end int64
}

var errCut = errors.New("a box goes on behind the end")

func (c *cleaner) box(at, end int64) (box, error) {
	if end-at < 8 {
		return box{}, errCut
	}
	h, err := c.bytes(at, 8)
	if err != nil {
		return box{}, err
	}
	b := box{string(h[4:]), at, at + 8, end}
	switch n := int64(binary.BigEndian.Uint32(h)); n {
	case 0: // up to the end
	case 1:
		b.body += 8
		if h, err = c.bytes(at+8, 8); err != nil {
			return b, errCut
		}
		long := binary.BigEndian.Uint64(h)
		if long < 16 || long > uint64(end-at) {
			return b, errCut
		}
		b.end = at + int64(long)
	default:
		if n < 8 || n > end-at {
			return b, errCut
		}
		b.end = at + n
	}
	return b, nil
}

// blank turns a box into free space.
func (c *cleaner) blank(b box) error {
	if err := c.remove(b.body, b.end); err != nil {
		return err
	}
	_, err := c.WriteAt([]byte("free"), b.at+4)
	return err
}

type actions map[string]func(box) error

func keep(box) error { return nil }

// inside goes through the boxes in b. What is not in do goes, or stays when others says so.
func (c *cleaner) inside(b box, do actions, others func(box) error) error {
	for at := b.body; at < b.end; {
		if b.end-at < 8 { // QuickTime ends some lists with a zero
			_, err := c.wipe(at, b.end)
			return err
		}
		in, err := c.box(at, b.end)
		if err != nil {
			return ErrFormat
		}
		f := do[in.kind]
		if f == nil {
			f = others
		}
		if err := f(in); err != nil {
			return err
		}
		at = in.end
	}
	return nil
}

func (c *cleaner) child(b box, path ...string) (box, error) {
	for _, kind := range path {
		var got box
		err := c.inside(b, actions{kind: func(in box) error {
			if got.kind == "" {
				got = in
			}
			return nil
		}}, keep)
		if err != nil || got.kind == "" {
			return box{}, ErrFormat
		}
		b = got
	}
	return b, nil
}

func (c *cleaner) mp4() error {
	index, media := false, false
	for at := int64(0); at < c.size; {
		b, err := c.box(at, c.size)
		if err != nil {
			switch {
			case !errors.Is(err, errCut):
				return err
			case index && b.kind == "mdat": // the recording was cut off; what there is may still play
				return nil
			case index && media:
				return c.cut(at)
			}
			return ErrFormat
		}
		switch b.kind {
		case "ftyp", "styp", "sidx", "ssix", "mfra", "pdin", "wide":
		case "mdat":
			media = true
		case "moov":
			index = true
			err = c.inside(b, actions{"mvhd": c.dates, "trak": c.trak, "mvex": keep, "iods": keep, "cmov": refuse}, c.blank)
		case "moof":
			if media = true; len(c.gone) > 0 {
				return ErrFormat // the parts of the track that is gone are spread over the file
			}
			rest := actions{"meta": c.blank, "udta": c.blank}
			err = c.inside(b, actions{"meta": c.blank, "udta": c.blank, "uuid": c.blank,
				"traf": func(b box) error { return c.inside(b, rest, keep) }}, keep)
		default:
			err = c.blank(b)
		}
		if err != nil {
			return err
		}
		at = b.end
	}
	if !index {
		return ErrFormat
	}
	return nil
}

func refuse(box) error { return ErrFormat }

// dates sets the times in mvhd, tkhd and mdhd to zero, which means "not known".
func (c *cleaner) dates(b box) error {
	v, err := c.bytes(b.body, 1)
	if err != nil {
		return err
	}
	n := int64(8)
	if v[0] == 1 {
		n = 16
	}
	if b.end-b.body < 4+n {
		return ErrFormat
	}
	had, err := c.wipe(b.body+4, b.body+4+n)
	if had {
		c.found["date"], c.info.Changed = true, true
	}
	return err
}

func (c *cleaner) trak(b box) error {
	hdlr, err := c.child(b, "mdia", "hdlr")
	if err != nil || hdlr.end-hdlr.body < 24 {
		return ErrFormat
	}
	kind, err := c.bytes(hdlr.body+8, 4)
	if err != nil {
		return err
	}
	picture := string(kind) == "vide"
	if !picture && string(kind) != "soun" { // positions along the way, time codes: gone with everything they say
		c.gone = append(c.gone, 0)
		stbl, err := c.child(b, "mdia", "minf", "stbl")
		if err != nil {
			return err
		}
		if err := c.samples(stbl); err != nil {
			return err
		}
		return c.blank(b)
	}
	return c.inside(b, actions{
		"tkhd": func(b box) error {
			if picture && c.info.Width == 0 {
				if err := c.dimensions(b); err != nil {
					return err
				}
			}
			return c.dates(b)
		},
		"edts": keep, "tapt": keep, "clip": keep, "matt": keep,
		"mdia": func(b box) error {
			return c.inside(b, actions{
				"mdhd": c.dates, "elng": keep,
				"hdlr": func(b box) error { _, err := c.wipe(b.body+24, b.end); return err }, // a name, often of the camera
				"minf": func(b box) error {
					return c.inside(b, actions{"meta": c.blank, "udta": c.blank, "uuid": c.blank}, keep)
				},
			}, c.blank)
		},
	}, c.blank)
}

// dimensions reads the size from a track header: a matrix (whether it is turned), then width and height, 16.16.
func (c *cleaner) dimensions(b box) error {
	if b.end-b.body < 80 {
		return ErrFormat
	}
	m, err := c.bytes(b.end-44, 44)
	if err != nil {
		return err
	}
	w, h := int(binary.BigEndian.Uint16(m[36:])), int(binary.BigEndian.Uint16(m[40:]))
	if binary.BigEndian.Uint32(m) == 0 && binary.BigEndian.Uint32(m[4:]) != 0 {
		w, h = h, w
	}
	c.info.Width, c.info.Height = w, h
	return nil
}

// samples wipes what a track says, wherever in the file it is.
func (c *cleaner) samples(stbl box) error {
	sizes, err := c.child(stbl, "stsz")
	if err != nil {
		return err
	}
	runs, err := c.child(stbl, "stsc")
	if err != nil {
		return err
	}
	places, wide := box{}, int64(4)
	if places, err = c.child(stbl, "stco"); err != nil {
		if places, err = c.child(stbl, "co64"); err != nil {
			return err
		}
		wide = 8
	}
	var n [5]int64 // the same size for all, number of sizes, of runs, of places
	for i, at := range []int64{sizes.body + 4, sizes.body + 8, runs.body + 4, places.body + 4} {
		if n[i], err = c.u32(at); err != nil {
			return err
		}
	}
	same, count, nruns, nplaces := n[0], n[1], n[2], n[3]
	if places.body+8+nplaces*wide > places.end || runs.body+8+nruns*12 > runs.end || same == 0 && sizes.body+12+count*4 > sizes.end {
		return ErrFormat
	}
	sample, run, per := int64(0), int64(0), int64(0)
	for i := int64(0); i < nplaces && sample < count; i++ {
		for ; run < nruns; run++ {
			first, err := c.u32(runs.body + 8 + run*12)
			if err != nil {
				return err
			}
			if first > i+1 {
				break
			}
			if per, err = c.u32(runs.body + 8 + run*12 + 4); err != nil {
				return err
			}
		}
		at, err := c.u32(places.body + 8 + i*wide)
		if err != nil {
			return err
		}
		if wide == 8 {
			low, err := c.u32(places.body + 8 + i*wide + 4)
			if err != nil {
				return err
			}
			if at = at<<32 | low; at < 0 {
				return ErrFormat
			}
		}
		k := min(per, count-sample)
		long := k * same
		if same == 0 {
			for j := range k {
				n, err := c.u32(sizes.body + 12 + (sample+j)*4)
				if err != nil {
					return err
				}
				long += n
			}
		}
		sample += k
		had, err := c.wipe(at, at+long)
		if err != nil {
			return err
		}
		c.info.Changed = c.info.Changed || had
	}
	return nil
}
