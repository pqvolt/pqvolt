package iconpack

import (
	"errors"
	"image"
	"math"
	"slices"
	"time"
)

// A small scanline rasterizer: polygons (already flattened, in pixel
// coordinates) filled with the nonzero or even-odd rule, anti-aliased with
// subSamples rows per pixel and exact horizontal span coverage, composited
// source-over onto a premultiplied float canvas. All loops check the deadline.

const (
	subSamples = 4
	// maxCoord: points are clamped to +-maxCoord pixels so a hostile
	// viewBox or transform cannot produce Inf/NaN arithmetic.
	maxCoord = 1 << 20
)

var (
	errTimeout = errors.New("took too long")
	errEmpty   = errors.New("nothing visible")
)

type pt struct{ x, y float64 }

type canvas struct {
	w, h     int
	pix      []float32 // premultiplied r, g, b, a
	deadline time.Time
	acc      []float32
	cross    []crossing
}

type crossing struct {
	x   float64
	dir int
}

type edge struct {
	x0, y0, y1, dxdy float64
	dir              int
}

func newCanvas(w, h int, deadline time.Time) *canvas {
	return &canvas{w: w, h: h, pix: make([]float32, w*h*4), deadline: deadline, acc: make([]float32, w+1)}
}

func clampCoord(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	return math.Max(-maxCoord, math.Min(maxCoord, v))
}

// fill paints the polygons with colour (r, g, b) at alpha a (0..1).
func (c *canvas) fill(polys [][]pt, evenOdd bool, r, g, b, a float64) error {
	if a <= 0 {
		return nil
	}
	var edges []edge
	ymin, ymax := math.Inf(1), math.Inf(-1)
	for _, poly := range polys {
		n := len(poly)
		if n < 2 {
			continue
		}
		for i := 0; i < n; i++ {
			p, q := poly[i], poly[(i+1)%n]
			p.x, p.y, q.x, q.y = clampCoord(p.x), clampCoord(p.y), clampCoord(q.x), clampCoord(q.y)
			if p.y == q.y {
				continue
			}
			dir := 1
			if p.y > q.y {
				p, q = q, p
				dir = -1
			}
			edges = append(edges, edge{x0: p.x, y0: p.y, y1: q.y, dxdy: (q.x - p.x) / (q.y - p.y), dir: dir})
			ymin, ymax = math.Min(ymin, p.y), math.Max(ymax, q.y)
		}
	}
	if len(edges) == 0 {
		return nil
	}
	slices.SortFunc(edges, func(e, f edge) int {
		switch {
		case e.y0 < f.y0:
			return -1
		case e.y0 > f.y0:
			return 1
		}
		return 0
	})
	row0 := max(0, int(math.Floor(ymin)))
	row1 := min(c.h, int(math.Ceil(ymax)))
	var active []edge
	next := 0
	fr, fg, fb, fa := float32(r*a), float32(g*a), float32(b*a), float32(a)
	for row := row0; row < row1; row++ {
		if time.Now().After(c.deadline) {
			return errTimeout
		}
		// Add edges that start above the bottom of this row, drop finished ones.
		for next < len(edges) && edges[next].y0 < float64(row+1) {
			active = append(active, edges[next])
			next++
		}
		active = slices.DeleteFunc(active, func(e edge) bool { return e.y1 <= float64(row) })
		if len(active) == 0 {
			continue
		}
		clear(c.acc)
		lo, hi := c.w, -1
		for s := 0; s < subSamples; s++ {
			sy := float64(row) + (float64(s)+0.5)/subSamples
			c.cross = c.cross[:0]
			for _, e := range active {
				if e.y0 <= sy && sy < e.y1 {
					c.cross = append(c.cross, crossing{e.x0 + (sy-e.y0)*e.dxdy, e.dir})
				}
			}
			if len(c.cross) < 2 {
				continue
			}
			slices.SortFunc(c.cross, func(p, q crossing) int {
				switch {
				case p.x < q.x:
					return -1
				case p.x > q.x:
					return 1
				}
				return 0
			})
			wind := 0
			for i := 0; i+1 < len(c.cross); i++ {
				wind += c.cross[i].dir
				inside := wind != 0
				if evenOdd {
					inside = wind%2 != 0
				}
				if inside {
					l, h := c.span(c.cross[i].x, c.cross[i+1].x)
					lo, hi = min(lo, l), max(hi, h)
				}
			}
		}
		if hi < lo {
			continue
		}
		base := row * c.w * 4
		for x := lo; x <= hi && x < c.w; x++ {
			cov := c.acc[x] / subSamples
			if cov <= 0 {
				continue
			}
			if cov > 1 {
				cov = 1
			}
			o := base + x*4
			inv := 1 - fa*cov
			c.pix[o] = fr*cov + c.pix[o]*inv
			c.pix[o+1] = fg*cov + c.pix[o+1]*inv
			c.pix[o+2] = fb*cov + c.pix[o+2]*inv
			c.pix[o+3] = fa*cov + c.pix[o+3]*inv
		}
	}
	return nil
}

// span adds the coverage of [xa, xb) on one sub-row to acc and returns the
// pixel range it touched.
func (c *canvas) span(xa, xb float64) (int, int) {
	xa = math.Max(0, xa)
	xb = math.Min(float64(c.w), xb)
	if xb <= xa {
		return c.w, -1
	}
	ia, ib := int(xa), int(xb)
	if ia == ib {
		c.acc[ia] += float32(xb - xa)
		return ia, ia
	}
	c.acc[ia] += float32(float64(ia+1) - xa)
	for i := ia + 1; i < ib; i++ {
		c.acc[i]++
	}
	if ib < c.w {
		c.acc[ib] += float32(xb - float64(ib))
	}
	return ia, ib
}

// image converts the canvas to straight-alpha NRGBA; errEmpty when nothing is visible.
func (c *canvas) image() (*image.NRGBA, error) {
	img := image.NewNRGBA(image.Rect(0, 0, c.w, c.h))
	visible := false
	for i := 0; i < len(c.pix); i += 4 {
		a := c.pix[i+3]
		if a <= 1.0/512 {
			continue
		}
		visible = true
		if a > 1 {
			a = 1
		}
		img.Pix[i] = to8(c.pix[i] / a)
		img.Pix[i+1] = to8(c.pix[i+1] / a)
		img.Pix[i+2] = to8(c.pix[i+2] / a)
		img.Pix[i+3] = to8(a)
	}
	if !visible {
		return nil, errEmpty
	}
	return img, nil
}

func to8(v float32) uint8 {
	switch {
	case v <= 0 || v != v:
		return 0
	case v >= 1:
		return 255
	}
	return uint8(v*255 + 0.5)
}
