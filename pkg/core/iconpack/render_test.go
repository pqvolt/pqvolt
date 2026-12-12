package iconpack

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	imgcolor "image/color"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
	"time"
)

func render(t *testing.T, svg string) *image.NRGBA {
	t.Helper()
	img, err := RenderSVG([]byte(svg), 64)
	if err != nil {
		t.Fatalf("%v\n%s", err, svg)
	}
	return img
}

func px(img *image.NRGBA, x, y int) imgcolor.NRGBA { return img.NRGBAAt(x, y) }

func near(a, b uint8) bool { return int(a)+3 >= int(b) && int(b)+3 >= int(a) }

func wantColor(t *testing.T, img *image.NRGBA, x, y int, want imgcolor.NRGBA) {
	t.Helper()
	got := px(img, x, y)
	if !near(got.R, want.R) || !near(got.G, want.G) || !near(got.B, want.B) || !near(got.A, want.A) {
		t.Errorf("pixel (%d,%d) = %v, want %v", x, y, got, want)
	}
}

var (
	transparent = imgcolor.NRGBA{}
	red         = imgcolor.NRGBA{255, 0, 0, 255}
	white       = imgcolor.NRGBA{255, 255, 255, 255}
	black       = imgcolor.NRGBA{0, 0, 0, 255}
)

func TestRenderBasics(t *testing.T) {
	img := render(t, `<svg viewBox="0 0 24 24"><circle cx="12" cy="12" r="12" fill="red"/></svg>`)
	wantColor(t, img, 32, 32, red)
	wantColor(t, img, 1, 1, transparent)
	// Anti-aliased edge: partly covered.
	if a := px(img, 20, 2).A; a == 0 || a == 255 {
		t.Errorf("edge alpha %d, want partial coverage", a)
	}

	// viewBox aspect: 2:1 box is centred vertically (meet).
	img = render(t, `<svg viewBox="0 0 20 10"><rect width="20" height="10" fill="#f00"/></svg>`)
	wantColor(t, img, 32, 32, red)
	wantColor(t, img, 32, 4, transparent)

	// width/height without viewBox; default fill is black.
	img = render(t, `<svg width="10px" height="10"><rect width="10" height="10"/></svg>`)
	wantColor(t, img, 10, 10, black)
}

func TestRenderFillRules(t *testing.T) {
	// Two squares drawn in the same direction: evenodd leaves a hole, nonzero does not.
	d := `M0 0H24V24H0Z M6 6H18V18H6Z`
	img := render(t, `<svg viewBox="0 0 24 24"><path fill="red" fill-rule="evenodd" d="`+d+`"/></svg>`)
	wantColor(t, img, 32, 32, transparent)
	wantColor(t, img, 4, 4, red)
	img = render(t, `<svg viewBox="0 0 24 24"><path fill="red" d="`+d+`"/></svg>`)
	wantColor(t, img, 32, 32, red)
	// Style attribute and CSS can set the rule too.
	img = render(t, `<svg viewBox="0 0 24 24"><path style="fill:red;fill-rule:evenodd" d="`+d+`"/></svg>`)
	wantColor(t, img, 32, 32, transparent)
}

func TestRenderStyles(t *testing.T) {
	// Priority: attribute < <style> rule < style="".
	img := render(t, `<svg viewBox="0 0 3 1"><style>.a{fill:#fff} rect.b{fill:red} #c{fill:#000}</style>
		<rect class="a" fill="red" width="1" height="1"/>
		<rect class="b" x="1" width="1" height="1" style="fill:#fff"/>
		<rect id="c" x="2" width="1" height="1" fill="red"/></svg>`)
	wantColor(t, img, 10, 32, white)
	wantColor(t, img, 32, 32, white)
	wantColor(t, img, 53, 32, black)

	// Inheritance from groups, currentColor, opacity multiplied into children.
	img = render(t, `<svg viewBox="0 0 2 1"><g fill="red"><rect width="1" height="1"/></g>
		<g color="#fff" opacity="0.5"><rect x="1" width="1" height="1" fill="currentColor"/></g></svg>`)
	wantColor(t, img, 10, 32, red)
	wantColor(t, img, 53, 32, imgcolor.NRGBA{255, 255, 255, 128})

	// display:none, visibility:hidden, fill:none draw nothing.
	img = render(t, `<svg viewBox="0 0 4 1"><rect width="1" height="1" display="none"/>
		<g visibility="hidden"><rect x="1" width="1" height="1"/></g><rect x="2" width="1" height="1" fill="none"/>
		<rect x="3" width="1" height="1" fill="red"/></svg>`)
	for _, x := range []int{8, 24, 40} {
		wantColor(t, img, x, 32, transparent)
	}
	wantColor(t, img, 56, 32, red)

	// Gradient paint: the average of its stops.
	img = render(t, `<svg viewBox="0 0 1 1"><defs><linearGradient id="g"><stop offset="0" stop-color="#f00"/><stop offset="1" style="stop-color:#00f"/></linearGradient></defs>
		<rect width="1" height="1" fill="url(#g)"/></svg>`)
	wantColor(t, img, 32, 32, imgcolor.NRGBA{128, 0, 128, 255})
}

func TestRenderTransformsAndShapes(t *testing.T) {
	img := render(t, `<svg viewBox="0 0 24 24"><g transform="translate(12 0)"><rect width="12" height="24" fill="red"/></g></svg>`)
	wantColor(t, img, 10, 32, transparent)
	wantColor(t, img, 50, 32, red)
	img = render(t, `<svg viewBox="0 0 24 24"><rect width="12" height="24" fill="red" transform="rotate(180 12 12)"/></svg>`)
	wantColor(t, img, 10, 32, transparent)
	wantColor(t, img, 50, 32, red)
	img = render(t, `<svg viewBox="0 0 24 24"><rect width="12" height="24" fill="red" transform="matrix(1 0 0 1 12 0) scale(1)"/></svg>`)
	wantColor(t, img, 50, 32, red)

	for _, s := range []string{
		`<ellipse cx="12" cy="12" rx="12" ry="6" fill="red"/>`,
		`<rect x="0" y="0" width="24" height="24" rx="4" fill="red"/>`,
		`<polygon points="0,0 24,0 24,24 0,24" fill="red"/>`,
		`<path d="M12 0a12 12 0 1 0 0.001 0z" fill="red"/>`,
		`<path d="M0 0q12 0 24 0t0 24H0z" fill="red"/>`,
		`<path d="M0 0c8 0 16 0 24 0s0 24 0 24L0 24Z" fill="red"/>`,
		`<path d="m0 0 24 0 0 24-24 0z" fill="red"/>`,
	} {
		img := render(t, `<svg viewBox="0 0 24 24">`+s+`</svg>`)
		wantColor(t, img, 32, 32, red)
	}

	// Strokes: a line icon (no fill) draws its stroke.
	img = render(t, `<svg viewBox="0 0 24 24" fill="none" stroke="red" stroke-width="4"><path d="M2 12H22"/><line x1="12" y1="2" x2="12" y2="22"/></svg>`)
	wantColor(t, img, 32, 32, red)
	wantColor(t, img, 32, 10, red)
	wantColor(t, img, 10, 10, transparent)
}

func TestRenderRefusals(t *testing.T) {
	cases := map[string]string{
		"not xml":       `this is not svg`,
		"no svg root":   `<html/>`,
		"two roots":     `<svg viewBox="0 0 1 1"/><svg/>`,
		"no viewport":   `<svg><rect width="1" height="1"/></svg>`,
		"empty viewBox": `<svg viewBox="0 0 0 0"><rect width="1" height="1"/></svg>`,
		"nan viewBox":   `<svg viewBox="0 0 NaN 1"><rect width="1" height="1"/></svg>`,
		"nothing drawn": `<svg viewBox="0 0 1 1"><text>hi</text><image href="https://example.com/track.png" width="1" height="1"/></svg>`,
		"entity bomb": `<?xml version="1.0"?><!DOCTYPE lolz [<!ENTITY lol "lol"><!ENTITY lol2 "&lol;&lol;&lol;&lol;">]>
			<svg viewBox="0 0 1 1"><text>&lol2;</text></svg>`,
		"external entity": `<?xml version="1.0"?><!DOCTYPE svg [<!ENTITY x SYSTEM "file:///etc/passwd">]><svg viewBox="0 0 1 1"><text>&x;</text></svg>`,
		"deep nesting":    `<svg viewBox="0 0 1 1">` + strings.Repeat("<g>", maxDepth+1) + strings.Repeat("</g>", maxDepth+1) + `</svg>`,
		"many elements":   `<svg viewBox="0 0 1 1">` + strings.Repeat("<g/>", maxElements+1) + `</svg>`,
		"huge path":       `<svg viewBox="0 0 1 1"><path d="M0 0` + strings.Repeat("l1 1", maxSegments+1) + `"/></svg>`,
		"huge curves":     `<svg viewBox="0 0 1 1"><path d="M0 0` + strings.Repeat("c1e6 1e6 -1e6 1e6 0 0", maxSegments/maxCurveSegments+1) + `"/></svg>`,
		"utf16":           `<?xml version="1.0" encoding="UTF-16"?><svg viewBox="0 0 1 1"><rect width="1" height="1"/></svg>`,
	}
	for name, s := range cases {
		if _, err := RenderSVG([]byte(s), 64); !errors.Is(err, ErrRender) {
			t.Errorf("%s: got %v, want ErrRender", name, err)
		}
	}
	if _, err := RenderSVG(bytes.Repeat([]byte(" "), MaxFileBytes+1), 64); !errors.Is(err, ErrRender) {
		t.Errorf("file over the limit: %v", err)
	}
	// Deadline already passed: refused (the check is inside the loops).
	if _, err := renderSVG([]byte(circleSVG), 64, time.Now().Add(-time.Second)); !errors.Is(err, ErrRender) {
		t.Errorf("deadline: %v", err)
	}
}

// TestRenderWorstCaseTime: the largest allowed inputs finish well inside MaxRenderTime.
func TestRenderWorstCaseTime(t *testing.T) {
	// Many long edges crossing every row: the rasterizer's worst case within the segment budget.
	var b strings.Builder
	b.WriteString(`<svg viewBox="0 0 1 1"><path fill="red" d="M0 0`)
	for i := 0; i < maxSegments/3-100 && b.Len() < MaxFileBytes-100; i++ {
		b.WriteString("L1 1L0 1L1 0")
	}
	b.WriteString(`"/></svg>`)
	start := time.Now()
	_, err := RenderSVG([]byte(b.String()), MaxSize)
	d := time.Since(start)
	t.Logf("worst-case path: %v, err %v", d, err)
	if d > MaxRenderTime+time.Second {
		t.Fatalf("render took %v, cap is %v", d, MaxRenderTime)
	}
}

func TestRenderBitmaps(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 40, 20))
	for y := 0; y < 20; y++ {
		for x := 0; x < 40; x++ {
			src.SetNRGBA(x, y, red)
		}
	}
	var pb, jb bytes.Buffer
	_ = png.Encode(&pb, src)
	_ = jpeg.Encode(&jb, src, nil)
	for name, data := range map[string][]byte{"a.png": pb.Bytes(), "a.JPG": jb.Bytes()} {
		out, err := Render(name, data, 64)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		img, err := png.Decode(bytes.NewReader(out))
		if err != nil || img.Bounds().Dx() != 64 {
			t.Fatal(err)
		}
		if _, _, _, a := img.At(32, 4).RGBA(); a != 0 {
			t.Errorf("%s: letterbox not transparent", name)
		}
		if r, _, _, a := img.At(32, 32).RGBA(); a != 0xffff || r < 0xf000 {
			t.Errorf("%s: centre not red", name)
		}
	}
	// A PNG whose header claims a huge image is refused before decoding.
	if _, err := Render("big.png", hugePNGHeader(100000, 100000), 64); !errors.Is(err, ErrRender) {
		t.Errorf("huge png: %v", err)
	}
	// Wrong content for the extension, unknown extension.
	if _, err := Render("a.png", []byte(circleSVG), 64); !errors.Is(err, ErrRender) {
		t.Errorf("svg as png: %v", err)
	}
	if _, err := Render("a.gif", pb.Bytes(), 64); !errors.Is(err, ErrRender) {
		t.Errorf("gif: %v", err)
	}
	if _, err := Render("a.jpg", pb.Bytes(), 64); err != nil {
		t.Errorf("png named .jpg: %v (decoded by content)", err)
	}
}

func hugePNGHeader(w, h uint32) []byte {
	var b bytes.Buffer
	b.WriteString("\x89PNG\r\n\x1a\n")
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], w)
	binary.BigEndian.PutUint32(ihdr[4:], h)
	ihdr[8], ihdr[9] = 8, 6 // 8-bit RGBA
	_ = binary.Write(&b, binary.BigEndian, uint32(13))
	chunk := append([]byte("IHDR"), ihdr...)
	b.Write(chunk)
	_ = binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(chunk))
	return b.Bytes()
}

func FuzzRenderSVG(f *testing.F) {
	f.Add(circleSVG)
	f.Add(`<svg viewBox="0 0 24 24"><style>.a{fill:#fff}</style><g transform="rotate(45 12 12)"><path class="a" d="M1 1a5 5 0 1 1 10 10z" stroke="red"/></g></svg>`)
	f.Add(`<svg viewBox="0 0 1e308 1e-308"><rect width="1e308" height="1"/></svg>`)
	f.Add(`<svg viewBox="0 0 1 1"><path d="M.5.5.5.5e5-1-1-.1e-9z"/></svg>`)
	f.Fuzz(func(t *testing.T, s string) {
		img, err := RenderSVG([]byte(s), MinSize)
		if err != nil {
			if !errors.Is(err, ErrRender) {
				t.Fatalf("unexpected error kind: %v", err)
			}
			return
		}
		if img.Bounds().Dx() != MinSize || img.Bounds().Dy() != MinSize {
			t.Fatal("wrong size")
		}
	})
}

func FuzzPathData(f *testing.F) {
	for _, d := range []string{"M0 0L1 1Z", "m1,1 h1v1h-1z", "M0 0A1 1 0 1 1 2 2", "M0 0a1 1 0 01.5.5", "M1e400 0L1 1", "C1 1 1 1", "M0 0 1 1 2 2"} {
		f.Add(d)
	}
	f.Fuzz(func(t *testing.T, d string) {
		b := newPathBuilder(matrix{100, 0, 0, 100, 0, 0}, &budget{})
		buildPath(d, b)
		for _, sp := range b.subs {
			for _, p := range sp.pts {
				_ = p
			}
		}
		cv := newCanvas(MinSize, MinSize, time.Now().Add(MaxRenderTime))
		polys := make([][]pt, 0, len(b.subs))
		for _, sp := range b.subs {
			polys = append(polys, sp.pts)
		}
		_ = cv.fill(polys, len(d)%2 == 0, 1, 0, 0, 1)
		_, _ = strokePolys(b.subs, 1, &budget{})
	})
}
