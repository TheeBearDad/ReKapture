package main

// Drawing the performance overlay. The look follows the classic on-screen
// display: a big red FPS readout, a frame-time line, and a GPU column in
// green next to a CPU column in blue, with hot values turning red. Text is
// Barlow Semi Condensed (SIL Open Font License, fonts/OFL.txt), embedded.

import (
	"embed"
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

//go:embed fonts/BarlowSemiCondensed-Medium.ttf fonts/BarlowSemiCondensed-SemiBold.ttf fonts/BarlowSemiCondensed-Bold.ttf
var statsFonts embed.FS

var (
	fontOnce  sync.Once
	fontFiles = map[string]*opentype.Font{}
	faceMu    sync.Mutex
	faces     = map[string]font.Face{}
)

func statsFace(weight string, px float64) font.Face {
	fontOnce.Do(func() {
		for _, w := range []string{"Medium", "SemiBold", "Bold"} {
			b, err := statsFonts.ReadFile("fonts/BarlowSemiCondensed-" + w + ".ttf")
			if err == nil {
				if f, err := opentype.Parse(b); err == nil {
					fontFiles[w] = f
				}
			}
		}
	})
	key := fmt.Sprintf("%s/%.1f", weight, px)
	faceMu.Lock()
	defer faceMu.Unlock()
	if f, ok := faces[key]; ok {
		return f
	}
	f, err := opentype.NewFace(fontFiles[weight], &opentype.FaceOptions{Size: px, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return nil
	}
	faces[key] = f
	return f
}

// Overlay colors.
var (
	osdLabel = color.NRGBA{232, 234, 236, 255}
	osdGPU   = color.NRGBA{140, 203, 46, 255}
	osdCPU   = color.NRGBA{75, 163, 240, 255}
	osdHot   = color.NRGBA{255, 77, 77, 255}
	osdMuted = color.NRGBA{138, 144, 150, 255}
	osdFPS   = color.NRGBA{255, 64, 64, 255}
)

// Hot thresholds: a value at or above these is drawn red.
const (
	hotTempC   = 80
	hotCoreUse = 90
)

// StatsScale is the overlay's size for a size setting, before DPI scaling.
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
	img *image.RGBA
	k   float64
}

func (o *osd) px(v float64) int { return int(math.Round(v * o.k)) }

// text draws s with its left edge at x and baseline at y, with a soft
// shadow so it reads over bright scenes even without a background.
func (o *osd) text(s string, x, y int, weight string, size float64, c color.NRGBA) int {
	f := statsFace(weight, size*o.k)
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
	f := statsFace(weight, size*o.k)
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

func hot(v, limit float64, normal color.NRGBA) color.NRGBA {
	if !math.IsNaN(v) && v >= limit {
		return osdHot
	}
	return normal
}

// RenderStats draws the overlay. k is the overall scale (size setting times
// DPI). The result is premultiplied RGBA for a per-pixel-alpha window.
func RenderStats(s StatsSample, o StatsOptions, k float64) *image.RGBA {
	if k <= 0 {
		k = 1
	}
	pad, labelW, gpuW, cpuW := 10.0, 66.0, 100.0, 116.0
	cols := 0
	if o.GPU {
		cols++
	}
	if o.CPU {
		cols++
	}
	rows := []string{}
	if cols > 0 {
		rows = append(rows, "Clock", "Temp", "Power", "Usage")
	}
	if o.Mem && cols > 0 {
		rows = append(rows, "Memory")
	}
	W := pad*2 + labelW
	if o.GPU {
		W += gpuW
	}
	if o.CPU {
		W += cpuW
	}
	if cols == 0 {
		W = 190 // FPS only
	}
	H := pad
	titleH, graphH, headH, rowH := 30.0, 24.0, 20.0, 20.0
	if o.FPS {
		H += titleH
		if o.Graph {
			H += graphH
		}
	}
	if cols > 0 {
		H += headH + rowH*float64(len(rows))
	}
	H += pad * 0.6
	img := image.NewRGBA(image.Rect(0, 0, int(math.Ceil(W*k)), int(math.Ceil(H*k))))
	d := &osd{img: img, k: k}

	// Background panel.
	if a := float64(o.Opacity) / 100; a > 0 {
		r := 7 * k
		bg := color.NRGBA{14, 16, 18, uint8(a * 255)}
		roundRect(img, img.Rect, r, bg)
	}

	y := pad
	if o.FPS {
		title := s.Title
		if title == "" {
			title = "—"
		}
		fpsTxt := num(s.FPS, 0)
		fpsW := 0
		if fpsTxt != "" {
			fpsW = d.width(fpsTxt, "Bold", 30) + d.width("FPS", "SemiBold", 12) + d.px(3)
		} else {
			fpsW = d.width("— FPS", "SemiBold", 14)
		}
		// Title, shortened to leave room for the FPS readout.
		room := d.px(W-pad*2) - fpsW - d.px(10)
		if d.width(title, "Medium", 14) > room {
			rs := []rune(title)
			for len(rs) > 1 && d.width(string(rs)+"…", "Medium", 14) > room {
				rs = rs[:len(rs)-1]
			}
			title = strings.TrimSpace(string(rs)) + "…"
		}
		d.text(title, d.px(pad), d.px(y+19), "Medium", 14, osdLabel)
		right := d.px(W - pad)
		if fpsTxt != "" {
			fw := d.width("FPS", "SemiBold", 12)
			d.text("FPS", right-fw, d.px(y+13), "SemiBold", 12, osdLabel)
			nw := d.width(fpsTxt, "Bold", 30)
			d.text(fpsTxt, right-fw-d.px(3)-nw, d.px(y+25), "Bold", 30, osdFPS)
		} else {
			w := d.width("— FPS", "SemiBold", 14)
			d.text("— FPS", right-w, d.px(y+19), "SemiBold", 14, osdMuted)
		}
		y += titleH
		if o.Graph {
			drawFrameGraph(img, image.Rect(d.px(pad), d.px(y+3), d.px(W-pad), d.px(y+graphH-5)), s.Frametimes, osdGPU)
			y += graphH
		}
	}
	if cols == 0 {
		return img
	}
	gx := pad + labelW // GPU column start
	cx := gx
	if o.GPU {
		cx += gpuW
	}
	vx := func(col float64) int { return d.px(col + 50) } // numbers end here
	// Column headers, centered over each column.
	head := func(name string, col, w float64, c color.NRGBA) {
		if name == "" {
			name = "—"
		}
		tw := d.width(name, "SemiBold", 14.5)
		d.text(name, d.px(col+w/2-6)-tw/2, d.px(y+15), "SemiBold", 14.5, c)
	}
	if o.GPU {
		head(s.GPUName, gx, gpuW, osdGPU)
	}
	if o.CPU {
		head(s.CPUName, cx, cpuW, osdCPU)
	}
	y += headH
	for _, r := range rows {
		base := d.px(y + 15)
		d.text(r, d.px(pad), base, "Medium", 15, osdLabel)
		switch r {
		case "Clock":
			if o.GPU {
				d.value(num(s.GPUClock, 0), "MHz", vx(gx), base, osdGPU)
			}
			if o.CPU {
				d.value(num(s.CPUClock, 0), "MHz", vx(cx), base, osdCPU)
			}
		case "Temp":
			if o.GPU {
				d.value(num(s.GPUTemp, 0), "°C", vx(gx), base, hot(s.GPUTemp, hotTempC, osdGPU))
			}
			if o.CPU {
				d.value(num(s.CPUTemp, 0), "°C", vx(cx), base, hot(s.CPUTemp, hotTempC, osdCPU))
			}
		case "Power":
			if o.GPU {
				d.value(num(s.GPUPower, 0), "W", vx(gx), base, osdGPU)
			}
			if o.CPU {
				d.value(num(s.CPUPower, 0), "W", vx(cx), base, osdCPU)
			}
		case "Usage":
			if o.GPU {
				d.value(num(s.GPUUsage, 0), "%", vx(gx), base, osdGPU)
			}
			if o.CPU {
				d.value(num(s.CPUUsage, 0), "%", vx(cx), base, osdCPU)
				if mc := num(s.CPUMaxCore, 0); mc != "" { // busiest core
					d.value(mc, "%", d.px(cx+90), base, hot(s.CPUMaxCore, hotCoreUse, osdCPU))
				}
			}
		case "Memory":
			mem := func(used, total float64, col float64, c color.NRGBA) {
				d.value(num(used, 1), "", vx(col), base, c)
				if t := num(total, 0); t != "" && !math.IsNaN(used) {
					d.text("of "+t+"GB", vx(col)+d.px(4), base, "Medium", 11.5, dim(c))
				}
			}
			if o.GPU {
				mem(s.GPUMemUsed, s.GPUMemTotal, gx, osdGPU)
			}
			if o.CPU {
				mem(s.RAMUsed, s.RAMTotal, cx, osdCPU)
			}
		}
		y += rowH
	}
	return img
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
