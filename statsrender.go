package main

// Drawing the performance overlay. The look follows the classic on-screen
// display by default: a big red FPS readout, a frame-time line, and a GPU
// column in green next to a CPU column in blue, with hot values turning
// red. Rows, columns, colors, limits and font are all settings. The
// built-in font is Barlow Semi Condensed (SIL Open Font License,
// fonts/OFL.txt), embedded; other fonts are read from Windows.

import (
	"embed"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

//go:embed fonts/BarlowSemiCondensed-Medium.ttf fonts/BarlowSemiCondensed-SemiBold.ttf fonts/BarlowSemiCondensed-Bold.ttf
var statsFontFS embed.FS

var (
	fontMu    sync.Mutex
	fontFiles = map[string]*opentype.Font{} // "font/weight"
	faces     = map[string]font.Face{}      // "font/weight/size"
)

// loadFont returns one weight of an overlay font: the embedded Barlow, or a
// Windows font read from the Fonts folder. A font that can't be read falls
// back to Barlow. Call with fontMu held.
func loadFont(id, weight string) *opentype.Font {
	key := id + "/" + weight
	if f, ok := fontFiles[key]; ok {
		return f
	}
	var f *opentype.Font
	if p := StatsFontByID(id).file(weight); p != "" && id != "barlow" {
		if b, err := os.ReadFile(p); err == nil {
			f, _ = opentype.Parse(b)
		}
	}
	if f == nil {
		if b, err := statsFontFS.ReadFile("fonts/BarlowSemiCondensed-" + weight + ".ttf"); err == nil {
			f, _ = opentype.Parse(b)
		}
	}
	fontFiles[key] = f
	return f
}

func statsFace(id, weight string, px float64) font.Face {
	key := fmt.Sprintf("%s/%s/%.1f", id, weight, px)
	fontMu.Lock()
	defer fontMu.Unlock()
	if f, ok := faces[key]; ok {
		return f
	}
	ff := loadFont(id, weight)
	if ff == nil {
		return nil
	}
	f, err := opentype.NewFace(ff, &opentype.FaceOptions{Size: px, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return nil
	}
	faces[key] = f
	return f
}

var osdMuted = color.NRGBA{138, 144, 150, 255}

// rgb turns #RRGGBB into a color (white if it can't).
func hexRGB(h string) color.NRGBA {
	var r, g, b uint8
	if _, err := fmt.Sscanf(strings.TrimPrefix(h, "#"), "%02x%02x%02x", &r, &g, &b); err != nil {
		return color.NRGBA{255, 255, 255, 255}
	}
	return color.NRGBA{r, g, b, 255}
}

// The size slider's range, in percent.
const (
	StatsScaleMin = 40
	StatsScaleMax = 300
)

// StatsScale is the size a 2.12/2.13 size setting meant, before DPI scaling.
func StatsScale(size string) float64 {
	switch size {
	case "small":
		return 0.85
	case "large":
		return 1.3
	}
	return 1
}

type osd struct {
	img  *image.RGBA
	k    float64
	font string
	hot  color.NRGBA
}

func (o *osd) px(v float64) int { return int(math.Round(v * o.k)) }

// text draws s with its left edge at x and baseline at y, with a soft
// shadow so it reads over bright scenes even without a background.
func (o *osd) text(s string, x, y int, weight string, size float64, c color.NRGBA) int {
	f := statsFace(o.font, weight, size*o.k)
	if f == nil {
		return 0
	}
	sh := o.px(1)
	if sh < 1 {
		sh = 1
	}
	d := font.Drawer{Dst: o.img, Src: image.NewUniform(color.NRGBA{0, 0, 0, uint8(float64(c.A) * 0.8)}), Face: f,
		Dot: fixed.P(x+sh, y+sh)}
	d.DrawString(s)
	d.Src, d.Dot = image.NewUniform(c), fixed.P(x, y)
	d.DrawString(s)
	return d.Dot.X.Ceil() - x
}

func (o *osd) width(s, weight string, size float64) int {
	f := statsFace(o.font, weight, size*o.k)
	if f == nil {
		return 0
	}
	return font.MeasureString(f, s).Ceil()
}

// value draws a number right-aligned at x and its unit after it.
func (o *osd) value(num, unit string, x, y int, c color.NRGBA) {
	if num == "" {
		o.text("—", x-o.width("—", "SemiBold", 16), y, "SemiBold", 16, osdMuted)
		return
	}
	w := o.width(num, "SemiBold", 16)
	o.text(num, x-w, y, "SemiBold", 16, c)
	if unit != "" {
		o.text(unit, x+o.px(4), y, "Medium", 11.5, dim(c))
	}
}

func dim(c color.NRGBA) color.NRGBA {
	return color.NRGBA{c.R, c.G, c.B, uint8(float64(c.A) * 0.85)}
}

func num(v float64, dec int) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return ""
	}
	return fmt.Sprintf("%.*f", dec, v)
}

func (o *osd) hotColor(v, limit float64, normal color.NRGBA) color.NRGBA {
	if !math.IsNaN(v) && limit > 0 && v >= limit {
		return o.hot
	}
	return normal
}

var statsRowLabels = map[string]string{"clock": "Clock", "temp": "Temp", "power": "Power", "usage": "Usage", "memory": "Memory"}

// RenderStats draws the overlay: its rows top to bottom and its columns
// left to right in the order the settings give, in the chosen font and
// colors. k is the overall scale (size setting times DPI). The result is
// premultiplied RGBA for a per-pixel-alpha window.
func RenderStats(s StatsSample, o StatsOptions, k float64) *image.RGBA {
	if k <= 0 {
		k = 1
	}
	if o.Colors == (StatsPalette{}) {
		o.Colors = DefaultStatsPalette()
	}
	pal := o.Colors.Clean()
	cLabel, cGPU, cCPU, cFPS, cGraph := hexRGB(pal.Label), hexRGB(pal.GPU), hexRGB(pal.CPU), hexRGB(pal.FPS), hexRGB(pal.Graph)
	colColor := map[string]color.NRGBA{"gpu": cGPU, "cpu": cCPU}
	colName := map[string]string{"gpu": s.GPUName, "cpu": s.CPUName}

	// Measure at k=1 so wider fonts get wider columns.
	m := &osd{k: 1, font: o.Font}
	ref := &osd{k: 1, font: "barlow"}
	stretch := 1.0
	if a, b := m.width("0000 MHz 88%", "SemiBold", 16), ref.width("0000 MHz 88%", "SemiBold", 16); a > 0 && b > 0 {
		stretch = math.Max(1, math.Min(1.7, float64(a)/float64(b)))
	}
	pad := 10.0
	var table []string
	for _, r := range o.Rows {
		if statsRowLabels[r] != "" {
			table = append(table, r)
		}
	}
	cols := o.Cols
	if len(table) == 0 {
		cols = nil
	}
	labelW := 66.0 * stretch
	for _, r := range table {
		labelW = math.Max(labelW, float64(m.width(statsRowLabels[r], "Medium", 15))+10)
	}
	numAt := 50 * stretch // where numbers end, from the column's left edge
	colW := map[string]float64{}
	for _, c := range cols {
		w := map[string]float64{"gpu": 100, "cpu": 116}[c] * stretch
		colW[c] = math.Max(w, float64(m.width(colName[c], "SemiBold", 14.5))+16)
	}
	W := pad*2 + labelW
	for _, c := range cols {
		W += colW[c]
	}
	if len(cols) == 0 {
		W = 190 * stretch
		if !o.Title {
			// Just the FPS readout: room for three digits.
			W = pad*2 + float64(m.width("000", "Bold", 30)+m.width("FPS", "SemiBold", 12)+3) + 4
		}
	}
	titleH, graphH, headH, rowH := 30.0, 24.0, 20.0, 20.0
	H := pad
	headDone := false
	for _, r := range o.Rows {
		switch r {
		case "fps":
			H += titleH
		case "graph":
			H += graphH
		default:
			if len(cols) > 0 && statsRowLabels[r] != "" {
				if !headDone {
					H += headH
					headDone = true
				}
				H += rowH
			}
		}
	}
	H += pad * 0.6
	img := image.NewRGBA(image.Rect(0, 0, int(math.Ceil(W*k)), int(math.Ceil(H*k))))
	d := &osd{img: img, k: k, font: o.Font, hot: hexRGB(pal.Hot)}

	if a := float64(o.Opacity) / 100; a > 0 {
		bg := hexRGB(pal.Background)
		bg.A = uint8(a * 255)
		roundRect(img, img.Rect, 7*k, bg)
	}

	colX := map[string]float64{}
	x := pad + labelW
	for _, c := range cols {
		colX[c] = x
		x += colW[c]
	}
	y := pad
	headDone = false
	for _, r := range o.Rows {
		switch r {
		case "fps":
			d.titleRow(s, o.Title, W, pad, y, cLabel, cFPS)
			y += titleH
		case "graph":
			drawFrameGraph(img, image.Rect(d.px(pad), d.px(y+3), d.px(W-pad), d.px(y+graphH-5)), s.Frametimes, cGraph)
			y += graphH
		default:
			if len(cols) == 0 || statsRowLabels[r] == "" {
				continue
			}
			if !headDone {
				for _, c := range cols {
					name := colName[c]
					if name == "" {
						name = "—"
					}
					tw := d.width(name, "SemiBold", 14.5)
					d.text(name, d.px(colX[c]+colW[c]/2-6)-tw/2, d.px(y+15), "SemiBold", 14.5, colColor[c])
				}
				y += headH
				headDone = true
			}
			base := d.px(y + 15)
			d.text(statsRowLabels[r], d.px(pad), base, "Medium", 15, cLabel)
			for _, c := range cols {
				d.cell(s, o, r, c, d.px(colX[c]+numAt), d.px(colX[c]+90*stretch), base, colColor[c])
			}
			y += rowH
		}
	}
	return img
}

// titleRow draws the game name (unless turned off) on the left and the FPS
// readout on the right.
func (d *osd) titleRow(s StatsSample, showTitle bool, W, pad, y float64, cLabel, cFPS color.NRGBA) {
	title := s.Title
	if title == "" {
		title = "—"
	}
	fpsTxt := num(s.FPS, 0)
	fpsW := d.width("— FPS", "SemiBold", 14)
	if fpsTxt != "" {
		fpsW = d.width(fpsTxt, "Bold", 30) + d.width("FPS", "SemiBold", 12) + d.px(3)
	}
	room := d.px(W-pad*2) - fpsW - d.px(10)
	if d.width(title, "Medium", 14) > room {
		rs := []rune(title)
		for len(rs) > 1 && d.width(string(rs)+"…", "Medium", 14) > room {
			rs = rs[:len(rs)-1]
		}
		title = strings.TrimSpace(string(rs)) + "…"
	}
	if showTitle {
		d.text(title, d.px(pad), d.px(y+19), "Medium", 14, cLabel)
	}
	right := d.px(W - pad)
	if fpsTxt != "" {
		fw := d.width("FPS", "SemiBold", 12)
		d.text("FPS", right-fw, d.px(y+13), "SemiBold", 12, cLabel)
		nw := d.width(fpsTxt, "Bold", 30)
		d.text(fpsTxt, right-fw-d.px(3)-nw, d.px(y+25), "Bold", 30, cFPS)
	} else {
		d.text("— FPS", right-fpsW, d.px(y+19), "SemiBold", 14, osdMuted)
	}
}

// cell draws one row's value in one column. vx is where the number ends,
// coreX where the CPU's busiest-core figure ends.
func (d *osd) cell(s StatsSample, o StatsOptions, row, col string, vx, coreX, base int, c color.NRGBA) {
	gpu := col == "gpu"
	pick := func(g, cpu float64) float64 {
		if gpu {
			return g
		}
		return cpu
	}
	switch row {
	case "clock":
		d.value(num(pick(s.GPUClock, s.CPUClock), 0), "MHz", vx, base, c)
	case "temp":
		t, lim := pick(s.GPUTemp, s.CPUTemp), pick(o.HotGPU, o.HotCPU)
		d.value(num(t, 0), "°C", vx, base, d.hotColor(t, lim, c))
	case "power":
		d.value(num(pick(s.GPUPower, s.CPUPower), 0), "W", vx, base, c)
	case "usage":
		d.value(num(pick(s.GPUUsage, s.CPUUsage), 0), "%", vx, base, c)
		if !gpu {
			if mc := num(s.CPUMaxCore, 0); mc != "" { // busiest core
				d.value(mc, "%", coreX, base, d.hotColor(s.CPUMaxCore, o.HotCore, c))
			}
		}
	case "memory":
		used, total := pick(s.GPUMemUsed, s.RAMUsed), pick(s.GPUMemTotal, s.RAMTotal)
		d.value(num(used, 1), "", vx, base, c)
		if t := num(total, 0); t != "" && !math.IsNaN(used) {
			d.text("of "+t+"GB", vx+d.px(4), base, "Medium", 11.5, dim(c))
		}
	}
}

// drawFrameGraph draws recent frame times as a line: flat is smooth, spikes
// are stutters. The scale fits the slowest frame, at least twice the median.
func drawFrameGraph(img *image.RGBA, r image.Rectangle, ft []float64, c color.NRGBA) {
	if r.Dx() < 4 || r.Dy() < 4 {
		return
	}
	// A faint base line.
	for x := r.Min.X; x < r.Max.X; x++ {
		blendPx(img, x, r.Max.Y-1, color.NRGBA{255, 255, 255, 40})
	}
	if len(ft) < 2 {
		return
	}
	sorted := append([]float64(nil), ft...)
	sortFloats(sorted)
	top := math.Max(sorted[len(sorted)-1], sorted[len(sorted)/2]*2)
	if top <= 0 {
		return
	}
	n := len(ft)
	yOf := func(v float64) float64 {
		return float64(r.Max.Y-1) - (v/top)*float64(r.Dy()-2)
	}
	prev := yOf(ft[0])
	for x := r.Min.X; x < r.Max.X; x++ {
		i := (x - r.Min.X) * (n - 1) / max(1, r.Dx()-1)
		cur := yOf(ft[i])
		lo, hi := math.Min(prev, cur), math.Max(prev, cur)
		for y := int(math.Floor(lo - 0.5)); y <= int(math.Ceil(hi+0.5)); y++ {
			// Coverage of a 1.6 px wide stroke around the span.
			dist := 0.0
			fy := float64(y)
			if fy < lo {
				dist = lo - fy
			} else if fy > hi {
				dist = fy - hi
			}
			a := math.Max(0, math.Min(1, 1.3-dist))
			if a > 0 {
				blendPx(img, x, y, color.NRGBA{c.R, c.G, c.B, uint8(float64(c.A) * a)})
			}
		}
		prev = cur
	}
}

func sortFloats(v []float64) {
	for i := 1; i < len(v); i++ {
		for j := i; j > 0 && v[j] < v[j-1]; j-- {
			v[j], v[j-1] = v[j-1], v[j]
		}
	}
}

func blendPx(img *image.RGBA, x, y int, c color.NRGBA) {
	if !image.Pt(x, y).In(img.Rect) {
		return
	}
	a := float64(c.A) / 255
	blendOver(img, x, y, [3]float64{float64(c.R), float64(c.G), float64(c.B)}, a)
}

// roundRect fills r with c, corners rounded by rad (anti-aliased).
func roundRect(img *image.RGBA, r image.Rectangle, rad float64, c color.NRGBA) {
	x0, y0, x1, y1 := float64(r.Min.X), float64(r.Min.Y), float64(r.Max.X), float64(r.Max.Y)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			px, py := float64(x)+0.5, float64(y)+0.5
			dx := math.Max(math.Max(x0+rad-px, px-(x1-rad)), 0)
			dy := math.Max(math.Max(y0+rad-py, py-(y1-rad)), 0)
			cov := 1.0
			if dx > 0 && dy > 0 {
				cov = math.Max(0, math.Min(1, rad-math.Hypot(dx, dy)+0.5))
			}
			if cov > 0 {
				blendPx(img, x, y, color.NRGBA{c.R, c.G, c.B, uint8(float64(c.A) * cov)})
			}
		}
	}
}
