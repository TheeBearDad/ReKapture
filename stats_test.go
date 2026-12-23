package main

import (
	"encoding/binary"
	"encoding/json"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func sampleLikeRTSS() StatsSample {
	s := NoStats()
	s.Title, s.FPS = "Cyberpunk 2077", 30
	for i := 0; i < 120; i++ {
		v := 33.3 + 1.5*math.Sin(float64(i)/5)
		if i == 70 || i == 100 {
			v = 60 // stutters
		}
		s.Frametimes = append(s.Frametimes, v)
	}
	s.GPUName, s.GPUClock, s.GPUTemp, s.GPUPower, s.GPUUsage, s.GPUMemUsed, s.GPUMemTotal = "RTX 5080", 2670, 51, 126, 66, 10.1, 16
	s.CPUName, s.CPUClock, s.CPUTemp, s.CPUPower, s.CPUUsage, s.CPUMaxCore, s.RAMUsed, s.RAMTotal = "i9-14900K", 5501, 82, 142, 18, 93, 20.4, 32
	return s
}

func TestRenderStats(t *testing.T) {
	out := os.Getenv("GL_ICON_OUT")
	all := StatsOptionsOf(DefaultSettings("/v"))
	cases := map[string]struct {
		s StatsSample
		o StatsOptions
		k float64
	}{
		"full":  {sampleLikeRTSS(), all, 1},
		"large": {sampleLikeRTSS(), all, 1.3 * 1.5},
		"nosensor": {func() StatsSample {
			s := sampleLikeRTSS()
			s.CPUTemp, s.CPUPower, s.FPS, s.Frametimes = math.NaN(), math.NaN(), math.NaN(), nil
			return s
		}(), all, 1},
		"fpsonly": {sampleLikeRTSS(), func() StatsOptions { o := all; o.Rows = []string{"fps", "graph"}; return o }(), 1},
		"gpuonly": {sampleLikeRTSS(), func() StatsOptions {
			o := all
			o.Cols = []string{"gpu"}
			o.Rows = []string{"fps", "clock", "temp", "power", "usage", "memory"}
			o.Opacity = 0
			return o
		}(), 1},
		"medium":        {sampleLikeRTSS(), layoutOpts("medium"), 1},
		"notitle":       {sampleLikeRTSS(), func() StatsOptions { o := all; o.Title = false; return o }(), 1},
		"simplenotitle": {sampleLikeRTSS(), func() StatsOptions { o := layoutOpts("simple"); o.Title = false; return o }(), 1},
		"simple":        {sampleLikeRTSS(), layoutOpts("simple"), 1},
		"custom": {sampleLikeRTSS(), func() StatsOptions {
			s := DefaultSettings("/v")
			s.StatsLayout = "custom"
			s.StatsRows = []StatsItem{{"usage", true}, {"temp", true}, {"fps", true}, {"graph", true}, {"clock", false}}
			s.StatsColumns = []StatsItem{{"cpu", true}, {"gpu", true}}
			s.StatsColors = StatsPalette{GPU: "#FFB020", CPU: "#C77DFF", FPS: "#FFFFFF", Graph: "#FFB020", Hot: "#00E5FF"}
			s.StatsHotCPU, s.StatsHotCore = 70, 95
			return StatsOptionsOf(s)
		}(), 1},
		"longname": {func() StatsSample {
			s := sampleLikeRTSS()
			s.Title = "The Elder Scrolls V: Skyrim Special Edition"
			s.FPS = 144
			return s
		}(), all, 1},
	}
	sizes := map[string][2]int{}
	for name, c := range cases {
		img := RenderStats(c.s, c.o, c.k)
		b := img.Bounds()
		if b.Dx() < 80 || b.Dy() < 30 {
			t.Errorf("%s: tiny %v", name, b)
		}
		for i := 0; i < len(img.Pix); i += 4 {
			if img.Pix[i] > img.Pix[i+3] || img.Pix[i+1] > img.Pix[i+3] || img.Pix[i+2] > img.Pix[i+3] {
				t.Fatalf("%s: not premultiplied", name)
			}
		}
		sizes[name] = [2]int{b.Dx(), b.Dy()}
		if out != "" {
			f, _ := os.Create(filepath.Join(out, "stats-"+name+".png"))
			png.Encode(f, img)
			f.Close()
		}
	}
	if sizes["fpsonly"][1] >= sizes["full"][1] || sizes["gpuonly"][0] >= sizes["full"][0] || sizes["large"][0] <= sizes["full"][0] {
		t.Errorf("sizes don't follow the options: %v", sizes)
	}
	// Text actually drawn (not a blank panel): count bright pixels.
	img := RenderStats(sampleLikeRTSS(), all, 1)
	bright := 0
	for i := 0; i < len(img.Pix); i += 4 {
		if img.Pix[i]+img.Pix[i+1]/2 > 200 {
			bright++
		}
	}
	if bright < 300 {
		t.Errorf("only %d bright pixels: text missing?", bright)
	}
}

func TestShortNames(t *testing.T) {
	for in, want := range map[string]string{
		"Intel(R) Core(TM) i9-14900K":                     "i9-14900K",
		"13th Gen Intel(R) Core(TM) i7-13700K":            "i7-13700K",
		"Intel(R) Core(TM) Ultra 9 285K":                  "Ultra 9 285K",
		"AMD Ryzen 7 7800X3D 8-Core Processor":            "Ryzen 7 7800X3D",
		"AMD Ryzen 9 5900X 12-Core Processor            ": "Ryzen 9 5900X",
		"Intel(R) Core(TM) i7-8700 CPU @ 3.20GHz":         "i7-8700",
	} {
		if got := ShortCPUName(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
	if ShortGPUName("NVIDIA GeForce RTX 5080") != "RTX 5080" || ShortGPUName("NVIDIA RTX A4000") != "RTX A4000" {
		t.Error("gpu names")
	}
}

func TestPresentMonCSV(t *testing.T) {
	var c PresentMonCSV
	v2 := []string{
		"Application,ProcessID,SwapChainAddress,PresentRuntime,SyncInterval,PresentFlags,AllowsTearing,PresentMode,CPUStartTime,MsBetweenSimulationStart,MsBetweenPresents,MsBetweenDisplayChange",
		"Cyberpunk2077.exe,4242,0x000001,DXGI,0,0,1,Hardware: Independent Flip,1000.5,NA,16.6,16.7",
		"Cyberpunk2077.exe,4242,0x000001,DXGI,0,0,1,Hardware: Independent Flip,1017.1,NA,NA,16.7",
		"garbage",
	}
	var got []Frame
	for _, l := range v2 {
		if f, ok := c.Line(l + "\r\n"); ok {
			got = append(got, f)
		}
	}
	if len(got) != 1 || got[0].PID != 4242 || got[0].Ms != 16.6 || got[0].Runtime != "DXGI" || got[0].App != "Cyberpunk2077.exe" {
		t.Errorf("v2: %+v", got)
	}
	var c1 PresentMonCSV
	c1.Line("Application,ProcessID,SwapChainAddress,Runtime,SyncInterval,PresentFlags,Dropped,TimeInSeconds,msInPresentAPI,msBetweenPresents")
	if f, ok := c1.Line("game.exe,7,0x1,D3D9,1,0,0,1.5,0.2,6.94"); !ok || f.Ms != 6.94 || f.Runtime != "D3D9" {
		t.Errorf("v1: %+v %v", f, ok)
	}
}

func TestFrameTracker(t *testing.T) {
	ft := NewFrameTracker()
	t0 := time.Now()
	at := t0
	for i := 0; i < 300; i++ { // 144 fps for ~2 s
		at = at.Add(time.Second / 144)
		ft.Add(Frame{PID: 1, Ms: 1000.0 / 144}, at)
	}
	fps, g := ft.FPS(1, at)
	if math.Abs(fps-144) > 2 || len(g) != graphFrames {
		t.Errorf("fps %.1f, %d graph points", fps, len(g))
	}
	if !ft.Presenting(1, at) || ft.Presenting(2, at) {
		t.Error("presenting")
	}
	if f, _ := ft.FPS(1, at.Add(2*time.Second)); !math.IsNaN(f) {
		t.Errorf("stale fps should be NaN, got %.1f", f)
	}
	if f, _ := ft.FPS(99, at); !math.IsNaN(f) {
		t.Error("unknown pid")
	}
	ft.mu.Lock()
	n := len(ft.pids[1].at)
	ft.mu.Unlock()
	if n > 300 || n < graphFrames {
		t.Errorf("kept %d frames", n)
	}
}

func TestPresentMonProblem(t *testing.T) {
	if PresentMonProblem("error: failed to start trace session: access denied.\nPresentMon requires either administrative privileges or to be run by a user in the \"Performance Log Users\" user group.") != "permission" {
		t.Error("permission")
	}
	if PresentMonProblem(`       PresentMon requires either administrative privileges or to be run by a user in the
       "Performance Log Users" user group.  View the readme for more details.`) != "permission" {
		t.Error("PresentMon 2.6 wording")
	}
	if PresentMonProblem("error: something else") != "error" {
		t.Error("other")
	}
}

// hwinfoBuffer builds HWiNFO shared memory the way its SDK lays it out.
func hwinfoBuffer(readings []struct {
	typ        uint32
	orig, user string
	v          float64
}) []byte {
	const hdr, size = 48, 316 + 8 // a newer, bigger element: extra bytes are skipped
	b := make([]byte, hdr+len(readings)*size)
	le := binary.LittleEndian
	le.PutUint32(b[0:], hwinfoSignature)
	le.PutUint32(b[4:], 2)
	le.PutUint32(b[32:], hdr)
	le.PutUint32(b[36:], size)
	le.PutUint32(b[40:], uint32(len(readings)))
	for i, r := range readings {
		e := b[hdr+i*size:]
		le.PutUint32(e[0:], r.typ)
		copy(e[12:140], r.orig)
		copy(e[140:268], r.user)
		le.PutUint64(e[284:], math.Float64bits(r.v))
	}
	return b
}

func TestParseHWiNFO(t *testing.T) {
	b := hwinfoBuffer([]struct {
		typ        uint32
		orig, user string
		v          float64
	}{
		{1, "Core Max", "Core Max", 88},
		{1, "CPU Package", "CPU Package", 82},
		{5, "IA Cores Power", "IA Cores Power", 120},
		{5, "CPU Package Power", "CPU Package Power", 142.4},
		{1, "GPU Temperature", "GPU Temperature", 51},
	})
	temp, power, ok := ParseHWiNFO(b)
	if !ok || temp != 82 || power != 142.4 {
		t.Errorf("intel: %v %v %v", temp, power, ok)
	}
	amd := hwinfoBuffer([]struct {
		typ        uint32
		orig, user string
		v          float64
	}{
		{1, "CPU (Tctl/Tdie)", "CPU Temp", 71.5}, // renamed by the user
		{5, "CPU Package Power", "", 88},
	})
	if temp, power, _ := ParseHWiNFO(amd); temp != 71.5 || power != 88 {
		t.Errorf("amd: %v %v", temp, power)
	}
	dead := hwinfoBuffer(nil)
	binary.LittleEndian.PutUint32(dead[0:], 0x44414544) // "DEAD": shared memory switched off
	if _, _, ok := ParseHWiNFO(dead); ok {
		t.Error("inactive shared memory accepted")
	}
	if _, _, ok := ParseHWiNFO(b[:20]); ok {
		t.Error("short buffer accepted")
	}
	if temp, power, ok := ParseHWiNFO(b[:48+316*2]); !ok || !math.IsNaN(power) || temp != 88 {
		t.Errorf("truncated: %v %v %v", temp, power, ok) // only the first readings fit: Core Max as fallback
	}
}

func TestParseLHM(t *testing.T) {
	data := `{"id":0,"Text":"Sensor","Children":[{"id":1,"Text":"DESKTOP","Children":[
	  {"id":2,"Text":"Intel Core i9-14900K","ImageURL":"images_icon/cpu.png","Children":[
	    {"id":3,"Text":"Temperatures","Children":[
	      {"id":4,"Text":"CPU Core #1","Value":"79.0 °C","Type":"Temperature","SensorId":"/intelcpu/0/temperature/0","Children":[]},
	      {"id":5,"Text":"CPU Package","Value":"82,0 °C","Type":"Temperature","SensorId":"/intelcpu/0/temperature/24","Children":[]}]},
	    {"id":6,"Text":"Powers","Children":[
	      {"id":7,"Text":"CPU Package","Value":"142.3 W","Type":"Power","SensorId":"/intelcpu/0/power/0","Children":[]}]}]},
	  {"id":8,"Text":"NVIDIA GeForce RTX 5080","ImageURL":"images_icon/nvidia.png","Children":[
	    {"id":9,"Text":"Temperatures","Children":[{"id":10,"Text":"GPU Core","Value":"51.0 °C","Children":[]}]}]}]}]}`
	temp, power, ok := ParseLHM([]byte(data))
	if !ok || temp != 82 || power != 142.3 {
		t.Errorf("got %v %v %v", temp, power, ok)
	}
	if _, _, ok := ParseLHM([]byte("not json")); ok {
		t.Error("bad json accepted")
	}
}

func TestCPULoadAndClock(t *testing.T) {
	prev := []CoreTimes{{100, 1000}, {100, 1000}, {100, 1000}, {100, 1000}}
	cur := []CoreTimes{{200, 2000}, {130, 2000}, {130, 2000}, {1030, 2000}} // core 4 at 93%
	total, maxCore := CPULoad(prev, cur)
	if math.Abs(total-27.25) > 0.01 || math.Abs(maxCore-93) > 0.01 {
		t.Errorf("load %.2f max %.2f", total, maxCore)
	}
	if tt, _ := CPULoad(prev, prev); !math.IsNaN(tt) {
		t.Error("no time passed should be NaN")
	}
	if c := MaxClock(3200, []float64{150, 171.9, 120}); math.Abs(c-5500.8) > 0.1 {
		t.Errorf("clock %.1f", c)
	}
	if !math.IsNaN(MaxClock(0, []float64{100})) {
		t.Error("no base clock")
	}
}

func TestStatsSettings(t *testing.T) {
	d := DefaultSettings("/v")
	o := StatsOptionsOf(d)
	if o.Enabled || o.Corner != "tl" || strings.Join(o.Rows, ",") != "fps,graph,clock,temp,power,usage,memory" ||
		strings.Join(o.Cols, ",") != "gpu,cpu" || o.Font != "barlow" || o.Colors != DefaultStatsPalette() ||
		o.HotGPU != 80 || o.HotCPU != 80 || o.HotCore != 90 || o.When != "games" || o.InClips || !o.HideAntiCheat {
		t.Errorf("defaults %+v", o)
	}
	if HotkeyString(d.HotkeyStats) != "Alt+Shift+S" {
		t.Errorf("hotkey %s", HotkeyString(d.HotkeyStats))
	}
	s := d
	s.StatsCorner, s.StatsSize, s.StatsWhen, s.StatsOpacity = "middle", "huge", "sometimes", 400
	s.Normalize(d)
	if s.StatsCorner != "tl" || s.StatsSize != "medium" || s.StatsWhen != "games" || s.StatsOpacity != 100 {
		t.Errorf("cleanup %+v", StatsOptionsOf(s))
	}
	if !strings.Contains(strings.Join(PresentMonArgs(), " "), "--output_stdout --no_console_stats") {
		t.Error("presentmon args")
	}
}

func layoutOpts(name string) StatsOptions {
	s := DefaultSettings("/v")
	s.StatsLayout = name
	return StatsOptionsOf(s)
}

func TestStatsLayouts(t *testing.T) {
	for name, want := range map[string]string{"detailed": "fps,graph,clock,temp,power,usage,memory", "medium": "fps,temp,usage", "simple": "fps"} {
		if got := strings.Join(layoutOpts(name).Rows, ","); got != want {
			t.Errorf("%s rows %s", name, got)
		}
	}
	// A ready-made layout keeps the user's order.
	s := DefaultSettings("/v")
	s.StatsLayout = "medium"
	s.StatsRows = []StatsItem{{"usage", false}, {"fps", false}, {"temp", false}}
	s.Normalize(DefaultSettings("/v"))
	if got := strings.Join(visible(s.StatsRows), ","); got != "usage,fps,temp" || len(s.StatsRows) != len(StatsRowIDs) {
		t.Errorf("order %s %+v", got, s.StatsRows)
	}
	// Custom with nothing on still shows FPS; junk and duplicates go.
	s.StatsLayout = "custom"
	s.StatsRows = []StatsItem{{"temp", false}, {"bogus", true}, {"temp", true}}
	s.StatsColumns = []StatsItem{{"cpu", true}, {"cpu", false}}
	s.Normalize(DefaultSettings("/v"))
	if got := strings.Join(visible(s.StatsRows), ","); got != "fps" || s.StatsRows[0].ID != "temp" {
		t.Errorf("empty custom %+v", s.StatsRows)
	}
	if len(s.StatsColumns) != 2 || s.StatsColumns[0] != (StatsItem{"cpu", true}) || s.StatsColumns[1].ID != "gpu" {
		t.Errorf("columns %+v", s.StatsColumns)
	}
	if DetectStatsLayout(s.StatsRows, s.StatsColumns) != "custom" {
		t.Error("detect custom")
	}
	// Carry-over from 2.12: memory and graph were off.
	var old Settings
	json.Unmarshal([]byte(`{"statsFps":true,"statsGraph":false,"statsGpu":true,"statsCpu":true,"statsMemory":false}`), &old)
	old.StatsLayout = "detailed" // what loading over the defaults leaves
	old.Normalize(DefaultSettings("/v"))
	if got := strings.Join(visible(old.StatsRows), ","); got != "fps,clock,temp,power,usage" || old.StatsLayout != "custom" {
		t.Errorf("2.12 carry-over %s %s", got, old.StatsLayout)
	}
	var plain Settings
	json.Unmarshal([]byte(`{"statsFps":true,"statsGraph":true,"statsGpu":true,"statsCpu":true,"statsMemory":true}`), &plain)
	plain.StatsLayout = "detailed"
	plain.Normalize(DefaultSettings("/v"))
	if plain.StatsLayout != "detailed" {
		t.Errorf("2.12 default -> %s", plain.StatsLayout)
	}
	// Colors, limits, font cleaned.
	s.StatsColors = StatsPalette{GPU: "red", CPU: "#abcdef"}
	s.StatsHotGPU, s.StatsHotCPU, s.StatsHotCore, s.StatsFont = 500, 0, 3, "comic"
	s.Normalize(DefaultSettings("/v"))
	if s.StatsColors.GPU != "#8CCB2E" || s.StatsColors.CPU != "#ABCDEF" || s.StatsHotGPU != 120 || s.StatsHotCPU != 80 || s.StatsHotCore != 10 || s.StatsFont != "barlow" {
		t.Errorf("cleanup %+v %d %d %d %s", s.StatsColors, s.StatsHotGPU, s.StatsHotCPU, s.StatsHotCore, s.StatsFont)
	}
	if !layoutOpts("simple").NeedsFPS() {
		t.Error("simple needs fps")
	}
	o := layoutOpts("detailed")
	o.Rows = []string{"temp"}
	if o.NeedsFPS() {
		t.Error("temp only needs no fps")
	}
}

func TestStatsFonts(t *testing.T) {
	dir := t.TempDir()
	old := SystemFontsDir
	defer func() { SystemFontsDir = old }()
	SystemFontsDir = dir
	if got := AvailableStatsFonts(); len(got) != 1 || got[0].ID != "barlow" {
		t.Errorf("no windows fonts: %+v", got)
	}
	src := "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf"
	b, err := os.ReadFile(src)
	if err != nil {
		t.Skip("no test font")
	}
	for _, n := range []string{"verdana.ttf", "verdanab.ttf"} {
		os.WriteFile(filepath.Join(dir, n), b, 0o644)
	}
	os.WriteFile(filepath.Join(dir, "arial.ttf"), []byte("not a font"), 0o644)
	ids := []string{}
	for _, f := range AvailableStatsFonts() {
		ids = append(ids, f.ID)
	}
	if strings.Join(ids, ",") != "barlow,arial,verdana" {
		t.Errorf("fonts %v", ids)
	}
	wide := layoutOpts("detailed")
	wide.Font = "verdana"
	broken := wide
	broken.Font = "arial" // unreadable: falls back to the built-in font
	a := RenderStats(sampleLikeRTSS(), all(), 1).Bounds()
	v := RenderStats(sampleLikeRTSS(), wide, 1).Bounds()
	br := RenderStats(sampleLikeRTSS(), broken, 1).Bounds()
	if v.Dx() <= a.Dx() {
		t.Errorf("wide font should widen: %v vs %v", v, a)
	}
	if br != a {
		t.Errorf("broken font %v vs %v", br, a)
	}
	if out := os.Getenv("GL_ICON_OUT"); out != "" {
		f, _ := os.Create(filepath.Join(out, "stats-verdana.png"))
		png.Encode(f, RenderStats(sampleLikeRTSS(), wide, 1))
		f.Close()
	}
}

func all() StatsOptions { return StatsOptionsOf(DefaultSettings("/v")) }

func TestStatsTitle(t *testing.T) {
	if !all().Title {
		t.Error("title should default on")
	}
	old := DefaultSettings("/v") // a 2.13.0 settings file has no statsTitle: stays on
	json.Unmarshal([]byte(`{"statsLayout":"simple"}`), &old)
	if !StatsOptionsOf(old).Title {
		t.Error("missing statsTitle should stay on")
	}
	on, off := layoutOpts("simple"), layoutOpts("simple")
	off.Title = false
	a, b := RenderStats(sampleLikeRTSS(), on, 1), RenderStats(sampleLikeRTSS(), off, 1)
	if b.Bounds().Dx() >= a.Bounds().Dx() {
		t.Errorf("simple without the name should be narrower: %v vs %v", b.Bounds(), a.Bounds())
	}
	// With the table, the width stays and the name's area is empty.
	full, bare := all(), all()
	bare.Title = false
	f, n := RenderStats(sampleLikeRTSS(), full, 1), RenderStats(sampleLikeRTSS(), bare, 1)
	if f.Bounds() != n.Bounds() {
		t.Errorf("sizes %v %v", f.Bounds(), n.Bounds())
	}
	ink := func(img *image.RGBA) (sum int) {
		for y := 12; y < 34; y++ {
			for x := 10; x < 90; x++ {
				if img.Pix[img.PixOffset(x, y)] > 150 {
					sum++
				}
			}
		}
		return
	}
	if ink(f) == 0 || ink(n) != 0 {
		t.Errorf("name ink %d / %d", ink(f), ink(n))
	}
}

func TestStatsScale(t *testing.T) {
	if all().Scale != 1 {
		t.Errorf("default scale %v", all().Scale)
	}
	for size, want := range map[string]int{"small": 85, "medium": 100, "large": 130} {
		old := DefaultSettings("/v")
		json.Unmarshal([]byte(`{"statsSize":"`+size+`","statsScale":0}`), &old)
		old.Normalize(DefaultSettings("/v"))
		if old.StatsScale != want {
			t.Errorf("%s -> %d", size, old.StatsScale)
		}
	}
	s := DefaultSettings("/v")
	for in, want := range map[int]int{5: StatsScaleMin, 999: StatsScaleMax, 175: 175} {
		s.StatsScale = in
		s.Normalize(DefaultSettings("/v"))
		if s.StatsScale != want {
			t.Errorf("%d -> %d", in, s.StatsScale)
		}
	}
	o := all()
	tiny := RenderStats(sampleLikeRTSS(), o, float64(StatsScaleMin)/100).Bounds()
	huge := RenderStats(sampleLikeRTSS(), o, float64(StatsScaleMax)/100).Bounds()
	base := RenderStats(sampleLikeRTSS(), o, 1).Bounds()
	if tiny.Dx() >= base.Dx()/2 || huge.Dx() < base.Dx()*5/2 {
		t.Errorf("tiny %v base %v huge %v", tiny, base, huge)
	}
	if out := os.Getenv("GL_ICON_OUT"); out != "" {
		for name, k := range map[string]float64{"tiny": 0.4, "huge": 3} {
			f, _ := os.Create(filepath.Join(out, "stats-scale-"+name+".png"))
			png.Encode(f, RenderStats(sampleLikeRTSS(), o, k))
			f.Close()
		}
	}
}
