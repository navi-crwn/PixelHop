// Package imaging inspects uploads, strips private metadata (GPS, camera
// serials) and makes thumbnails, using only Go's standard image packages.
package imaging

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
)

var ErrUnsupported = errors.New("unsupported image type: use JPG, PNG, GIF, WebP or BMP")

type Format struct {
	Mime string
	Ext  string
}

var formats = map[string]Format{
	"jpeg": {"image/jpeg", "jpg"},
	"png":  {"image/png", "png"},
	"gif":  {"image/gif", "gif"},
	"webp": {"image/webp", "webp"},
	"bmp":  {"image/bmp", "bmp"},
}

// Sniff identifies the image by its first bytes, never by the file name or
// the Content-Type the client claims.
func Sniff(b []byte) (string, bool) {
	switch {
	case bytes.HasPrefix(b, []byte{0xFF, 0xD8, 0xFF}):
		return "jpeg", true
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		return "png", true
	case bytes.HasPrefix(b, []byte("GIF87a")), bytes.HasPrefix(b, []byte("GIF89a")):
		return "gif", true
	case len(b) >= 12 && string(b[0:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "webp", true
	case bytes.HasPrefix(b, []byte("BM")):
		return "bmp", true
	}
	return "", false
}

// Processed is an upload that is ready to store.
type Processed struct {
	Format   Format
	Data     []byte // the original, with private metadata removed
	Width    int
	Height   int
	Thumb    []byte
	ThumbExt string
	Color    string // average color as #rrggbb
}

const ThumbSize = 480

// Process validates data, strips its metadata and renders a thumbnail.
func Process(data []byte, maxPixels int64) (*Processed, error) {
	kind, ok := Sniff(data)
	if !ok {
		return nil, ErrUnsupported
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("this file looks damaged: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, errors.New("image has no pixels")
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxPixels {
		return nil, tooLarge(cfg, maxPixels/1_000_000)
	}
	side := 1
	if kind == "jpeg" {
		side = jpegOrientation(data)
	}
	need := needs(kind, data, cfg, side > 1 && side <= 8)
	if mp := tooMuch(need, cfg, maxPixels); mp > 0 {
		return nil, tooLarge(cfg, mp)
	}

	p := &Processed{Format: formats[kind], Width: cfg.Width, Height: cfg.Height}

	done, err := room.Take(context.Background(), need)
	if err != nil {
		return nil, err
	}
	defer done()

	var img image.Image
	if kind == "gif" {
		// First frame only; animated GIFs are stored untouched.
		img, err = gif.Decode(bytes.NewReader(data))
	} else {
		img, _, err = image.Decode(bytes.NewReader(data))
	}
	if err != nil {
		return nil, fmt.Errorf("this file looks damaged: %w", err)
	}

	switch kind {
	case "jpeg":
		if side > 1 && side <= 8 {
			// Stripping EXIF would lose the rotation flag, so bake the rotation
			// into the pixels instead.
			img = orient(img, side)
			if p.Data, err = reencode(img, "jpeg", data); err != nil {
				return nil, err
			}
			p.Width, p.Height = img.Bounds().Dx(), img.Bounds().Dy()
		} else if out, ok := stripJPEGOK(data); ok {
			p.Data = out
		} else if p.Data, err = reencode(img, "jpeg", data); err != nil {
			return nil, err
		}
	case "png":
		if out, ok := stripPNGOK(data); ok {
			p.Data = out
		} else if p.Data, err = reencode(img, "png", data); err != nil {
			return nil, err
		}
	case "webp":
		if out, ok := stripWebPOK(data); ok {
			p.Data = out
		} else if p.Data, err = reencode(img, "png", data); err != nil {
			return nil, err
		} else {
			p.Format = formats["png"] // Go can't write WebP: keep the pixels as lossless PNG
		}
	case "bmp":
		// BMP is bulky and carries no metadata; store it as lossless PNG.
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			return nil, err
		}
		p.Data, p.Format = buf.Bytes(), formats["png"]
	default:
		p.Data = data
	}

	thumb := Fit(img, ThumbSize)
	p.Color = average(thumb)
	var buf bytes.Buffer
	if opaque(thumb) {
		err = jpeg.Encode(&buf, thumb, &jpeg.Options{Quality: 80})
		p.ThumbExt = "jpg"
	} else {
		err = (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, thumb)
		p.ThumbExt = "png"
	}
	if err != nil {
		return nil, err
	}
	p.Thumb = buf.Bytes()
	return p, nil
}

// reencode writes the decoded pixels into a fresh file, which carries no metadata at all, only the colour profile of the
// original. Besides photos that were turned it is the fallback when a file's structure can't be parsed for stripping:
// storing the original would publish its GPS and camera data (fail closed).
func reencode(img image.Image, kind string, original []byte) ([]byte, error) {
	var buf bytes.Buffer
	if kind != "jpeg" {
		err := png.Encode(&buf, img)
		return buf.Bytes(), err
	}
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 92}); err != nil {
		return nil, err
	}
	if _, inks := img.(*image.CMYK); inks { // now red, green and blue: the profile for inks does not fit
		return buf.Bytes(), nil
	}
	return withProfile(buf.Bytes(), original), nil
}

func tooLarge(cfg image.Config, megapixels int64) error {
	return fmt.Errorf("image is too large (%d×%d); the limit is %d megapixels", cfg.Width, cfg.Height, megapixels)
}

// Decode reads a stored picture for making another size of it, with extra bytes for the result. work does everything that
// needs the pixels; the memory is given back when it returns.
func Decode(data []byte, extra int64, work func(image.Image) error) error {
	kind, ok := Sniff(data)
	if !ok {
		return ErrUnsupported
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return err
	}
	need := decodeBytes(kind, data, cfg)
	if mp := tooMuch(need, cfg, 0); mp > 0 {
		return tooLarge(cfg, mp)
	}
	need += extra
	done, err := room.Take(context.Background(), need)
	if err != nil {
		return err
	}
	defer done()
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return err
	}
	return work(img)
}

// Fit scales img down to fit in a size×size box (never up).
func Fit(img image.Image, size int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= size && h <= size {
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Src)
		return dst
	}
	if w >= h {
		h = max(1, h*size/w)
		w = size
	} else {
		w = max(1, w*size/h)
		h = size
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	Resize(dst, img, b)
	return dst
}

func opaque(img image.Image) bool {
	if o, ok := img.(interface{ Opaque() bool }); ok {
		return o.Opaque()
	}
	return false
}

func average(img image.Image) string {
	b := img.Bounds()
	var r, g, bl, n uint64
	step := max(1, b.Dx()/32)
	for y := b.Min.Y; y < b.Max.Y; y += step {
		for x := b.Min.X; x < b.Max.X; x += step {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			if c.A < 16 {
				continue
			}
			r, g, bl, n = r+uint64(c.R), g+uint64(c.G), bl+uint64(c.B), n+1
		}
	}
	if n == 0 {
		return "#808080"
	}
	return fmt.Sprintf("#%02x%02x%02x", r/n, g/n, bl/n)
}

// orient applies an EXIF orientation (2..8) to img. Photos stay in the colour planes they were decoded to: that takes a
// quarter of the memory of RGBA, and saving them again changes less.
func orient(img image.Image, o int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	to := image.Rect(0, 0, w, h)
	if o >= 5 {
		to = image.Rect(0, 0, h, w)
	}
	switch m := img.(type) {
	case *image.YCbCr:
		ratio, ok := m.SubsampleRatio, true
		if o >= 5 {
			ratio, ok = map[image.YCbCrSubsampleRatio]image.YCbCrSubsampleRatio{
				image.YCbCrSubsampleRatio444: image.YCbCrSubsampleRatio444, image.YCbCrSubsampleRatio420: image.YCbCrSubsampleRatio420,
				image.YCbCrSubsampleRatio422: image.YCbCrSubsampleRatio440, image.YCbCrSubsampleRatio440: image.YCbCrSubsampleRatio422,
			}[ratio]
		}
		if ok && b.Min == (image.Point{}) {
			dst := image.NewYCbCr(to, ratio)
			turn(dst.Y, dst.YStride, m.Y, m.YStride, w, h, 1, o)
			cw, ch := chroma(m.SubsampleRatio, w, h)
			turn(dst.Cb, dst.CStride, m.Cb, m.CStride, cw, ch, 1, o)
			turn(dst.Cr, dst.CStride, m.Cr, m.CStride, cw, ch, 1, o)
			return dst
		}
	case *image.Gray:
		dst := image.NewGray(to)
		turn(dst.Pix, dst.Stride, m.Pix, m.Stride, w, h, 1, o)
		return dst
	case *image.CMYK:
		dst := image.NewCMYK(to)
		turn(dst.Pix, dst.Stride, m.Pix, m.Stride, w, h, 4, o)
		return dst
	}
	src, ok := img.(*image.RGBA)
	if !ok {
		src = image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(src, src.Bounds(), img, b.Min, draw.Src)
	}
	dst := image.NewRGBA(to)
	turn(dst.Pix, dst.Stride, src.Pix, src.Stride, w, h, 4, o)
	return dst
}

// chroma is the size of the colour planes of a w×h picture.
func chroma(r image.YCbCrSubsampleRatio, w, h int) (cw, ch int) {
	switch r {
	case image.YCbCrSubsampleRatio422:
		return (w + 1) / 2, h
	case image.YCbCrSubsampleRatio420:
		return (w + 1) / 2, (h + 1) / 2
	case image.YCbCrSubsampleRatio440:
		return w, (h + 1) / 2
	case image.YCbCrSubsampleRatio411:
		return (w + 3) / 4, h
	case image.YCbCrSubsampleRatio410:
		return (w + 3) / 4, (h + 1) / 2
	}
	return w, h
}

// turn copies a plane of w×h pixels of size bytes each, turned as the EXIF orientation says.
func turn(dst []byte, dstStride int, src []byte, srcStride, w, h, size, o int) {
	// Where pixel (0,0) goes, and how far one step to the right and one step down move the target.
	start, right, down := 0, size, dstStride
	switch o {
	case 2:
		start, right, down = (w-1)*size, -size, dstStride
	case 3:
		start, right, down = (h-1)*dstStride+(w-1)*size, -size, -dstStride
	case 4:
		start, right, down = (h-1)*dstStride, size, -dstStride
	case 5:
		start, right, down = 0, dstStride, size
	case 6:
		start, right, down = (h-1)*size, dstStride, -size
	case 7:
		start, right, down = (w-1)*dstStride+(h-1)*size, -dstStride, -size
	case 8:
		start, right, down = (w-1)*dstStride, -dstStride, size
	}
	const block = 64 // in squares, so that both sides stay in the processor's cache
	for y0 := 0; y0 < h; y0 += block {
		for x0 := 0; x0 < w; x0 += block {
			for y := y0; y < min(y0+block, h); y++ {
				s, d := y*srcStride+x0*size, start+y*down+x0*right
				for x := x0; x < min(x0+block, w); x++ {
					if size == 1 {
						dst[d] = src[s]
					} else {
						copy(dst[d:d+size], src[s:s+size])
					}
					s, d = s+size, d+right
				}
			}
		}
	}
}

// Avatar turns any supported image into a square JPEG profile photo of
// size×size, centred. Re-encoding drops every bit of metadata.
func Avatar(data []byte, maxPixels int64, size int) ([]byte, error) {
	kind, ok := Sniff(data)
	if !ok {
		return nil, ErrUnsupported
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("this file looks damaged: %w", err)
	}
	o := 1
	if kind == "jpeg" {
		o = jpegOrientation(data)
	}
	need := needs(kind, data, cfg, o > 1 && o <= 8)
	if int64(cfg.Width)*int64(cfg.Height) > maxPixels || need > Memory {
		return nil, errors.New("that image is too large for a profile photo")
	}
	done, err := room.Take(context.Background(), need)
	if err != nil {
		return nil, err
	}
	defer done()
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("this file looks damaged: %w", err)
	}
	if o > 1 && o <= 8 {
		img = orient(img, o)
	}
	b := img.Bounds()
	side := min(b.Dx(), b.Dy())
	x0, y0 := b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2
	small := image.NewRGBA(image.Rect(0, 0, size, size))
	Resize(small, img, image.Rect(x0, y0, x0+side, y0+side))
	dst := image.NewRGBA(small.Rect)
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src) // transparent PNGs get a white background
	draw.Draw(dst, dst.Bounds(), small, image.Point{}, draw.Over)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 88}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
