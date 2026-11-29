// Icon generator. Everything Dipper shows is drawn from one bird: a chubby,
// upright right-facing white-throated dipper (Wu-Mo ink plumage, warm white
// throat bib, jaunty upturned tail) poised over a calm warm-stone mountain
// stream on a warm Xuan-parchment rounded tile.
// The same geometry lives in the SVG masters beside this file; change the bird
// once, in both places, and regenerate. No dependencies, CGO-free.
//
//	go run build/icon/gen.go app 256 build/icon/dist/app-256.png
//	go run build/icon/gen.go tray 20 build/icon/dist/tray-20.png
//	go run build/icon/gen.go tray -dark 20 build/icon/dist/tray-dark-20.png
//	go run build/icon/gen.go ico build/icon/dist/dipper.ico
//	go run build/icon/gen.go syso amd64 cmd/dipper/dipper_windows_amd64.syso
//	go run build/icon/gen.go all build/icon/dist
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
)

type pt struct{ x, y float64 }

// affine maps master-grid coordinates: screen = (a*x + c*y + e, b*x + d*y + f).
type affine struct{ a, b, c, d, e, f float64 }

func xfID() affine { return affine{1, 0, 0, 1, 0, 0} }
func xfScaleAt(s, cx, cy, tx, ty float64) affine {
	return affine{s, 0, 0, s, tx - cx*s, ty - cy*s}
}

func (m affine) apply(p pt) pt {
	return pt{m.a*p.x + m.c*p.y + m.e, m.b*p.x + m.d*p.y + m.f}
}

func (m affine) inv() affine {
	det := m.a*m.d - m.b*m.c
	ia, ib := m.d/det, -m.b/det
	ic, id := -m.c/det, m.a/det
	return affine{ia, ib, ic, id, -(ia*m.e + ic*m.f), -(ib*m.e + id*m.f)}
}

func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

// Shape coverage tests. Anti-aliasing comes from supersampling, so each test
// is a hard inside/outside.

func roundedRect(x, y, w, h, r float64) func(pt) bool {
	return func(p pt) bool {
		if p.x < x || p.x > x+w || p.y < y || p.y > y+h {
			return false
		}
		cx := clamp(p.x, x+r, x+w-r)
		cy := clamp(p.y, y+r, y+h-r)
		dx, dy := p.x-cx, p.y-cy
		return dx*dx+dy*dy <= r*r
	}
}

func roundedRectBorder(x, y, w, h, r, thickness float64) func(pt) bool {
	outer := roundedRect(x, y, w, h, r)
	inner := roundedRect(x+thickness, y+thickness, w-2*thickness, h-2*thickness, math.Max(0, r-thickness))
	return func(p pt) bool { return outer(p) && !inner(p) }
}

func ellipse(cx, cy, rx, ry float64) func(pt) bool {
	return func(p pt) bool {
		dx, dy := (p.x-cx)/rx, (p.y-cy)/ry
		return dx*dx+dy*dy <= 1
	}
}

func poly(pts []pt) func(pt) bool {
	return func(p pt) bool {
		in := false
		for i, j := 0, len(pts)-1; i < len(pts); j, i = i, i+1 {
			if (pts[i].y > p.y) != (pts[j].y > p.y) &&
				p.x < (pts[j].x-pts[i].x)*(p.y-pts[i].y)/(pts[j].y-pts[i].y)+pts[i].x {
				in = !in
			}
		}
		return in
	}
}

func polylineStroke(pts []pt, r float64) func(pt) bool {
	r2 := r * r
	return func(p pt) bool {
		for i := 1; i < len(pts); i++ {
			a, b := pts[i-1], pts[i]
			ax, ay := p.x-a.x, p.y-a.y
			bx, by := b.x-a.x, b.y-a.y
			denom := bx*bx + by*by
			var d2 float64
			if denom == 0 {
				d2 = ax*ax + ay*ay
			} else {
				t := clamp((ax*bx+ay*by)/denom, 0, 1)
				dx, dy := ax-bx*t, ay-by*t
				d2 = dx*dx + dy*dy
			}
			if d2 <= r2 {
				return true
			}
		}
		return false
	}
}

// Curve flattening, endpoints excluded so segments chain without duplicates.

func quad(p0, p1, p2 pt, n int) []pt {
	out := make([]pt, 0, n)
	for i := 1; i <= n; i++ {
		t := float64(i) / float64(n)
		u := 1 - t
		out = append(out, pt{
			u*u*p0.x + 2*u*t*p1.x + t*t*p2.x,
			u*u*p0.y + 2*u*t*p1.y + t*t*p2.y,
		})
	}
	return out
}

func cubic(p0, p1, p2, p3 pt, n int) []pt {
	out := make([]pt, 0, n)
	for i := 1; i <= n; i++ {
		t := float64(i) / float64(n)
		u := 1 - t
		out = append(out, pt{
			u*u*u*p0.x + 3*u*u*t*p1.x + 3*u*t*t*p2.x + t*t*t*p3.x,
			u*u*u*p0.y + 3*u*u*t*p1.y + 3*u*t*t*p2.y + t*t*t*p3.y,
		})
	}
	return out
}

// The bird, on the 256 master grid. Coordinates mirror the SVG masters:
// a plump, upright right-facing white-throated dipper with a closed silhouette,
// broad white throat bib, and jaunty upturned tail.
func bodyPts(smallBill bool) []pt {
	billTip, billTop, billBot := pt{212, 82}, pt{184, 73}, pt{183, 91}
	if smallBill {
		billTip, billTop, billBot = pt{218, 82}, pt{184, 70}, pt{182, 94}
	}
	var p []pt
	p = append(p, billTip)
	p = append(p, quad(billTip, pt{194, billBot.y - 2}, billBot, 10)...)
	p = append(p, cubic(billBot, pt{180, 99}, pt{184, 112}, pt{184, 130}, 16)...)
	p = append(p, cubic(pt{184, 130}, pt{184, 164}, pt{156, 188}, pt{122, 188}, 24)...)
	p = append(p, cubic(pt{122, 188}, pt{92, 188}, pt{74, 168}, pt{71, 144}, 20)...)
	p = append(p, quad(pt{71, 144}, pt{54, 126}, pt{37, 105}, 14)...)
	p = append(p, cubic(pt{37, 105}, pt{32, 98}, pt{39, 89}, pt{47, 93}, 10)...)
	p = append(p, quad(pt{47, 93}, pt{64, 104}, pt{81, 114}, 12)...)
	p = append(p, cubic(pt{81, 114}, pt{92, 98}, pt{108, 86}, pt{114, 74}, 16)...)
	p = append(p, cubic(pt{114, 74}, pt{120, 52}, pt{142, 46}, pt{160, 49}, 20)...)
	p = append(p, cubic(pt{160, 49}, pt{174, 52}, pt{182, 62}, billTop, 14)...)
	p = append(p, quad(billTop, pt{198, billTop.y + 3}, billTip, 10)...)
	return p
}

// Broad white-throated dipper bib flush along the plump front chest.
func bibPts() []pt {
	var p []pt
	p = append(p, pt{183, 91})
	p = append(p, cubic(pt{183, 91}, pt{180, 99}, pt{184, 112}, pt{184, 130}, 16)...)
	p = append(p, cubic(pt{184, 130}, pt{184, 164}, pt{156, 188}, pt{140, 186}, 20)...)
	p = append(p, cubic(pt{140, 186}, pt{122, 174}, pt{117, 146}, pt{125, 120}, 20)...)
	p = append(p, cubic(pt{125, 120}, pt{132, 100}, pt{154, 92}, pt{183, 91}, 18)...)
	return p
}

// Inset bib cutout for single-ink tray cuts so the outer breast stays closed
// even at 16px and under macOS template-image rendering.
func bibInsetPts() []pt {
	var p []pt
	p = append(p, pt{171, 103})
	p = append(p, cubic(pt{171, 103}, pt{174, 120}, pt{172, 152}, pt{144, 173}, 20)...)
	p = append(p, cubic(pt{144, 173}, pt{131, 164}, pt{128, 144}, pt{134, 124}, 18)...)
	p = append(p, cubic(pt{134, 124}, pt{139, 109}, pt{153, 103}, pt{171, 103}, 16)...)
	return p
}

func waterPts() []pt {
	var p []pt
	p = append(p, pt{52, 212})
	p = append(p, cubic(pt{52, 212}, pt{94, 203}, pt{134, 220}, pt{178, 212}, 26)...)
	p = append(p, quad(pt{178, 212}, pt{192, 209}, pt{204, 205}, 12)...)
	return p
}

// Palette anchored on DESIGN.md / cmd/dipper/appearance.go warm monochrome tokens.
var (
	colWuMo      = hexColor(0x23, 0x20, 0x1c, 1)    // light.ink / light.accent (Wu-Mo ink)
	colYaBai     = hexColor(0xf2, 0xef, 0xe9, 1)    // dark.ink (Ya-Bai warm ivory)
	colXuanWhite = hexColor(0xfc, 0xfb, 0xf8, 1)    // light.accentText (pure warm white bib)
	colXuanSand  = hexColor(0xe7, 0xe3, 0xda, 1)    // light.sunken (warm Xuan parchment tile)
	colStream    = hexColor(0xa3, 0x9b, 0x8f, 1)    // quiet warm stone mountain stream
	colTileRim   = hexColor(0x23, 0x20, 0x1c, 0.11) // subtle warm hairline edge
	colCoverBody = hexColor(0x7a, 0x73, 0x68, 1)    // light.subtle (cover fallback plumage)
	colCoverBib  = hexColor(0xb8, 0xb1, 0xa5, 1)    // muted stone bib for cover fallback
)

func hexColor(r, g, b uint8, a float64) [4]float64 {
	return [4]float64{float64(r) / 255, float64(g) / 255, float64(b) / 255, a}
}

type op struct {
	f     func(pt) bool
	col   [4]float64
	erase bool
	xf    affine
}

func appFullOps() []op {
	body := poly(bodyPts(false))
	bib := poly(bibPts())
	x := xfScaleAt(0.99, 124, 118, 126, 114)
	return []op{
		{roundedRect(0, 0, 256, 256, 60), colXuanSand, false, xfID()},
		{roundedRectBorder(0, 0, 256, 256, 60, 2.5), colTileRim, false, xfID()},
		{body, colWuMo, false, x},
		{func(p pt) bool { return body(p) && bib(p) }, colXuanWhite, false, x},
		{ellipse(157, 73, 7.2, 7.2), colXuanWhite, false, x},
		{polylineStroke(waterPts(), 5.0), colStream, false, xfID()},
	}
}

func appSmallOps() []op {
	body := poly(bodyPts(true))
	bib := poly(bibPts())
	x := xfScaleAt(1.15, 124, 118, 126, 127)
	return []op{
		{roundedRect(0, 0, 256, 256, 60), colXuanSand, false, xfID()},
		{roundedRectBorder(0, 0, 256, 256, 60, 3.5), colTileRim, false, xfID()},
		{body, colWuMo, false, x},
		{func(p pt) bool { return body(p) && bib(p) }, colXuanWhite, false, x},
		{ellipse(157, 73, 8.2, 8.2), colXuanWhite, false, x},
	}
}

func appOpsFor(size int) []op {
	if size <= 24 {
		return appSmallOps()
	}
	return appFullOps()
}

func symbolOps() []op {
	body := poly(bodyPts(false))
	bib := poly(bibPts())
	x := xfScaleAt(0.96, 124, 118, 126, 114)
	return []op{
		{body, colCoverBody, false, x},
		{func(p pt) bool { return body(p) && bib(p) }, colCoverBib, false, x},
		{ellipse(157, 73, 7.2, 7.2), colCoverBib, false, x},
		{polylineStroke(waterPts(), 5.0), colCoverBody, false, xfID()},
	}
}

func trayOps(dark bool) []op {
	col := colWuMo
	if dark {
		col = colYaBai
	}
	x := xfScaleAt(1.22, 124, 118, 127, 128)
	return []op{
		{poly(bodyPts(true)), col, false, x},
		{poly(bibInsetPts()), [4]float64{}, true, x},
		{ellipse(157, 73, 9.0, 9.0), [4]float64{}, true, x},
	}
}

// render rasterizes the ops into a size×size image with 4× supersampling
// (capped so the buffer stays under 2048²).
func render(size int, ops []op) *image.NRGBA {
	ss := 4
	if size*ss > 2048 {
		ss = 2048 / size
		if ss < 1 {
			ss = 1
		}
	}
	w := size * ss
	buf := make([][4]float64, w*w)
	inv := make([]affine, len(ops))
	for i, o := range ops {
		inv[i] = o.xf.inv()
	}
	for py := 0; py < w; py++ {
		y := (float64(py) + 0.5) * 256 / float64(w)
		for px := 0; px < w; px++ {
			x := (float64(px) + 0.5) * 256 / float64(w)
			i := py*w + px
			for k, o := range ops {
				if !o.f(inv[k].apply(pt{x, y})) {
					continue
				}
				if o.erase {
					buf[i][3] = 0
					continue
				}
				aD := buf[i][3]
				aS := o.col[3]
				aO := aS + aD*(1-aS)
				if aO > 0 {
					for c := 0; c < 3; c++ {
						buf[i][c] = (o.col[c]*aS + buf[i][c]*aD*(1-aS)) / aO
					}
				}
				buf[i][3] = aO
			}
		}
	}
	out := image.NewNRGBA(image.Rect(0, 0, size, size))
	n := float64(ss * ss)
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var pr, pg, pb, pa float64
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					c := buf[(y*ss+sy)*w+x*ss+sx]
					pr += c[0] * c[3]
					pg += c[1] * c[3]
					pb += c[2] * c[3]
					pa += c[3]
				}
			}
			if pa > 0 {
				pr, pg, pb = pr/pa, pg/pa, pb/pa
			}
			out.SetNRGBA(x, y, color.NRGBA{
				uint8(pr*255 + 0.5), uint8(pg*255 + 0.5), uint8(pb*255 + 0.5),
				uint8(pa / n * 255.5),
			})
		}
	}
	return out
}

func savePNG(path string, size int, ops []op) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	var b bytes.Buffer
	if err := png.Encode(&b, render(size, ops)); err != nil {
		return err
	}
	return os.WriteFile(path, b.Bytes(), 0o644)
}

// saveICO writes a Vista-style ICO: one PNG-embedded image per size.
func saveICO(path string, sizes []int, ops func(int) []op) error {
	var pngs [][]byte
	for _, s := range sizes {
		var b bytes.Buffer
		if err := png.Encode(&b, render(s, ops(s))); err != nil {
			return err
		}
		pngs = append(pngs, b.Bytes())
	}
	var buf bytes.Buffer
	for _, v := range []uint16{0, 1, uint16(len(pngs))} {
		if err := binary.Write(&buf, binary.LittleEndian, v); err != nil {
			return err
		}
	}
	offset := uint32(6 + 16*len(pngs))
	for i, s := range sizes {
		w, h := uint8(s), uint8(s)
		if s >= 256 {
			w, h = 0, 0
		}
		for _, v := range []any{w, h, uint8(0), uint8(0), uint16(1), uint16(32),
			uint32(len(pngs[i])), offset} {
			if err := binary.Write(&buf, binary.LittleEndian, v); err != nil {
				return err
			}
		}
		offset += uint32(len(pngs[i]))
	}
	for _, p := range pngs {
		buf.Write(p)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "gen:", err)
	os.Exit(1)
}

// saveSyso writes a COFF object whose .rsrc section holds the app icon as
// Windows resources (PNG images, Vista-style). Placed in the main package,
// the Go linker embeds it in the executable, which otherwise has no icon at
// all: the window class, the taskbar's fallback and Explorer all read it.
func saveSyso(path, arch string) error {
	var machine, relocType uint16
	switch arch {
	case "amd64":
		machine, relocType = 0x8664, 3 // IMAGE_REL_AMD64_ADDR32NB
	case "arm64":
		machine, relocType = 0xAA64, 2 // IMAGE_REL_ARM64_ADDR32NB
	default:
		return fmt.Errorf("unsupported architecture %q", arch)
	}
	const rtIcon, rtGroupIcon = uint16(3), uint16(14)
	sizes := []int{16, 24, 32, 48, 64, 128, 256}
	res := map[uint16]map[uint16][]byte{rtIcon: {}, rtGroupIcon: {}}
	var group bytes.Buffer
	_ = binary.Write(&group, binary.LittleEndian, [3]uint16{0, 1, uint16(len(sizes))})
	for i, size := range sizes {
		var b bytes.Buffer
		if err := png.Encode(&b, render(size, appOpsFor(size))); err != nil {
			return err
		}
		id := uint16(i + 1)
		res[rtIcon][id] = b.Bytes()
		dim := byte(size)
		if size >= 256 {
			dim = 0
		}
		group.Write([]byte{dim, dim, 0, 0})
		_ = binary.Write(&group, binary.LittleEndian, [2]uint16{1, 32})
		_ = binary.Write(&group, binary.LittleEndian, uint32(len(res[rtIcon][id])))
		_ = binary.Write(&group, binary.LittleEndian, id)
	}
	res[rtGroupIcon][1] = group.Bytes()

	// The resource section: three directory levels (type, id, language),
	// then the data entries, then the data. Data entries hold
	// section-relative offsets; relocations let the linker fix them when it
	// places the section in the executable.
	le := binary.LittleEndian
	dirSize := func(n int) int { return 16 + 8*n }
	types := []uint16{rtIcon, rtGroupIcon}
	entries := 0
	size := dirSize(len(types))
	for _, t := range types {
		size += dirSize(len(res[t])) + len(res[t])*dirSize(1)
		entries += len(res[t])
	}
	entriesAt, dataAt := size, size+16*entries
	raw := make([]byte, dataAt)
	var relocs []uint32
	var data bytes.Buffer
	le.PutUint16(raw[14:], uint16(len(types))) // id entries of the root
	// The root's entries name the types; each type directory's entries
	// name resource ids; each id's one language directory points at its
	// data entry. Every directory is written at its own offset.
	next := dirSize(len(types))
	entry := entriesAt
	for ti, t := range types {
		le.PutUint32(raw[16+8*ti:], uint32(t))
		le.PutUint32(raw[20+8*ti:], uint32(next)|0x80000000)
		le.PutUint16(raw[next+14:], uint16(len(res[t])))
		langDirs := next + dirSize(len(res[t]))
		for id := uint16(1); ; id++ {
			blob, ok := res[t][id]
			if !ok {
				break
			}
			i := int(id - 1)
			langDir := langDirs + dirSize(1)*i
			le.PutUint32(raw[next+16+8*i:], uint32(id))
			le.PutUint32(raw[next+20+8*i:], uint32(langDir)|0x80000000)
			le.PutUint16(raw[langDir+14:], 1)
			le.PutUint32(raw[langDir+16:], 0x0409) // en-US
			le.PutUint32(raw[langDir+20:], uint32(entry))

			for data.Len()%8 != 0 {
				data.WriteByte(0)
			}
			le.PutUint32(raw[entry:], uint32(dataAt+data.Len()))
			le.PutUint32(raw[entry+4:], uint32(len(blob)))
			relocs = append(relocs, uint32(entry))
			entry += 16
			data.Write(blob)
		}
		next = langDirs + dirSize(1)*len(res[t])
	}
	raw = append(raw, data.Bytes()...)
	for len(raw)%4 != 0 {
		raw = append(raw, 0)
	}

	var out bytes.Buffer
	const headerSize, sectionHeaderSize = 20, 40
	rawAt := headerSize + sectionHeaderSize
	relocAt := rawAt + len(raw)
	symbolsAt := relocAt + 10*len(relocs)
	_ = binary.Write(&out, le, struct {
		Machine, Sections                   uint16
		Time, Symbols, SymbolCount          uint32
		OptionalHeaderSize, Characteristics uint16
	}{machine, 1, 0, uint32(symbolsAt), 1, 0, 0})
	_ = binary.Write(&out, le, struct {
		Name                                        [8]byte
		VirtualSize, VirtualAddress, RawSize, RawAt uint32
		RelocAt, LineNumbersAt                      uint32
		Relocs, LineNumbers                         uint16
		Characteristics                             uint32
	}{[8]byte{'.', 'r', 's', 'r', 'c'}, 0, 0, uint32(len(raw)), uint32(rawAt), uint32(relocAt), 0, uint16(len(relocs)), 0, 0x40000040})
	out.Write(raw)
	for _, r := range relocs {
		_ = binary.Write(&out, le, r)         // VirtualAddress
		_ = binary.Write(&out, le, uint32(0)) // symbol 0: the section
		_ = binary.Write(&out, le, relocType)
	}
	out.Write([]byte{'.', 'r', 's', 'r', 'c', 0, 0, 0})
	_ = binary.Write(&out, le, uint32(0)) // Value
	_ = binary.Write(&out, le, uint16(1)) // SectionNumber
	_ = binary.Write(&out, le, uint16(0)) // Type
	out.Write([]byte{3, 0})               // IMAGE_SYM_CLASS_STATIC, no aux symbols
	_ = binary.Write(&out, le, uint32(4)) // the string table: its own size
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, out.Bytes(), 0o644)
}

func atoi(s string) int {
	var n int
	if _, err := fmt.Sscan(s, &n); err != nil || n <= 0 {
		fatal(fmt.Errorf("bad size %q", s))
	}
	return n
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: gen.go app <size> <out.png> | gen.go symbol <size> <out.png> |"+
		" gen.go tray [-dark] <size> <out.png> | gen.go ico <out.ico> |"+
		" gen.go syso <amd64|arm64> <out.syso> | gen.go all <dir>")
	os.Exit(2)
}

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "app":
		if len(os.Args) != 4 {
			usage()
		}
		size := atoi(os.Args[2])
		if err := savePNG(os.Args[3], size, appOpsFor(size)); err != nil {
			fatal(err)
		}
	case "symbol":
		if len(os.Args) != 4 {
			usage()
		}
		if err := savePNG(os.Args[3], atoi(os.Args[2]), symbolOps()); err != nil {
			fatal(err)
		}
	case "tray":
		args := os.Args[2:]
		dark := false
		if len(args) > 0 && args[0] == "-dark" {
			dark = true
			args = args[1:]
		}
		if len(args) != 2 {
			usage()
		}
		if err := savePNG(args[1], atoi(args[0]), trayOps(dark)); err != nil {
			fatal(err)
		}
	case "ico":
		if len(os.Args) != 3 {
			usage()
		}
		if err := saveICO(os.Args[2], []int{16, 24, 32, 48, 64, 128, 256}, appOpsFor); err != nil {
			fatal(err)
		}
	case "syso":
		if len(os.Args) != 4 {
			usage()
		}
		if err := saveSyso(os.Args[3], os.Args[2]); err != nil {
			fatal(err)
		}
	case "all":
		if len(os.Args) != 3 {
			usage()
		}
		dir := os.Args[2]
		jobs := []struct {
			path string
			run  func(string) error
		}{
			{"symbol-512.png", func(p string) error { return savePNG(p, 512, symbolOps()) }},
			{"app-512.png", func(p string) error { return savePNG(p, 512, appFullOps()) }},
			{"app-256.png", func(p string) error { return savePNG(p, 256, appFullOps()) }},
			{"dipper.ico", func(p string) error {
				return saveICO(p, []int{16, 24, 32, 48, 64, 128, 256}, appOpsFor)
			}},
		}
		for _, size := range []int{16, 20, 24, 32} {
			s := size
			jobs = append(jobs,
				struct {
					path string
					run  func(string) error
				}{fmt.Sprintf("tray-%d.png", s), func(p string) error { return savePNG(p, s, trayOps(false)) }},
				struct {
					path string
					run  func(string) error
				}{fmt.Sprintf("tray-dark-%d.png", s), func(p string) error { return savePNG(p, s, trayOps(true)) }},
			)
		}
		for _, j := range jobs {
			if err := j.run(filepath.Join(dir, j.path)); err != nil {
				fatal(err)
			}
			fmt.Println("wrote", filepath.Join(dir, j.path))
		}
	default:
		usage()
	}
}
