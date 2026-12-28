package imaging

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"runtime"
	"slices"
	"sync"
	"time"
)

// Memory is what the pictures being worked on may take together, in bytes. A decoded picture is far bigger than its
// file: 80 megapixels are 120 MB as a photo and 640 MB as a 16-bit PNG, and a small file can hold either. So work is
// counted in bytes, not in pictures, and it waits its turn when there is no room. The service file gives PixelHop 1 GB;
// this leaves the rest for the files themselves, the converters and Go.
const Memory = 512 << 20

// Patience is how long somebody waits for memory before the answer is ErrBusy.
const Patience = 45 * time.Second

// ErrBusy is written for people, like the other errors of this package.
var ErrBusy = errors.New("The server is busy with other pictures right now. Please try again in a minute.")

// room hands out Memory. Nobody holds a part of it while waiting for the network.
var room = NewBudget(Memory)

// Reserve sets memory aside for a program that reads pictures or videos for us, such as ffmpeg.
func Reserve(ctx context.Context, n int64) (done func(), err error) { return room.Take(ctx, n) }

// Budget shares out a number of bytes, first come first served, so that a big piece of work is not passed for ever by
// small ones.
type Budget struct {
	Patience time.Duration // how long Take waits
	mu       sync.Mutex
	size     int64
	free     int64
	waiting  []*claim
}

type claim struct {
	n     int64
	ready chan struct{}
}

func NewBudget(size int64) *Budget { return &Budget{Patience: Patience, size: size, free: size} }

// Take waits for n bytes and returns the function that gives them back. Work that needs more than there is runs alone.
// After Patience, or when ctx ends, the answer is an error and nothing is held.
func (b *Budget) Take(ctx context.Context, n int64) (done func(), err error) {
	c := &claim{min(max(n, 1), b.size), make(chan struct{})}
	b.mu.Lock()
	b.waiting = append(b.waiting, c)
	b.next()
	b.mu.Unlock()
	late := time.NewTimer(b.Patience)
	defer late.Stop()
	select {
	case <-c.ready:
	case <-late.C:
		err = ErrBusy
	case <-ctx.Done():
		err = ctx.Err()
	}
	if err != nil {
		b.mu.Lock()
		defer b.mu.Unlock()
		if i := slices.Index(b.waiting, c); i >= 0 {
			b.waiting = slices.Delete(b.waiting, i, i+1)
		} else { // its turn came just now
			b.free += c.n
		}
		b.next()
		return nil, err
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			// Go frees memory when it gets to it. Something this big has to be gone before the next one comes in.
			if c.n >= 32<<20 {
				runtime.GC()
			}
			b.mu.Lock()
			defer b.mu.Unlock()
			b.free += c.n
			b.next()
		})
	}, nil
}

// next lets in whoever is first in line, as long as there is room.
func (b *Budget) next() {
	for len(b.waiting) > 0 && b.waiting[0].n <= b.free {
		b.free -= b.waiting[0].n
		close(b.waiting[0].ready)
		b.waiting = b.waiting[1:]
	}
}

// decodeBytes estimates the most memory decoding a picture takes, from its header alone.
func decodeBytes(kind string, data []byte, cfg image.Config) int64 {
	px := int64(cfg.Width) * int64(cfg.Height)
	switch kind {
	case "jpeg":
		return px * jpegBytesPer4Pixels(data) / 4
	case "png":
		per := int64(4)
		switch cfg.ColorModel {
		case color.RGBA64Model, color.NRGBA64Model:
			per = 8
		case color.Gray16Model:
			per = 2
		case color.GrayModel:
			per = 1
		default:
			if _, ok := cfg.ColorModel.(color.Palette); ok {
				per = 1
			}
		}
		if len(data) > 28 && data[28] == 1 { // interlaced: each pass is a picture of its own first
			per *= 2
		}
		return px * per
	case "gif":
		return px * 2
	case "webp":
		if len(data) > 20 && (string(data[12:16]) == "VP8L" || string(data[12:16]) == "VP8X" && data[20]&0x10 != 0) { // lossless, or with transparency
			return px * 8
		}
		return px * 2
	}
	return px * 4
}

// jpegBytesPer4Pixels reads the frame header: how finely the colours are sampled, and whether the file is progressive.
// A progressive picture is kept as coefficients of four bytes each until the last scan has been read.
func jpegBytesPer4Pixels(b []byte) int64 {
	const most = 4 * 24
	rgb := false
	for i := 2; i+4 <= len(b) && b[i] == 0xFF; {
		m := b[i+1]
		if m == 0xFF {
			i++
			continue
		}
		n := int(binary.BigEndian.Uint16(b[i+2:]))
		if m == 0xDA || n < 2 || i+2+n > len(b) {
			break
		}
		seg := b[i+4 : i+2+n]
		if m == 0xEE && len(seg) >= 12 && bytes.HasPrefix(seg, []byte("Adobe")) {
			rgb = seg[11] == 0
		}
		if m == 0xC0 || m == 0xC1 || m == 0xC2 {
			if len(seg) < 6 || len(seg) < 6+3*int(seg[5]) || seg[5] == 0 {
				break
			}
			comps := int(seg[5])
			var h, v, sum int64 = 1, 1, 0
			for c := range comps {
				ch, cv := int64(seg[7+3*c]>>4), int64(seg[7+3*c]&15)
				h, v, sum = max(h, ch), max(v, cv), sum+ch*cv
			}
			if comps == 1 {
				h, v, sum = 1, 1, 1 // one plane, whatever its factors say
			}
			samples := (4*sum + h*v - 1) / (h * v) // for four pixels
			per := samples
			if m == 0xC2 {
				per += 4 * samples
			}
			if comps == 3 && string([]byte{seg[6], seg[9], seg[12]}) == "RGB" {
				rgb = true
			}
			if comps == 4 || comps == 3 && rgb { // becomes four bytes a pixel at the end
				per = max(per, samples+16)
			}
			return per
		}
		i += 2 + n
	}
	return most
}

// needs is the memory for decoding data and, for a photo lying on its side, for turning it: old and new are held together.
func needs(kind string, data []byte, cfg image.Config, turned bool) int64 {
	n := decodeBytes(kind, data, cfg)
	if turned {
		n = max(n, 2*4*int64(cfg.Width)*int64(cfg.Height)*min(jpegBytesPer4Pixels(data), 16)/16)
	}
	return n
}

// tooMuch says how many megapixels of this kind of file fit when a picture of that size is more than PixelHop may
// take, and 0 when it fits. Somebody who raises the limit in megapixels gets the memory that goes with it.
func tooMuch(need int64, cfg image.Config, maxPixels int64) (megapixels int64) {
	most := mostBytes(maxPixels)
	if need <= most {
		return 0
	}
	per := max(1, need/max(1, int64(cfg.Width)*int64(cfg.Height)))
	return max(1, most/per/1_000_000)
}

func mostBytes(maxPixels int64) int64 { return max(int64(Memory), maxPixels/10*64) }

// GoLimit is what the program as a whole should stay under when pictures of maxPixels are taken: Go cleans up more often
// as it comes near. It fits under the MemoryMax=1G of the service file.
func GoLimit(maxPixels int64) int64 { return mostBytes(maxPixels) + 336<<20 }
