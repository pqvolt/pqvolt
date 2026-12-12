package iconpack

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"time"
)

// Render limits (Mac's calls; the ledger asks for a time/size cap per SVG).
const (
	// MinSize and MaxSize bound the PNG edge length; DefaultSize is what the apps use.
	MinSize     = 16
	MaxSize     = 512
	DefaultSize = 128
	// MaxRenderTime: one icon, SVG or bitmap. Checked inside the render loops.
	MaxRenderTime = 2 * time.Second
	// MaxImageSide, MaxImagePixels: a PNG/JPEG icon is refused before it is decoded when larger.
	MaxImageSide   = 4096
	MaxImagePixels = 4 << 20
	// maxCacheBytes: the PNG cache of one pack is dropped when it grows past this.
	maxCacheBytes = 32 << 20
)

var (
	// ErrRender: the icon could not be rendered (broken, unsupported, empty, too complex, too slow).
	ErrRender = errors.New("icon cannot be rendered")
)

type cacheKey struct {
	file string
	size int
}

type cached struct {
	png []byte
	err error
}

// PNG returns the icon filename of the pack as a size x size PNG with a
// transparent background. Each icon is rendered once per size; the result
// (or the error of a broken icon) is cached in memory.
func (p *Pack) PNG(filename string, size int) ([]byte, error) {
	if size < MinSize || size > MaxSize {
		return nil, fmt.Errorf("%w: size %d is outside %d..%d", ErrRender, size, MinSize, MaxSize)
	}
	if _, ok := p.byFile[filename]; !ok {
		return nil, ErrNoIcon
	}
	k := cacheKey{filename, size}
	p.mu.Lock()
	if c, ok := p.cache[k]; ok {
		p.mu.Unlock()
		return c.png, c.err
	}
	p.mu.Unlock()

	var out []byte
	data, err := p.data(filename)
	if err == nil {
		out, err = Render(filename, data, size)
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cache == nil || p.cacheBytes+len(out) > maxCacheBytes {
		p.cache = make(map[cacheKey]cached)
		p.cacheBytes = 0
	}
	p.cache[k] = cached{out, err}
	p.cacheBytes += len(out) + len(filename) + 64
	return out, err
}

// Render turns one icon file (SVG, PNG or JPEG, chosen by the file name's
// extension) into a size x size PNG: scaled to fit, centred, transparent
// around. Untrusted input: work and time are capped (MaxRenderTime).
func Render(filename string, data []byte, size int) ([]byte, error) {
	if size < MinSize || size > MaxSize {
		return nil, fmt.Errorf("%w: size %d is outside %d..%d", ErrRender, size, MinSize, MaxSize)
	}
	if len(data) > MaxFileBytes {
		return nil, fmt.Errorf("%w: file over %d bytes", ErrRender, MaxFileBytes)
	}
	var img *image.NRGBA
	var err error
	switch imageKind(filename) {
	case "svg":
		img, err = RenderSVG(data, size)
	case "png", "jpeg":
		img, err = renderBitmap(data, size, time.Now().Add(MaxRenderTime))
	default:
		err = fmt.Errorf("%w: not .svg, .png, .jpg or .jpeg", ErrRender)
	}
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.DefaultCompression}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRender, err)
	}
	return buf.Bytes(), nil
}

// renderBitmap decodes a PNG or JPEG (dimensions checked first) and scales it
// into a size x size square with a box filter.
func renderBitmap(data []byte, size int, deadline time.Time) (img *image.NRGBA, err error) {
	defer func() {
		if r := recover(); r != nil { // a decoder bug must not take the app down
			img, err = nil, fmt.Errorf("%w: decoder failure", ErrRender)
		}
	}()
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRender, err)
	}
	if format != "png" && format != "jpeg" {
		return nil, fmt.Errorf("%w: %s images are not supported", ErrRender, format)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > MaxImageSide || cfg.Height > MaxImageSide || cfg.Width*cfg.Height > MaxImagePixels {
		return nil, fmt.Errorf("%w: image is %dx%d, the limit is %d pixels", ErrRender, cfg.Width, cfg.Height, MaxImagePixels)
	}
	var src image.Image
	if format == "png" {
		src, err = png.Decode(bytes.NewReader(data))
	} else {
		src, err = jpeg.Decode(bytes.NewReader(data))
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRender, err)
	}
	b := src.Bounds()
	nsrc := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(nsrc, nsrc.Bounds(), src, b.Min, draw.Src)
	if time.Now().After(deadline) {
		return nil, fmt.Errorf("%w: took too long", ErrRender)
	}
	return scaleInto(nsrc, size, deadline)
}

// scaleInto fits src into a size x size square (aspect kept, centred) by
// averaging the source pixels under each target pixel (premultiplied).
func scaleInto(src *image.NRGBA, size int, deadline time.Time) (*image.NRGBA, error) {
	sw, sh := src.Rect.Dx(), src.Rect.Dy()
	scale := float64(size) / float64(max(sw, sh))
	dw, dh := max(1, int(float64(sw)*scale+0.5)), max(1, int(float64(sh)*scale+0.5))
	ox, oy := (size-dw)/2, (size-dh)/2
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	for dy := 0; dy < dh; dy++ {
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("%w: took too long", ErrRender)
		}
		sy0 := dy * sh / dh
		sy1 := max(sy0+1, (dy+1)*sh/dh)
		for dx := 0; dx < dw; dx++ {
			sx0 := dx * sw / dw
			sx1 := max(sx0+1, (dx+1)*sw/dw)
			var r, g, bl, a, n float64
			for sy := sy0; sy < sy1; sy++ {
				row := src.Pix[sy*src.Stride:]
				for sx := sx0; sx < sx1; sx++ {
					px := row[sx*4 : sx*4+4]
					al := float64(px[3])
					r += float64(px[0]) * al
					g += float64(px[1]) * al
					bl += float64(px[2]) * al
					a += al
					n++
				}
			}
			o := dst.PixOffset(ox+dx, oy+dy)
			if a > 0 {
				dst.Pix[o] = uint8(r/a + 0.5)
				dst.Pix[o+1] = uint8(g/a + 0.5)
				dst.Pix[o+2] = uint8(bl/a + 0.5)
				dst.Pix[o+3] = uint8(a/n + 0.5)
			}
		}
	}
	return dst, nil
}
