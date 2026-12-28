package imaging

import (
	"image"
	"image/draw"
	"math"
)

// Resize draws the part sr of src into dst, filling it, with the Catmull-Rom filter. It reads the source once from top to
// bottom and keeps only the few rows it needs, where golang.org/x/image/draw holds 32 bytes for every column of the
// result times every row of the source (1 GB for a picture of 80 megapixels made 4096 pixels wide).
func Resize(dst *image.RGBA, src image.Image, sr image.Rectangle) {
	dw, dh, sw, sh := dst.Rect.Dx(), dst.Rect.Dy(), sr.Dx(), sr.Dy()
	if dw == 0 || dh == 0 || sw == 0 || sh == 0 {
		return
	}
	cols, rows := weights(dw, sw), weights(dh, sh)

	// Source rows come in bands: drawing a band at a time uses the fast paths of image/draw for every kind of picture.
	band := image.NewRGBA(image.Rect(0, 0, sw, min(32, sh)))
	bandTop, bandEnd := 0, 0
	ring := map[int][]float32{} // source row -> the row made dw wide
	var spare [][]float32
	row := func(y int) []float32 {
		if r := ring[y]; r != nil {
			return r
		}
		for y >= bandEnd {
			bandTop, bandEnd = bandEnd, min(bandEnd+band.Rect.Dy(), sh)
			draw.Draw(band, image.Rect(0, 0, sw, bandEnd-bandTop), src, image.Pt(sr.Min.X, sr.Min.Y+bandTop), draw.Src)
		}
		var out []float32
		if n := len(spare); n > 0 {
			out, spare = spare[n-1], spare[:n-1]
		} else {
			out = make([]float32, dw*4)
		}
		pix := band.Pix[(y-bandTop)*band.Stride:]
		for x, c := range cols {
			var r, g, b, a float32
			p := pix[c.from*4 : (c.from+len(c.w))*4]
			for i, w := range c.w {
				r += w * float32(p[i*4])
				g += w * float32(p[i*4+1])
				b += w * float32(p[i*4+2])
				a += w * float32(p[i*4+3])
			}
			out[x*4], out[x*4+1], out[x*4+2], out[x*4+3] = r, g, b, a
		}
		ring[y] = out
		return out
	}
	sum := make([]float32, dw*4)
	for y, c := range rows {
		for k, r := range ring { // rows above this one are not needed again
			if k < c.from {
				spare = append(spare, r)
				delete(ring, k)
			}
		}
		clear(sum)
		for i, w := range c.w {
			for x, v := range row(c.from + i) {
				sum[x] += w * v
			}
		}
		out := dst.Pix[y*dst.Stride : y*dst.Stride+dw*4]
		for x := 0; x < len(out); x += 4 {
			a := clamp(sum[x+3], 255)
			out[x], out[x+1], out[x+2], out[x+3] = clamp(sum[x], a), clamp(sum[x+1], a), clamp(sum[x+2], a), a
		}
	}
}

// clamp rounds to a byte of at most top: a colour in image.RGBA is never more than its alpha.
func clamp(v float32, top uint8) uint8 {
	return uint8(min(max(v+0.5, 0), float32(top)))
}

// share is which source pixels make one pixel of the result, and how much each counts.
type share struct {
	from int
	w    []float32
}

func weights(dst, src int) []share {
	scale := float64(src) / float64(dst)
	stretch := max(scale, 1)
	out := make([]share, dst)
	for i := range out {
		mid := (float64(i)+0.5)*scale - 0.5
		from := max(0, int(math.Ceil(mid-2*stretch)))
		to := min(src-1, int(math.Floor(mid+2*stretch)))
		w := make([]float32, 0, to-from+1)
		total := 0.0
		for k := from; k <= to; k++ {
			v := catmullRom(math.Abs(float64(k)-mid) / stretch)
			total += v
			w = append(w, float32(v))
		}
		for k := range w {
			w[k] /= float32(total)
		}
		out[i] = share{from, w}
	}
	return out
}

func catmullRom(t float64) float64 {
	switch {
	case t < 1:
		return (1.5*t-2.5)*t*t + 1
	case t < 2:
		return ((-0.5*t+2.5)*t-4)*t + 2
	}
	return 0
}
