package iconpack

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

// The SVG subset icon packs use, rendered with the rasterizer in raster.go.
//
// Drawn: svg, g (and a, switch, nested svg as groups), path, circle, ellipse,
// rect (with rx/ry), polygon, polyline, line. Paint: fill, stroke (round joins
// and caps, no dashes), fill-rule, fill-opacity, stroke-opacity, stroke-width,
// opacity (multiplied into the children), color/currentColor, display,
// visibility; from presentation attributes, <style> rules (selectors tag,
// .class, #id, tag.class) and style="". A gradient paint is drawn in the
// average colour of its stops. Transforms: matrix, translate, scale, rotate,
// skewX, skewY. viewBox with xMidYMid meet.
//
// Not drawn (ignored, the rest of the icon still renders): text, image (no
// external reference is ever fetched), use, symbol, clipPath, mask, pattern,
// marker, filter, units other than px.
//
// Untrusted-input caps: file size (MaxFileBytes), element count and depth,
// line segments (maxSegments), canvas size (MaxSize) and MaxRenderTime,
// checked inside the loops. encoding/xml expands no DTD entities, so entity
// bombs fail to parse.

const (
	maxElements = 20000
	maxDepth    = 64
	maxCSSRules = 2000
)

type node struct {
	name     string
	attrs    map[string]string
	children []*node
	text     strings.Builder
}

// RenderSVG renders an SVG icon into a size x size image (transparent where
// nothing is drawn). An icon that draws nothing visible is an error.
func RenderSVG(data []byte, size int) (*image.NRGBA, error) {
	return renderSVG(data, size, time.Now().Add(MaxRenderTime))
}

func renderSVG(data []byte, size int, deadline time.Time) (img *image.NRGBA, err error) {
	defer func() {
		if r := recover(); r != nil { // never take the app down over one icon
			img, err = nil, fmt.Errorf("%w: internal error", ErrRender)
		}
	}()
	if size < MinSize || size > MaxSize {
		return nil, fmt.Errorf("%w: size %d is outside %d..%d", ErrRender, size, MinSize, MaxSize)
	}
	if len(data) > MaxFileBytes {
		return nil, fmt.Errorf("%w: SVG over %d bytes", ErrRender, MaxFileBytes)
	}
	root, err := parseXML(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRender, err)
	}
	r := &svgRenderer{
		cv:       newCanvas(size, size, deadline),
		bud:      &budget{},
		grads:    map[string]*node{},
		gradMemo: map[string]gradColor{},
	}
	r.collect(root)
	base, err := viewport(root, size)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRender, err)
	}
	st := defaultStyle()
	if err := r.draw(root, base, st, 0); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRender, err)
	}
	img, err = r.cv.image()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRender, err)
	}
	return img, nil
}

func parseXML(data []byte) (*node, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = true
	var stack []*node
	var root *node
	count := 0
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("bad XML: %v", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			count++
			if count > maxElements {
				return nil, errors.New("too many elements")
			}
			if len(stack) >= maxDepth {
				return nil, errors.New("elements nested too deep")
			}
			n := &node{name: t.Name.Local, attrs: make(map[string]string, len(t.Attr))}
			for _, a := range t.Attr {
				if a.Name.Space == "xmlns" || a.Name.Local == "xmlns" {
					continue
				}
				n.attrs[a.Name.Local] = a.Value
			}
			if len(stack) == 0 {
				if root != nil {
					return nil, errors.New("more than one root element")
				}
				root = n
			} else {
				p := stack[len(stack)-1]
				p.children = append(p.children, n)
			}
			stack = append(stack, n)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) > 0 && stack[len(stack)-1].name == "style" {
				stack[len(stack)-1].text.Write(t)
			}
		}
	}
	if root == nil || root.name != "svg" {
		return nil, errors.New("no <svg> root element")
	}
	return root, nil
}

// viewport maps the viewBox (or width/height) into the size x size square.
func viewport(root *node, size int) (matrix, error) {
	var vx, vy, vw, vh float64
	if vb, ok := root.attrs["viewBox"]; ok {
		f := numberList(vb)
		if len(f) != 4 {
			return matrix{}, errors.New("bad viewBox")
		}
		vx, vy, vw, vh = f[0], f[1], f[2], f[3]
	} else {
		w, okw := length(root.attrs["width"])
		h, okh := length(root.attrs["height"])
		if !okw || !okh {
			return matrix{}, errors.New("no viewBox and no width/height")
		}
		vw, vh = w, h
	}
	if !(vw > 0 && vh > 0) || math.IsInf(vw, 0) || math.IsInf(vh, 0) {
		return matrix{}, errors.New("empty viewBox")
	}
	s := math.Min(float64(size)/vw, float64(size)/vh)
	if !(s > 0) || math.IsInf(s, 0) {
		return matrix{}, errors.New("bad viewBox scale")
	}
	tx := (float64(size)-vw*s)/2 - vx*s
	ty := (float64(size)-vh*s)/2 - vy*s
	return matrix{s, 0, 0, s, tx, ty}, nil
}

// ---- style ----

type color struct{ r, g, b, a float64 }

type paint struct {
	kind  int // paintNone, paintColor, paintCurrent
	color color
}

const (
	paintNone = iota
	paintColor
	paintCurrent
)

type style struct {
	fill, stroke          paint
	fillOpacity, strokeOp float64
	strokeWidth           float64
	evenOdd               bool
	color                 color
	opacity               float64 // accumulated group opacity
	hidden                bool    // visibility: hidden (inherited, children may override)
}

func defaultStyle() style {
	return style{
		fill:        paint{kind: paintColor, color: color{0, 0, 0, 1}},
		stroke:      paint{kind: paintNone},
		fillOpacity: 1, strokeOp: 1, strokeWidth: 1,
		color:   color{0, 0, 0, 1},
		opacity: 1,
	}
}

type cssRule struct {
	tag, class, id string
	decls          [][2]string
}

type svgRenderer struct {
	cv       *canvas
	bud      *budget
	css      []cssRule
	grads    map[string]*node
	gradMemo map[string]gradColor // each gradient's colour is computed once
}

type gradColor struct {
	color color
	ok    bool
}

// collect gathers <style> rules and gradients from the whole document.
func (r *svgRenderer) collect(n *node) {
	switch n.name {
	case "style":
		r.css = append(r.css, parseCSS(n.text.String())...)
		if len(r.css) > maxCSSRules {
			r.css = r.css[:maxCSSRules]
		}
	case "linearGradient", "radialGradient":
		if id := n.attrs["id"]; id != "" {
			if _, dup := r.grads[id]; !dup {
				r.grads[id] = n
			}
		}
	}
	for _, c := range n.children {
		r.collect(c)
	}
}

// props returns the effective declarations of n in increasing priority:
// presentation attributes, matching <style> rules (document order), style="".
func (r *svgRenderer) props(n *node) map[string]string {
	p := map[string]string{}
	for _, k := range []string{"fill", "stroke", "fill-opacity", "stroke-opacity", "stroke-width", "fill-rule", "opacity", "color", "display", "visibility", "stop-color", "stop-opacity"} {
		if v, ok := n.attrs[k]; ok {
			p[k] = strings.TrimSpace(v)
		}
	}
	if len(r.css) > 0 {
		classes := strings.Fields(n.attrs["class"])
		id := n.attrs["id"]
		for _, rule := range r.css {
			if rule.tag != "" && rule.tag != n.name {
				continue
			}
			if rule.id != "" && rule.id != id {
				continue
			}
			if rule.class != "" && !contains(classes, rule.class) {
				continue
			}
			for _, d := range rule.decls {
				p[d[0]] = d[1]
			}
		}
	}
	for _, d := range parseDecls(n.attrs["style"]) {
		p[d[0]] = d[1]
	}
	return p
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// apply computes n's style from its parent's.
func (r *svgRenderer) apply(parent style, p map[string]string) (style, bool) {
	s := parent
	if p["display"] == "none" {
		return s, false
	}
	if v, ok := p["color"]; ok {
		if c, ok := parseColor(v); ok {
			s.color = c
		}
	}
	if v, ok := p["fill"]; ok {
		if pn, ok := r.parsePaint(v); ok {
			s.fill = pn
		}
	}
	if v, ok := p["stroke"]; ok {
		if pn, ok := r.parsePaint(v); ok {
			s.stroke = pn
		}
	}
	if v, ok := p["fill-opacity"]; ok {
		if f, ok := opacity(v); ok {
			s.fillOpacity = f
		}
	}
	if v, ok := p["stroke-opacity"]; ok {
		if f, ok := opacity(v); ok {
			s.strokeOp = f
		}
	}
	if v, ok := p["stroke-width"]; ok {
		if f, ok := length(v); ok && f >= 0 {
			s.strokeWidth = f
		}
	}
	switch p["fill-rule"] {
	case "evenodd":
		s.evenOdd = true
	case "nonzero":
		s.evenOdd = false
	}
	switch p["visibility"] {
	case "hidden", "collapse":
		s.hidden = true
	case "visible":
		s.hidden = false
	}
	if v, ok := p["opacity"]; ok {
		if f, ok := opacity(v); ok {
			s.opacity *= f
		}
	}
	return s, true
}

func (r *svgRenderer) parsePaint(v string) (paint, bool) {
	v = strings.TrimSpace(v)
	switch v {
	case "none":
		return paint{kind: paintNone}, true
	case "currentColor", "currentcolor":
		return paint{kind: paintCurrent}, true
	case "inherit", "":
		return paint{}, false
	}
	if strings.HasPrefix(v, "url(") {
		end := strings.IndexByte(v, ')')
		if end < 0 {
			return paint{}, false
		}
		ref := strings.Trim(strings.TrimSpace(v[4:end]), `"'`)
		id := strings.TrimPrefix(ref, "#")
		if g, ok := r.grads[id]; ok {
			c, done := r.gradMemo[id]
			if !done {
				c.color, c.ok = r.gradientColor(g, 0)
				r.gradMemo[id] = c
			}
			if c.ok {
				return paint{kind: paintColor, color: c.color}, true
			}
		}
		if fb := strings.TrimSpace(v[end+1:]); fb != "" {
			return r.parsePaint(fb)
		}
		return paint{kind: paintNone}, true
	}
	if c, ok := parseColor(v); ok {
		return paint{kind: paintColor, color: c}, true
	}
	return paint{}, false
}

// gradientColor: the average of the gradient's stops (following href for stops).
func (r *svgRenderer) gradientColor(g *node, depth int) (color, bool) {
	var sum color
	n := 0
	for _, c := range g.children {
		if c.name != "stop" {
			continue
		}
		p := r.props(c)
		col := color{0, 0, 0, 1}
		if v, ok := p["stop-color"]; ok {
			if cc, ok := parseColor(v); ok {
				col = cc
			}
		}
		if v, ok := p["stop-opacity"]; ok {
			if f, ok := opacity(v); ok {
				col.a *= f
			}
		}
		sum.r += col.r
		sum.g += col.g
		sum.b += col.b
		sum.a += col.a
		n++
	}
	if n == 0 {
		if href := strings.TrimPrefix(g.attrs["href"], "#"); href != "" && depth < 4 {
			if h, ok := r.grads[href]; ok {
				return r.gradientColor(h, depth+1)
			}
		}
		return color{}, false
	}
	f := float64(n)
	return color{sum.r / f, sum.g / f, sum.b / f, sum.a / f}, true
}

// ---- drawing ----

func (r *svgRenderer) draw(n *node, m matrix, parent style, depth int) error {
	if time.Now().After(r.cv.deadline) {
		return errTimeout
	}
	switch n.name {
	case "svg", "g", "a", "switch":
	case "path", "circle", "ellipse", "rect", "polygon", "polyline", "line":
	default:
		return nil // defs, style, title, text, image, use, clipPath, mask, ... not drawn
	}
	st, visible := r.apply(parent, r.props(n))
	if !visible {
		return nil
	}
	if t, ok := n.attrs["transform"]; ok && depth > 0 {
		tm, ok := parseTransform(t)
		if !ok {
			return nil // an invalid transform disables the element
		}
		m = m.mul(tm)
	}
	switch n.name {
	case "svg", "g", "a", "switch":
		for _, c := range n.children {
			if err := r.draw(c, m, st, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if st.hidden {
		return nil
	}
	b := newPathBuilder(m, r.bud)
	if !shape(n, b) {
		return nil
	}
	if b.err != nil {
		return b.err
	}
	if fill := r.paintColor(st.fill, st); fill.a > 0 && n.name != "line" {
		polys := make([][]pt, 0, len(b.subs))
		for _, sp := range b.subs {
			polys = append(polys, sp.pts)
		}
		if err := r.cv.fill(polys, st.evenOdd, fill.r, fill.g, fill.b, fill.a*st.fillOpacity*st.opacity); err != nil {
			return err
		}
	}
	if stroke := r.paintColor(st.stroke, st); stroke.a > 0 && st.strokeWidth > 0 {
		w := st.strokeWidth * m.scale()
		polys, err := strokePolys(b.subs, w/2, r.bud)
		if err != nil {
			return err
		}
		if err := r.cv.fill(polys, false, stroke.r, stroke.g, stroke.b, stroke.a*st.strokeOp*st.opacity); err != nil {
			return err
		}
	}
	return nil
}

func (r *svgRenderer) paintColor(p paint, st style) color {
	switch p.kind {
	case paintColor:
		return p.color
	case paintCurrent:
		return st.color
	}
	return color{}
}

// shape adds the geometry of a basic shape or path; false when it draws nothing.
func shape(n *node, b *pathBuilder) bool {
	num := func(k string) float64 {
		v, ok := length(n.attrs[k])
		if !ok {
			return 0
		}
		return v
	}
	switch n.name {
	case "path":
		buildPath(n.attrs["d"], b)
	case "circle":
		rad := num("r")
		if rad <= 0 {
			return false
		}
		b.ellipse(num("cx"), num("cy"), rad, rad)
	case "ellipse":
		rx, ry := num("rx"), num("ry")
		if rx <= 0 || ry <= 0 {
			return false
		}
		b.ellipse(num("cx"), num("cy"), rx, ry)
	case "rect":
		x, y, w, h := num("x"), num("y"), num("width"), num("height")
		if w <= 0 || h <= 0 {
			return false
		}
		_, hasRx := n.attrs["rx"]
		_, hasRy := n.attrs["ry"]
		rx, ry := num("rx"), num("ry")
		if hasRx && !hasRy {
			ry = rx
		} else if hasRy && !hasRx {
			rx = ry
		}
		rx, ry = math.Min(math.Max(rx, 0), w/2), math.Min(math.Max(ry, 0), h/2)
		if rx == 0 || ry == 0 {
			b.moveTo(pt{x, y})
			b.lineTo(pt{x + w, y})
			b.lineTo(pt{x + w, y + h})
			b.lineTo(pt{x, y + h})
			b.close()
			break
		}
		b.moveTo(pt{x + rx, y})
		b.lineTo(pt{x + w - rx, y})
		b.arcTo(rx, ry, 0, false, true, pt{x + w, y + ry})
		b.lineTo(pt{x + w, y + h - ry})
		b.arcTo(rx, ry, 0, false, true, pt{x + w - rx, y + h})
		b.lineTo(pt{x + rx, y + h})
		b.arcTo(rx, ry, 0, false, true, pt{x, y + h - ry})
		b.lineTo(pt{x, y + ry})
		b.arcTo(rx, ry, 0, false, true, pt{x + rx, y})
		b.close()
	case "polygon", "polyline":
		f := numberList(n.attrs["points"])
		if len(f) < 4 {
			return false
		}
		b.moveTo(pt{f[0], f[1]})
		for i := 2; i+1 < len(f); i += 2 {
			b.lineTo(pt{f[i], f[i+1]})
		}
		if n.name == "polygon" {
			b.close()
		}
	case "line":
		b.moveTo(pt{num("x1"), num("y1")})
		b.lineTo(pt{num("x2"), num("y2")})
	default:
		return false
	}
	return len(b.subs) > 0
}

// strokePolys turns device-space polylines into polygons covering a stroke
// of half-width hw: one quad per segment plus a round join/cap disc at every
// vertex, all with the same orientation so the nonzero fill unites them.
func strokePolys(subs []subpath, hw float64, bud *budget) ([][]pt, error) {
	if !(hw > 0) || math.IsInf(hw, 0) {
		return nil, nil
	}
	hw = math.Min(hw, maxCoord)
	discN := max(8, min(32, int(math.Ceil(hw*2))))
	var polys [][]pt
	for _, sp := range subs {
		pts := sp.pts
		if sp.closed && len(pts) > 1 {
			pts = append(pts[:len(pts):len(pts)], pts[0])
		}
		if err := bud.take(len(pts) * (4 + discN)); err != nil {
			return nil, err
		}
		for i, p := range pts {
			polys = append(polys, disc(p, hw, discN))
			if i == 0 {
				continue
			}
			q := pts[i-1]
			dx, dy := p.x-q.x, p.y-q.y
			l := math.Hypot(dx, dy)
			if l == 0 || math.IsNaN(l) || math.IsInf(l, 0) {
				continue
			}
			nx, ny := -dy/l*hw, dx/l*hw
			polys = append(polys, orient([]pt{{q.x + nx, q.y + ny}, {p.x + nx, p.y + ny}, {p.x - nx, p.y - ny}, {q.x - nx, q.y - ny}}))
		}
	}
	return polys, nil
}

func disc(c pt, r float64, n int) []pt {
	out := make([]pt, n)
	for i := range out {
		a := 2 * math.Pi * float64(i) / float64(n)
		out[i] = pt{c.x + r*math.Cos(a), c.y + r*math.Sin(a)}
	}
	return orient(out)
}

// orient returns poly with a positive signed area (shoelace).
func orient(poly []pt) []pt {
	var a float64
	for i := range poly {
		p, q := poly[i], poly[(i+1)%len(poly)]
		a += p.x*q.y - q.x*p.y
	}
	if a < 0 {
		for i, j := 0, len(poly)-1; i < j; i, j = i+1, j-1 {
			poly[i], poly[j] = poly[j], poly[i]
		}
	}
	return poly
}

// ---- small parsers ----

// length parses a number with an optional "px" unit.
func length(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(s, "px")
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsInf(v, 0) || math.IsNaN(v) {
		return 0, false
	}
	return v, true
}

func numberList(s string) []float64 {
	p := &pathParser{s: s}
	var out []float64
	for {
		v, ok := p.number()
		if !ok {
			return out
		}
		out = append(out, v)
	}
}

func opacity(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	pct := strings.HasSuffix(s, "%")
	v, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
	if err != nil || math.IsNaN(v) {
		return 0, false
	}
	if pct {
		v /= 100
	}
	return math.Max(0, math.Min(1, v)), true
}

func parseTransform(s string) (matrix, bool) {
	m := identity
	s = strings.TrimSpace(s)
	for s != "" {
		open := strings.IndexByte(s, '(')
		end := strings.IndexByte(s, ')')
		if open < 0 || end < open {
			return identity, false
		}
		name := strings.TrimSpace(s[:open])
		args := numberList(s[open+1 : end])
		s = strings.TrimLeft(s[end+1:], " \t\r\n,")
		var t matrix
		switch {
		case name == "matrix" && len(args) == 6:
			t = matrix{args[0], args[1], args[2], args[3], args[4], args[5]}
		case name == "translate" && len(args) == 1:
			t = matrix{1, 0, 0, 1, args[0], 0}
		case name == "translate" && len(args) == 2:
			t = matrix{1, 0, 0, 1, args[0], args[1]}
		case name == "scale" && len(args) == 1:
			t = matrix{args[0], 0, 0, args[0], 0, 0}
		case name == "scale" && len(args) == 2:
			t = matrix{args[0], 0, 0, args[1], 0, 0}
		case name == "rotate" && (len(args) == 1 || len(args) == 3):
			a := args[0] * math.Pi / 180
			t = matrix{math.Cos(a), math.Sin(a), -math.Sin(a), math.Cos(a), 0, 0}
			if len(args) == 3 {
				t = matrix{1, 0, 0, 1, args[1], args[2]}.mul(t).mul(matrix{1, 0, 0, 1, -args[1], -args[2]})
			}
		case name == "skewX" && len(args) == 1:
			t = matrix{1, 0, math.Tan(args[0] * math.Pi / 180), 1, 0, 0}
		case name == "skewY" && len(args) == 1:
			t = matrix{1, math.Tan(args[0] * math.Pi / 180), 0, 1, 0, 0}
		default:
			return identity, false
		}
		m = m.mul(t)
	}
	return m, true
}

// parseCSS reads simple rules ("sel, sel { prop: value; ... }"); at-rules and
// selectors other than tag, .class, #id and tag.class are skipped.
func parseCSS(s string) []cssRule {
	for { // strip comments
		i := strings.Index(s, "/*")
		if i < 0 {
			break
		}
		j := strings.Index(s[i+2:], "*/")
		if j < 0 {
			s = s[:i]
			break
		}
		s = s[:i] + " " + s[i+2+j+2:]
	}
	var rules []cssRule
	for len(rules) < maxCSSRules {
		open := strings.IndexByte(s, '{')
		if open < 0 {
			break
		}
		sel := strings.TrimSpace(s[:open])
		// find the matching close brace (at-rules may nest)
		depth, end := 0, -1
		for i := open; i < len(s); i++ {
			if s[i] == '{' {
				depth++
			} else if s[i] == '}' {
				depth--
				if depth == 0 {
					end = i
					break
				}
			}
		}
		if end < 0 {
			break
		}
		body := s[open+1 : end]
		s = s[end+1:]
		if strings.HasPrefix(sel, "@") {
			continue
		}
		decls := parseDecls(body)
		for _, one := range strings.Split(sel, ",") {
			if r, ok := parseSelector(strings.TrimSpace(one)); ok {
				r.decls = decls
				rules = append(rules, r)
			}
		}
	}
	return rules
}

func parseSelector(sel string) (cssRule, bool) {
	if sel == "" || strings.ContainsAny(sel, " >+~:[*") {
		return cssRule{}, false
	}
	var r cssRule
	if id, ok := strings.CutPrefix(sel, "#"); ok {
		r.id = id
		return r, !strings.ContainsAny(id, ".#")
	}
	tag, class, hasClass := strings.Cut(sel, ".")
	if strings.ContainsAny(tag, "#") || hasClass && (class == "" || strings.ContainsAny(class, ".#")) {
		return cssRule{}, false
	}
	r.tag, r.class = tag, class
	return r, true
}

func parseDecls(s string) [][2]string {
	var out [][2]string
	for _, d := range strings.Split(s, ";") {
		k, v, ok := strings.Cut(d, ":")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "!important"))
		if k != "" && v != "" {
			out = append(out, [2]string{k, v})
		}
	}
	return out
}

func parseColor(s string) (color, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if h, ok := strings.CutPrefix(s, "#"); ok {
		hex := func(i, n int) (float64, bool) {
			v, err := strconv.ParseUint(h[i:i+n], 16, 8)
			if err != nil {
				return 0, false
			}
			if n == 1 {
				v *= 17
			}
			return float64(v) / 255, true
		}
		var vals [4]float64
		vals[3] = 1
		var n int
		switch len(h) {
		case 3, 4:
			n = 1
		case 6, 8:
			n = 2
		default:
			return color{}, false
		}
		for i := 0; i*n < len(h); i++ {
			v, ok := hex(i*n, n)
			if !ok {
				return color{}, false
			}
			vals[i] = v
		}
		return color{vals[0], vals[1], vals[2], vals[3]}, true
	}
	if strings.HasPrefix(s, "rgb(") || strings.HasPrefix(s, "rgba(") {
		open, end := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
		if end < open {
			return color{}, false
		}
		parts := strings.FieldsFunc(s[open+1:end], func(r rune) bool { return r == ',' || r == ' ' || r == '/' })
		if len(parts) != 3 && len(parts) != 4 {
			return color{}, false
		}
		var c [4]float64
		c[3] = 1
		for i, p := range parts {
			pct := strings.HasSuffix(p, "%")
			v, err := strconv.ParseFloat(strings.TrimSuffix(p, "%"), 64)
			if err != nil || math.IsNaN(v) {
				return color{}, false
			}
			switch {
			case pct:
				v /= 100
			case i < 3:
				v /= 255
			}
			c[i] = math.Max(0, math.Min(1, v))
		}
		return color{c[0], c[1], c[2], c[3]}, true
	}
	if s == "transparent" {
		return color{}, true
	}
	if v, ok := namedColors[s]; ok {
		return color{float64(v>>16&0xff) / 255, float64(v>>8&0xff) / 255, float64(v&0xff) / 255, 1}, true
	}
	return color{}, false
}
