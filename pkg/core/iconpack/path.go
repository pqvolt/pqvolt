package iconpack

import (
	"errors"
	"math"
	"strconv"
)

// Path building: user-space commands -> device-space (pixel) polylines.
// Curves are flattened after the transform so the number of segments follows
// the size on screen; every segment counts against the render's budget.

const (
	// maxSegments: line segments of one SVG render (paths, shapes, strokes together).
	maxSegments = 200000
	// maxCurveSegments: one Bezier curve is never split into more than this.
	maxCurveSegments = 64
	flatTolerance    = 0.1 // pixels
)

var errTooComplex = errors.New("too complex")

// matrix is an affine transform: (x, y) -> (a*x + c*y + e, b*x + d*y + f).
type matrix struct{ a, b, c, d, e, f float64 }

var identity = matrix{1, 0, 0, 1, 0, 0}

// mul returns m * n (n applied first).
func (m matrix) mul(n matrix) matrix {
	return matrix{
		a: m.a*n.a + m.c*n.b,
		b: m.b*n.a + m.d*n.b,
		c: m.a*n.c + m.c*n.d,
		d: m.b*n.c + m.d*n.d,
		e: m.a*n.e + m.c*n.f + m.e,
		f: m.b*n.e + m.d*n.f + m.f,
	}
}

func (m matrix) apply(p pt) pt {
	return pt{m.a*p.x + m.c*p.y + m.e, m.b*p.x + m.d*p.y + m.f}
}

// scale is the mean linear scale of m (for stroke widths).
func (m matrix) scale() float64 { return math.Sqrt(math.Abs(m.a*m.d - m.b*m.c)) }

// budget is shared by everything drawn in one render.
type budget struct{ segments int }

func (b *budget) take(n int) error {
	b.segments += n
	if b.segments > maxSegments {
		return errTooComplex
	}
	return nil
}

// pathBuilder collects device-space subpaths.
type pathBuilder struct {
	m      matrix
	bud    *budget
	subs   []subpath
	cur    *subpath
	start  pt // user space
	last   pt // user space
	err    error
	hasPen bool
}

type subpath struct {
	pts    []pt
	closed bool
}

func newPathBuilder(m matrix, bud *budget) *pathBuilder { return &pathBuilder{m: m, bud: bud} }

func (b *pathBuilder) add(p pt) {
	if b.err != nil {
		return
	}
	if b.err = b.bud.take(1); b.err != nil {
		return
	}
	b.cur.pts = append(b.cur.pts, b.m.apply(p))
}

func (b *pathBuilder) moveTo(p pt) {
	b.subs = append(b.subs, subpath{})
	b.cur = &b.subs[len(b.subs)-1]
	b.start, b.last, b.hasPen = p, p, true
	b.add(p)
}

func (b *pathBuilder) ensurePen() {
	if !b.hasPen {
		b.moveTo(pt{})
	} else if b.cur.closed {
		// A command after Z starts a new subpath at the closed one's start.
		b.moveTo(b.start)
	}
}

func (b *pathBuilder) lineTo(p pt) {
	b.ensurePen()
	b.add(p)
	b.last = p
}

func (b *pathBuilder) cubicTo(c1, c2, p pt) {
	b.ensurePen()
	d0, d1, d2, d3 := b.m.apply(b.last), b.m.apply(c1), b.m.apply(c2), b.m.apply(p)
	dd := math.Max(math.Hypot(d0.x-2*d1.x+d2.x, d0.y-2*d1.y+d2.y), math.Hypot(d1.x-2*d2.x+d3.x, d1.y-2*d2.y+d3.y))
	n := segmentsFor(0.75 * dd)
	for i := 1; i <= n; i++ {
		t := float64(i) / float64(n)
		u := 1 - t
		q := pt{
			u*u*u*b.last.x + 3*u*u*t*c1.x + 3*u*t*t*c2.x + t*t*t*p.x,
			u*u*u*b.last.y + 3*u*u*t*c1.y + 3*u*t*t*c2.y + t*t*t*p.y,
		}
		b.add(q)
	}
	b.last = p
}

func (b *pathBuilder) quadTo(c, p pt) {
	b.ensurePen()
	d0, d1, d2 := b.m.apply(b.last), b.m.apply(c), b.m.apply(p)
	dd := math.Hypot(d0.x-2*d1.x+d2.x, d0.y-2*d1.y+d2.y)
	n := segmentsFor(0.25 * dd)
	for i := 1; i <= n; i++ {
		t := float64(i) / float64(n)
		u := 1 - t
		b.add(pt{u*u*b.last.x + 2*u*t*c.x + t*t*p.x, u*u*b.last.y + 2*u*t*c.y + t*t*p.y})
	}
	b.last = p
}

// segmentsFor: number of line segments so the flattening error stays under
// flatTolerance for a curve with this second-difference size (pixels).
func segmentsFor(dd float64) int {
	if !(dd > 0) || math.IsInf(dd, 0) {
		if math.IsInf(dd, 0) {
			return maxCurveSegments
		}
		return 1
	}
	n := int(math.Ceil(math.Sqrt(dd / flatTolerance)))
	return max(1, min(maxCurveSegments, n))
}

func (b *pathBuilder) close() {
	if b.hasPen && !b.cur.closed {
		b.cur.closed = true
		b.last = b.start
	}
}

// arcTo converts an SVG elliptical arc (endpoint form) to cubic curves (SVG 1.1 F.6.5).
func (b *pathBuilder) arcTo(rx, ry, phiDeg float64, large, sweep bool, p pt) {
	b.ensurePen()
	p0 := b.last
	if p0 == p {
		return
	}
	rx, ry = math.Abs(rx), math.Abs(ry)
	if rx == 0 || ry == 0 {
		b.lineTo(p)
		return
	}
	phi := phiDeg * math.Pi / 180
	cos, sin := math.Cos(phi), math.Sin(phi)
	dx, dy := (p0.x-p.x)/2, (p0.y-p.y)/2
	x1 := cos*dx + sin*dy
	y1 := -sin*dx + cos*dy
	if l := x1*x1/(rx*rx) + y1*y1/(ry*ry); l > 1 {
		s := math.Sqrt(l)
		rx, ry = rx*s, ry*s
	}
	num := rx*rx*ry*ry - rx*rx*y1*y1 - ry*ry*x1*x1
	den := rx*rx*y1*y1 + ry*ry*x1*x1
	co := 0.0
	if den > 0 && num > 0 {
		co = math.Sqrt(num / den)
	}
	if large == sweep {
		co = -co
	}
	cx1 := co * rx * y1 / ry
	cy1 := -co * ry * x1 / rx
	cx := cos*cx1 - sin*cy1 + (p0.x+p.x)/2
	cy := sin*cx1 + cos*cy1 + (p0.y+p.y)/2
	ang := func(ux, uy, vx, vy float64) float64 { return math.Atan2(ux*vy-uy*vx, ux*vx+uy*vy) }
	t1 := ang(1, 0, (x1-cx1)/rx, (y1-cy1)/ry)
	dt := ang((x1-cx1)/rx, (y1-cy1)/ry, (-x1-cx1)/rx, (-y1-cy1)/ry)
	if !sweep && dt > 0 {
		dt -= 2 * math.Pi
	} else if sweep && dt < 0 {
		dt += 2 * math.Pi
	}
	if math.IsNaN(dt) || math.IsNaN(t1) || math.IsNaN(cx) || math.IsNaN(cy) {
		b.lineTo(p)
		return
	}
	n := int(math.Ceil(math.Abs(dt) / (math.Pi / 2)))
	n = max(1, min(4, n))
	step := dt / float64(n)
	k := 4.0 / 3 * math.Tan(step/4)
	point := func(t float64) (pt, pt) { // point and derivative direction on the ellipse
		ct, st := math.Cos(t), math.Sin(t)
		px := cx + rx*ct*cos - ry*st*sin
		py := cy + rx*ct*sin + ry*st*cos
		dx := -rx*st*cos - ry*ct*sin
		dy := -rx*st*sin + ry*ct*cos
		return pt{px, py}, pt{dx, dy}
	}
	t := t1
	for i := 0; i < n; i++ {
		a, da := point(t)
		e, de := point(t + step)
		if i == n-1 {
			e = p
		}
		b.cubicTo(pt{a.x + k*da.x, a.y + k*da.y}, pt{e.x - k*de.x, e.y - k*de.y}, e)
		t += step
	}
	b.last = p
}

// ellipse adds a closed ellipse as four cubic curves.
func (b *pathBuilder) ellipse(cx, cy, rx, ry float64) {
	const k = 0.5522847498
	b.moveTo(pt{cx + rx, cy})
	b.cubicTo(pt{cx + rx, cy + k*ry}, pt{cx + k*rx, cy + ry}, pt{cx, cy + ry})
	b.cubicTo(pt{cx - k*rx, cy + ry}, pt{cx - rx, cy + k*ry}, pt{cx - rx, cy})
	b.cubicTo(pt{cx - rx, cy - k*ry}, pt{cx - k*rx, cy - ry}, pt{cx, cy - ry})
	b.cubicTo(pt{cx + k*rx, cy - ry}, pt{cx + rx, cy - k*ry}, pt{cx + rx, cy})
	b.close()
}

// pathParser reads SVG path data ("d").
type pathParser struct {
	s   string
	i   int
	bad bool
}

func (p *pathParser) skipSep() {
	for p.i < len(p.s) {
		switch p.s[p.i] {
		case ' ', '\t', '\n', '\r', '\f', ',':
			p.i++
		default:
			return
		}
	}
}

// number reads one number; ok=false (without moving) when there is none.
func (p *pathParser) number() (float64, bool) {
	p.skipSep()
	j := p.i
	if j < len(p.s) && (p.s[j] == '+' || p.s[j] == '-') {
		j++
	}
	digits, dot := 0, false
	for j < len(p.s) {
		c := p.s[j]
		if c >= '0' && c <= '9' {
			digits++
		} else if c == '.' && !dot {
			dot = true
		} else {
			break
		}
		j++
	}
	if digits == 0 {
		return 0, false
	}
	if j < len(p.s) && (p.s[j] == 'e' || p.s[j] == 'E') {
		k := j + 1
		if k < len(p.s) && (p.s[k] == '+' || p.s[k] == '-') {
			k++
		}
		ed := 0
		for k < len(p.s) && p.s[k] >= '0' && p.s[k] <= '9' {
			k++
			ed++
		}
		if ed > 0 {
			j = k
		}
	}
	v, err := strconv.ParseFloat(p.s[p.i:j], 64)
	if err != nil || math.IsInf(v, 0) || math.IsNaN(v) {
		p.bad = true
		return 0, false
	}
	p.i = j
	return v, true
}

func (p *pathParser) flag() (bool, bool) {
	p.skipSep()
	if p.i < len(p.s) && (p.s[p.i] == '0' || p.s[p.i] == '1') {
		p.i++
		return p.s[p.i-1] == '1', true
	}
	return false, false
}

// buildPath parses d into b. Per the SVG error rules, drawing stops at the
// first error and what was drawn before it stays.
func buildPath(d string, b *pathBuilder) {
	p := &pathParser{s: d}
	var cmd byte
	cur := pt{}
	var lastCtrl pt
	var lastCmd byte
	nums := func(n int) ([]float64, bool) {
		v := make([]float64, n)
		for i := range v {
			x, ok := p.number()
			if !ok {
				return nil, false
			}
			v[i] = x
		}
		return v, true
	}
	for b.err == nil {
		p.skipSep()
		if p.i >= len(p.s) {
			return
		}
		c := p.s[p.i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' {
			cmd = c
			p.i++
		} else if cmd == 0 {
			return // data must start with a command
		} else if cmd == 'M' {
			cmd = 'L' // extra pairs after M are lines
		} else if cmd == 'm' {
			cmd = 'l'
		} else if cmd == 'Z' || cmd == 'z' {
			return // numbers after Z
		}
		rel := cmd >= 'a'
		off := pt{}
		if rel {
			off = cur
		}
		switch cmd | 0x20 {
		case 'm':
			v, ok := nums(2)
			if !ok {
				return
			}
			cur = pt{off.x + v[0], off.y + v[1]}
			b.moveTo(cur)
		case 'l':
			v, ok := nums(2)
			if !ok {
				return
			}
			cur = pt{off.x + v[0], off.y + v[1]}
			b.lineTo(cur)
		case 'h':
			v, ok := nums(1)
			if !ok {
				return
			}
			cur = pt{off.x + v[0], cur.y}
			if !rel {
				cur.x = v[0]
			}
			b.lineTo(cur)
		case 'v':
			v, ok := nums(1)
			if !ok {
				return
			}
			cur = pt{cur.x, off.y + v[0]}
			if !rel {
				cur.y = v[0]
			}
			b.lineTo(cur)
		case 'c':
			v, ok := nums(6)
			if !ok {
				return
			}
			c1 := pt{off.x + v[0], off.y + v[1]}
			c2 := pt{off.x + v[2], off.y + v[3]}
			cur = pt{off.x + v[4], off.y + v[5]}
			b.cubicTo(c1, c2, cur)
			lastCtrl = c2
		case 's':
			v, ok := nums(4)
			if !ok {
				return
			}
			c1 := cur
			if lc := lastCmd | 0x20; lc == 'c' || lc == 's' {
				c1 = pt{2*cur.x - lastCtrl.x, 2*cur.y - lastCtrl.y}
			}
			c2 := pt{off.x + v[0], off.y + v[1]}
			cur = pt{off.x + v[2], off.y + v[3]}
			b.cubicTo(c1, c2, cur)
			lastCtrl = c2
		case 'q':
			v, ok := nums(4)
			if !ok {
				return
			}
			c1 := pt{off.x + v[0], off.y + v[1]}
			cur = pt{off.x + v[2], off.y + v[3]}
			b.quadTo(c1, cur)
			lastCtrl = c1
		case 't':
			v, ok := nums(2)
			if !ok {
				return
			}
			c1 := cur
			if lc := lastCmd | 0x20; lc == 'q' || lc == 't' {
				c1 = pt{2*cur.x - lastCtrl.x, 2*cur.y - lastCtrl.y}
			}
			cur = pt{off.x + v[0], off.y + v[1]}
			b.quadTo(c1, cur)
			lastCtrl = c1
		case 'a':
			r, ok := nums(3)
			if !ok {
				return
			}
			large, ok1 := p.flag()
			sweep, ok2 := p.flag()
			e, ok3 := nums(2)
			if !ok1 || !ok2 || !ok3 {
				return
			}
			cur = pt{off.x + e[0], off.y + e[1]}
			b.arcTo(r[0], r[1], r[2], large, sweep, cur)
		case 'z':
			b.close()
			cur = b.start
		default:
			return // unknown command: stop
		}
		lastCmd = cmd
	}
}
