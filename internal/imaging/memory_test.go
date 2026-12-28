package imaging

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math/rand"
	"runtime"
	"testing"
	"testing/synctest"
	"time"

	xdraw "golang.org/x/image/draw"
)

// allocated says how much memory work asks for, garbage included.
func allocated(t *testing.T, work func() error) int64 {
	t.Helper()
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	if err := work(); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&b)
	return int64(b.TotalAlloc - a.TotalAlloc)
}

// A phone photo on its side took 413 MB, and a small 16-bit PNG 806 MB: more than two at once and the server was gone.
func TestBigPicturesStayWithinTheirMemory(t *testing.T) {
	photo := image.NewYCbCr(image.Rect(0, 0, 6000, 4000), image.YCbCrSubsampleRatio420)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, photo, nil); err != nil {
		t.Fatal(err)
	}
	got := allocated(t, func() error { _, err := Process(withExif(buf.Bytes(), 6), 80_000_000); return err })
	if got > 130<<20 { // decoded and turned: 36 MB each
		t.Errorf("a photo of 24 megapixels on its side: %d MB", got>>20)
	}
	deep := image.NewRGBA64(image.Rect(0, 0, 5000, 3950))
	buf.Reset()
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, deep); err != nil {
		t.Fatal(err)
	}
	deep = nil
	got = allocated(t, func() error { _, err := Process(buf.Bytes(), 80_000_000); return err })
	if got > 200<<20 { // 158 MB decoded
		t.Errorf("a 16-bit PNG of 20 megapixels: %d MB", got>>20)
	}
	got = allocated(t, func() error {
		return Decode(buf.Bytes(), 0, func(img image.Image) error {
			Resize(image.NewRGBA(image.Rect(0, 0, 4096, 3236)), img, img.Bounds())
			return nil
		})
	})
	if got > 260<<20 {
		t.Errorf("the same made 4096 pixels wide: %d MB", got>>20)
	}
}

// What is written in the header decides how much memory is set aside.
func TestDecodeBytes(t *testing.T) {
	jpg := func(sof byte, comps ...byte) []byte { // comps: id, sampling
		b := []byte{0xFF, 0xD8, 0xFF, sof, 0, byte(8 + 3*len(comps)/2), 8, 0, 100, 0, 100, byte(len(comps) / 2)}
		for i := 0; i < len(comps); i += 2 {
			b = append(b, comps[i], comps[i+1], 0)
		}
		return append(b, 0xFF, 0xDA, 0, 2)
	}
	cmyk := append([]byte{0xFF, 0xD8, 0xFF, 0xEE, 0, 14, 'A', 'd', 'o', 'b', 'e', 0, 100, 0, 0, 0, 0, 2}, jpg(0xC0, 1, 0x11, 2, 0x11, 3, 0x11, 4, 0x11)[2:]...)
	square := image.Config{Width: 100, Height: 100, ColorModel: color.YCbCrModel}
	for name, c := range map[string]struct {
		kind string
		data []byte
		cfg  image.Config
		want int64 // bytes for ten pixels
	}{
		"photo 4:2:0":             {"jpeg", jpg(0xC0, 1, 0x22, 2, 0x11, 3, 0x11), square, 15},
		"photo 4:4:4":             {"jpeg", jpg(0xC0, 1, 0x11, 2, 0x11, 3, 0x11), square, 30},
		"grey photo":              {"jpeg", jpg(0xC0, 1, 0x22), square, 10},
		"progressive 4:2:0":       {"jpeg", jpg(0xC2, 1, 0x22, 2, 0x11, 3, 0x11), square, 75},
		"progressive 4:4:4":       {"jpeg", jpg(0xC2, 1, 0x11, 2, 0x11, 3, 0x11), square, 150},
		"red, green and blue":     {"jpeg", jpg(0xC0, 'R', 0x11, 'G', 0x11, 'B', 0x11), square, 70},
		"four inks":               {"jpeg", cmyk, square, 80},
		"PNG":                     {"png", make([]byte, 40), image.Config{Width: 100, Height: 100, ColorModel: color.NRGBAModel}, 40},
		"16-bit PNG":              {"png", make([]byte, 40), image.Config{Width: 100, Height: 100, ColorModel: color.NRGBA64Model}, 80},
		"PNG with a palette":      {"png", make([]byte, 40), image.Config{Width: 100, Height: 100, ColorModel: color.Palette{}}, 10},
		"a header without a size": {"jpeg", []byte{0xFF, 0xD8, 0xFF, 0xDA, 0, 2}, square, 240},
	} {
		if got := decodeBytes(c.kind, c.data, c.cfg) / 1000; got != c.want {
			t.Errorf("%s: %d bytes for ten pixels, want %d", name, got, c.want)
		}
	}
	// 80 megapixels are fine as a photo, and too much as a file that needs more than PixelHop has.
	big := image.Config{Width: 10_000, Height: 8_000}
	if mp := tooMuch(needs("jpeg", jpg(0xC0, 1, 0x22, 2, 0x11, 3, 0x11), big, true), big, 80_000_000); mp != 0 {
		t.Errorf("a photo of 80 megapixels is refused: the limit would be %d", mp)
	}
	if mp := tooMuch(needs("jpeg", jpg(0xC2, 1, 0x11, 2, 0x11, 3, 0x11), big, false), big, 80_000_000); mp < 30 || mp > 40 {
		t.Errorf("a progressive photo of 80 megapixels at full colour: limit %d", mp)
	}
}

func TestBudgetFirstComeFirstServed(t *testing.T) {
	ctx := context.Background()
	b := NewBudget(100)
	first, _ := b.Take(ctx, 90)
	got := make(chan string, 3)
	enter := func(name string, n int64) {
		done, err := b.Take(ctx, n)
		if err != nil {
			t.Error(err)
			return
		}
		got <- name
		done()
	}
	waiting := func(n int) {
		for {
			b.mu.Lock()
			w := len(b.waiting)
			b.mu.Unlock()
			if w == n {
				return
			}
			time.Sleep(time.Millisecond)
		}
	}
	go enter("big", 500) // more than there is: alone
	waiting(1)
	go enter("small", 5) // would fit, but is not first
	waiting(2)
	gone, stop := context.WithCancel(ctx)
	left := make(chan error)
	go func() { _, err := b.Take(gone, 60); left <- err }()
	waiting(3)
	stop()
	if err := <-left; !errors.Is(err, context.Canceled) {
		t.Errorf("somebody who left: %v", err)
	}
	waiting(2)
	first()
	first() // giving back twice counts once
	if a, z := <-got, <-got; a != "big" || z != "small" {
		t.Errorf("order: %s, %s", a, z)
	}
	all, err := b.Take(ctx, 100)
	if err != nil || b.free != 0 {
		t.Fatalf("%v, %d bytes left", err, b.free)
	}
	all()
	if b.free != 100 {
		t.Errorf("%d bytes left of 100", b.free)
	}
}

// Nobody waits for ever: the answer is that the server is busy, and the place in line is given up.
func TestBudgetRunsOutOfPatience(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := NewBudget(100)
		done, _ := b.Take(t.Context(), 100)
		start := time.Now()
		if _, err := b.Take(t.Context(), 1); err != ErrBusy || time.Since(start) != Patience {
			t.Errorf("after %v: %v", time.Since(start), err)
		}
		done()
		if len(b.waiting) != 0 || b.free != 100 {
			t.Errorf("%d waiting, %d free", len(b.waiting), b.free)
		}
	})
}

// Turning in colour planes gives the picture that turning pixel by pixel gives.
func TestOrientKinds(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	fill := func(p []byte) {
		for i := range p {
			p[i] = byte(rnd.Intn(256))
		}
	}
	size := image.Rect(0, 0, 136, 70) // whole samples, so that the colour samples keep their pairs
	var all []image.Image
	for _, r := range []image.YCbCrSubsampleRatio{image.YCbCrSubsampleRatio444, image.YCbCrSubsampleRatio422, image.YCbCrSubsampleRatio420, image.YCbCrSubsampleRatio440, image.YCbCrSubsampleRatio411} {
		m := image.NewYCbCr(size, r)
		fill(m.Y)
		fill(m.Cb)
		fill(m.Cr)
		all = append(all, m)
	}
	g, c, rgba := image.NewGray(size), image.NewCMYK(size), image.NewRGBA(size)
	fill(g.Pix)
	fill(c.Pix)
	fill(rgba.Pix)
	for i := 3; i < len(rgba.Pix); i += 4 {
		rgba.Pix[i] = 255
	}
	all = append(all, g, c, rgba)
	for _, img := range all {
		for o := 1; o <= 8; o++ {
			out := orient(img, o)
			w, h := size.Dx(), size.Dy()
			if ow := out.Bounds().Dx(); o >= 5 && ow != h || o < 5 && ow != w {
				t.Fatalf("%T, orientation %d: %v", img, o, out.Bounds())
			}
			for y := 0; y < h; y++ {
				for x := 0; x < w; x++ {
					dx, dy := x, y
					switch o {
					case 2:
						dx = w - 1 - x
					case 3:
						dx, dy = w-1-x, h-1-y
					case 4:
						dy = h - 1 - y
					case 5:
						dx, dy = y, x
					case 6:
						dx, dy = h-1-y, x
					case 7:
						dx, dy = h-1-y, w-1-x
					case 8:
						dx, dy = y, w-1-x
					}
					if a, b := color.RGBAModel.Convert(img.At(x, y)), color.RGBAModel.Convert(out.At(dx, dy)); a != b {
						t.Fatalf("%T, orientation %d: (%d,%d) is %v at (%d,%d), want %v", img, o, x, y, b, dx, dy, a)
					}
				}
			}
		}
	}
}

// Resize draws what golang.org/x/image/draw draws, with transparency, for smaller, larger and cut-out pictures.
func TestResizeMatchesTheLibrary(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 301, 217))
	for y := range 217 {
		for x := range 301 {
			src.SetNRGBA(x, y, color.NRGBA{uint8(x), uint8(y * 3), uint8((x / 9) * 40), uint8(255 - x*y%200)})
		}
	}
	for _, c := range []struct {
		w, h int
		sr   image.Rectangle
	}{{100, 72, src.Rect}, {33, 200, src.Rect}, {400, 300, src.Rect}, {64, 64, image.Rect(20, 11, 220, 211)}, {1, 1, src.Rect}, {301, 217, src.Rect}} {
		got, want := image.NewRGBA(image.Rect(0, 0, c.w, c.h)), image.NewRGBA(image.Rect(0, 0, c.w, c.h))
		Resize(got, src, c.sr)
		xdraw.CatmullRom.Scale(want, want.Rect, src, c.sr, draw.Src, nil)
		for i := range got.Pix {
			if d := int(got.Pix[i]) - int(want.Pix[i]); d < -2 || d > 2 {
				t.Errorf("%dx%d from %v: byte %d is %d, the library has %d", c.w, c.h, c.sr, i, got.Pix[i], want.Pix[i])
				break
			}
		}
	}
}

func appSegment(marker byte, body string) []byte {
	seg := []byte{0xFF, marker, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(body)+2))
	return append(seg, body...)
}
