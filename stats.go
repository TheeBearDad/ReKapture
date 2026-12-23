package main

// The performance overlay: FPS, frame times, and GPU / CPU / memory use,
// shown in a corner over the game. Nothing here touches the game:
//   - FPS comes from Intel PresentMon, which reads the frame events Windows
//     already logs (Event Tracing for Windows). No injection, no hooks.
//   - GPU numbers come from NVIDIA's NVML library, installed with the driver.
//   - CPU use, clock and memory come from Windows' own counters.
//   - CPU temperature and power need a hardware driver, so ReKapture reads
//     them from HWiNFO or LibreHardwareMonitor when one of those is running
//     instead of installing one itself.
// This file holds the parts that don't need Windows; stats_windows.go
// collects the numbers and shows the overlay.

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// StatsSample is one reading of everything the overlay shows. Missing
// values are NaN.
type StatsSample struct {
	Title      string    // game name
	FPS        float64   // frames per second, NaN when unknown
	Frametimes []float64 // recent frame times in ms, oldest first

	GPUName                 string
	GPUClock, GPUTemp       float64 // MHz, °C
	GPUPower, GPUUsage      float64 // W, %
	GPUMemUsed, GPUMemTotal float64 // GB

	CPUName            string
	CPUClock, CPUTemp  float64 // MHz, °C
	CPUPower, CPUUsage float64 // W, %
	CPUMaxCore         float64 // busiest core, %
	RAMUsed, RAMTotal  float64 // GB
}

// DemoStats is the sample the settings page previews: believable numbers,
// with this PC's GPU and CPU names when known.
func DemoStats(gpu, cpu string) StatsSample {
	s := NoStats()
	s.Title, s.FPS = "Your game", 144
	for i := 0; i < graphFrames; i++ {
		v := 6.9 + 0.35*math.Sin(float64(i)/4)
		if i == 74 {
			v = 14 // a stutter, so the graph shows what it's for
		}
		s.Frametimes = append(s.Frametimes, v)
	}
	if gpu == "" {
		gpu = "RTX 5080"
	}
	if cpu == "" {
		cpu = "i9-14900K"
	}
	s.GPUName, s.GPUClock, s.GPUTemp, s.GPUPower, s.GPUUsage, s.GPUMemUsed, s.GPUMemTotal = gpu, 2670, 61, 286, 97, 10.1, 16
	s.CPUName, s.CPUClock, s.CPUTemp, s.CPUPower, s.CPUUsage, s.CPUMaxCore, s.RAMUsed, s.RAMTotal = cpu, 5501, 72, 142, 18, 64, 20.4, 32
	return s
}

// NoStats is a sample with every value missing.
func NoStats() StatsSample {
	n := math.NaN()
	return StatsSample{FPS: n, GPUClock: n, GPUTemp: n, GPUPower: n, GPUUsage: n, GPUMemUsed: n, GPUMemTotal: n,
		CPUClock: n, CPUTemp: n, CPUPower: n, CPUUsage: n, CPUMaxCore: n, RAMUsed: n, RAMTotal: n}
}

// StatsOptions is what the overlay needs from the settings.
type StatsOptions struct {
	Enabled       bool
	Corner        string   // tl|tr|bl|br
	Scale         float64  // overall size (1 = 100%), before DPI
	Opacity       int      // background, 0..100
	Rows          []string // shown rows, top to bottom
	Cols          []string // shown columns, left to right
	Font          string   // StatsFonts id
	Colors        StatsPalette
	HotGPU        float64 // °C
	HotCPU        float64 // °C
	HotCore       float64 // %
	Title         bool    // game name next to FPS
	When          string  // games|always
	InClips       bool
	HideAntiCheat bool
}

func StatsOptionsOf(s Settings) StatsOptions {
	normalizeStatsLayout(&s) // rows and columns filled in
	s.StatsFont = StatsFontByID(s.StatsFont).ID
	return StatsOptions{Enabled: s.StatsEnabled, Corner: s.StatsCorner, Scale: statsScaleOf(s), Opacity: s.StatsOpacity,
		Rows: visible(s.StatsRows), Cols: visible(s.StatsColumns), Font: s.StatsFont, Colors: s.StatsColors,
		HotGPU: float64(s.StatsHotGPU), HotCPU: float64(s.StatsHotCPU), HotCore: float64(s.StatsHotCore), Title: s.StatsTitle,
		When: s.StatsWhen, InClips: s.StatsInClips, HideAntiCheat: s.StatsHideAntiCheat}
}

// statsScaleOf is the overall size: the slider, or a 2.12 size if unset.
func statsScaleOf(s Settings) float64 {
	if s.StatsScale == 0 {
		return StatsScale(s.StatsSize)
	}
	return float64(clamp(s.StatsScale, StatsScaleMin, StatsScaleMax)) / 100
}

// Shows reports whether a row or column is on.
func (o StatsOptions) Shows(id string) bool { return has(o.Rows, id) || has(o.Cols, id) }

// NeedsFPS reports whether frames must be counted (the FPS readout or graph).
func (o StatsOptions) NeedsFPS() bool { return o.Shows("fps") || o.Shows("graph") }

// ---------- names ----------

var (
	cpuNoise = regexp.MustCompile(`(?i)\((r|tm)\)|\bcpu\b|@.*$|\bprocessor\b|\d+-core|\bwith radeon.*$`)
	spaces   = regexp.MustCompile(`\s+`)
)

// ShortCPUName turns "Intel(R) Core(TM) i9-14900K" into "i9-14900K" and
// "AMD Ryzen 7 7800X3D 8-Core Processor" into "Ryzen 7 7800X3D".
func ShortCPUName(n string) string {
	n = cpuNoise.ReplaceAllString(n, " ")
	n = spaces.ReplaceAllString(strings.TrimSpace(n), " ")
	n = regexp.MustCompile(`(?i)^\d+(st|nd|rd|th) gen\s+`).ReplaceAllString(n, "")
	n = strings.Replace(n, "Intel Core Ultra ", "Ultra ", 1)
	for _, p := range []string{"Intel Core ", "Intel ", "AMD "} {
		n = strings.Replace(n, p, "", 1)
	}
	return n
}

// ShortGPUName turns "NVIDIA GeForce RTX 5080" into "RTX 5080".
func ShortGPUName(n string) string {
	n = strings.TrimSpace(n)
	for _, p := range []string{"NVIDIA GeForce ", "NVIDIA ", "GeForce "} {
		if strings.HasPrefix(n, p) {
			return strings.TrimPrefix(n, p)
		}
	}
	return n
}

// ---------- FPS from PresentMon ----------

// PresentMonArgs runs the PresentMon console app as a quiet, light FPS
// source: CSV on stdout, no GPU or input tracking (fewer events), its own
// trace session (replacing one left over from a crash).
func PresentMonArgs() []string {
	return []string{"--output_stdout", "--no_console_stats", "--no_track_gpu", "--no_track_input",
		"--session_name", "ReKaptureFPS", "--stop_existing_session",
		"--exclude", "dwm.exe", "--exclude", "ReKapture.exe", "--exclude", "ffmpeg.exe"}
}

// PresentMonCSV reads PresentMon's CSV, one line at a time. Columns are found
// by name, so both 2.x ("MsBetweenPresents", "PresentRuntime") and 1.x
// ("msBetweenPresents", "Runtime") output work.
type PresentMonCSV struct {
	pid, app, ms, rt int
	ready            bool
}

// Frame is one presented frame.
type Frame struct {
	PID     uint32
	App     string
	Runtime string
	Ms      float64 // time since this process's previous frame
}

// Line parses one line; ok is false for the header and unusable lines.
func (c *PresentMonCSV) Line(line string) (f Frame, ok bool) {
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return f, false
	}
	cols := strings.Split(line, ",")
	if !c.ready || strings.EqualFold(cols[0], "Application") {
		c.pid, c.app, c.ms, c.rt = -1, -1, -1, -1
		for i, h := range cols {
			switch strings.ToLower(strings.TrimSpace(h)) {
			case "processid":
				c.pid = i
			case "application":
				c.app = i
			case "msbetweenpresents":
				c.ms = i
			case "presentruntime", "runtime":
				c.rt = i
			}
		}
		c.ready = c.pid >= 0 && c.ms >= 0
		return f, false
	}
	if c.pid >= len(cols) || c.ms >= len(cols) {
		return f, false
	}
	pid, err := strconv.ParseUint(strings.TrimSpace(cols[c.pid]), 10, 32)
	if err != nil {
		return f, false
	}
	ms, err := strconv.ParseFloat(strings.TrimSpace(cols[c.ms]), 64)
	if err != nil || ms <= 0 || ms > 5000 || math.IsNaN(ms) {
		return f, false
	}
	f = Frame{PID: uint32(pid), Ms: ms}
	if c.app >= 0 && c.app < len(cols) {
		f.App = cols[c.app]
	}
	if c.rt >= 0 && c.rt < len(cols) {
		f.Runtime = cols[c.rt]
	}
	return f, true
}

// FrameTracker keeps recent frames per process.
type FrameTracker struct {
	mu   sync.Mutex
	pids map[uint32]*pidFrames
}

type pidFrames struct {
	at  []time.Time
	ms  []float64
	app string
}

const (
	frameKeep   = 2 * time.Second
	graphFrames = 120
)

func NewFrameTracker() *FrameTracker { return &FrameTracker{pids: map[uint32]*pidFrames{}} }

// Add records a frame seen at now.
func (t *FrameTracker) Add(f Frame, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	p := t.pids[f.PID]
	if p == nil {
		if len(t.pids) > 64 { // drop processes that stopped presenting
			for id, q := range t.pids {
				if len(q.at) == 0 || now.Sub(q.at[len(q.at)-1]) > 10*time.Second {
					delete(t.pids, id)
				}
			}
		}
		p = &pidFrames{}
		t.pids[f.PID] = p
	}
	p.app = f.App
	p.at = append(p.at, now)
	p.ms = append(p.ms, f.Ms)
	// Keep the last 2 s for the rate, and at least the graph's worth of times.
	cut := 0
	for cut < len(p.at)-graphFrames && now.Sub(p.at[cut]) > frameKeep {
		cut++
	}
	if cut > 0 {
		p.at, p.ms = append(p.at[:0:0], p.at[cut:]...), append(p.ms[:0:0], p.ms[cut:]...)
	}
}

// FPS returns a process's frame rate over the last second (NaN if it hasn't
// presented lately) and its recent frame times for the graph.
func (t *FrameTracker) FPS(pid uint32, now time.Time) (float64, []float64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	p := t.pids[pid]
	if p == nil || len(p.at) == 0 || now.Sub(p.at[len(p.at)-1]) > 1500*time.Millisecond {
		return math.NaN(), nil
	}
	sum, n := 0.0, 0
	for i := len(p.ms) - 1; i >= 0 && sum < 1000; i-- {
		sum += p.ms[i]
		n++
	}
	g := p.ms
	if len(g) > graphFrames {
		g = g[len(g)-graphFrames:]
	}
	if n < 2 || sum <= 0 {
		return math.NaN(), append([]float64(nil), g...)
	}
	return float64(n) * 1000 / sum, append([]float64(nil), g...)
}

// Presenting reports whether a process showed frames in the last 2 seconds.
func (t *FrameTracker) Presenting(pid uint32, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	p := t.pids[pid]
	return p != nil && len(p.at) > 0 && now.Sub(p.at[len(p.at)-1]) < 2*time.Second
}

// PresentMonProblem turns PresentMon's error output into what's wrong:
// "permission" when Windows refused the trace session, else "error".
func PresentMonProblem(out string) string {
	l := strings.ToLower(out)
	for _, w := range []string{"access denied", "access is denied", "administrator", "administrative", "elevat", "performance log users", "0x80070005"} {
		if strings.Contains(l, w) {
			return "permission"
		}
	}
	return "error"
}

// ---------- CPU temperature and power from HWiNFO ----------

// HWiNFO's shared memory ("Global\HWiNFO_SENS_SM2"), from its SDK: a packed
// header, then sensor and reading arrays whose offsets and element sizes the
// header gives.
const (
	hwinfoSignature = 0x53695748 // "HWiS"
	hwinfoTemp      = 1
	hwinfoPower     = 5
)

// ParseHWiNFO finds the CPU package temperature and power in a copy of
// HWiNFO's shared memory. Each is NaN when not found.
func ParseHWiNFO(b []byte) (temp, power float64, ok bool) {
	temp, power = math.NaN(), math.NaN()
	if len(b) < 44 || binary.LittleEndian.Uint32(b[0:]) != hwinfoSignature {
		return temp, power, false
	}
	off := int(binary.LittleEndian.Uint32(b[32:]))
	size := int(binary.LittleEndian.Uint32(b[36:]))
	n := int(binary.LittleEndian.Uint32(b[40:]))
	if size < 316 || n <= 0 || n > 10000 {
		return temp, power, false
	}
	str := func(p []byte) string {
		if i := strings.IndexByte(string(p), 0); i >= 0 {
			p = p[:i]
		}
		return strings.TrimSpace(string(p))
	}
	tRank, pRank := 99, 99
	for i := 0; i < n; i++ {
		e := off + i*size
		if e+316 > len(b) {
			break
		}
		r := b[e : e+size]
		typ := binary.LittleEndian.Uint32(r[0:])
		orig, user := str(r[12:140]), str(r[140:268]) // user = renamed in HWiNFO
		best := func(want []string) int { return min(rankLabel(orig, want), rankLabel(user, want)) }
		v := math.Float64frombits(binary.LittleEndian.Uint64(r[284:]))
		if math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		switch typ {
		case hwinfoTemp:
			if k := best(cpuTempLabels); k < tRank && v > 0 && v < 150 {
				tRank, temp = k, v
			}
		case hwinfoPower:
			if k := best(cpuPowerLabels); k < pRank && v >= 0 && v < 1500 {
				pRank, power = k, v
			}
		}
	}
	return temp, power, true
}

// Sensor names, best first: Intel, AMD, then fallbacks.
var (
	cpuTempLabels  = []string{"cpu package", "cpu (tctl/tdie)", "cpu die (average)", "core (tctl/tdie)", "package", "core max"}
	cpuPowerLabels = []string{"cpu package power", "cpu package", "cpu ppt", "package power", "package"}
)

func rankLabel(l string, want []string) int {
	l = strings.ToLower(strings.TrimSpace(l))
	for i, w := range want {
		if l == w {
			return i
		}
	}
	return 99
}

// ---------- CPU temperature and power from LibreHardwareMonitor ----------

// LibreHardwareMonitor's "Remote web server" (Options) serves its sensor tree
// at http://localhost:8085/data.json.
const LHMDataURL = "http://127.0.0.1:8085/data.json"

type lhmNode struct {
	Text     string    `json:"Text"`
	Value    string    `json:"Value"`
	ImageURL string    `json:"ImageURL"`
	SensorID string    `json:"SensorId"`
	Type     string    `json:"Type"`
	Children []lhmNode `json:"Children"`
}

// ParseLHM finds the CPU package temperature and power in data.json.
func ParseLHM(data []byte) (temp, power float64, ok bool) {
	temp, power = math.NaN(), math.NaN()
	var root lhmNode
	if json.Unmarshal(data, &root) != nil {
		return temp, power, false
	}
	tRank, pRank := 99, 99
	var walk func(n lhmNode, inCPU bool, group string)
	walk = func(n lhmNode, inCPU bool, group string) {
		img := strings.ToLower(n.ImageURL)
		id := strings.ToLower(n.SensorID)
		if strings.Contains(img, "cpu") || strings.HasPrefix(id, "/intelcpu") || strings.HasPrefix(id, "/amdcpu") {
			inCPU = true
		}
		switch strings.ToLower(n.Text) {
		case "temperatures", "powers":
			group = strings.ToLower(n.Text)
		}
		kind := strings.ToLower(n.Type)
		if kind == "" {
			kind = map[string]string{"temperatures": "temperature", "powers": "power"}[group]
		}
		if inCPU && len(n.Children) == 0 && n.Value != "" {
			v := leadingFloat(n.Value)
			switch kind {
			case "temperature":
				if k := rankLabel(n.Text, cpuTempLabels); k < tRank && v > 0 && v < 150 {
					tRank, temp = k, v
				}
			case "power":
				if k := rankLabel(n.Text, cpuPowerLabels); k < pRank && v >= 0 && v < 1500 {
					pRank, power = k, v
				}
			}
		}
		for _, c := range n.Children {
			walk(c, inCPU, group)
		}
	}
	walk(root, false, "")
	return temp, power, true
}

// leadingFloat reads "82,5 °C" or "142.0 W" (either decimal mark).
func leadingFloat(s string) float64 {
	s = strings.TrimSpace(s)
	end := 0
	for end < len(s) && (s[end] >= '0' && s[end] <= '9' || s[end] == '.' || s[end] == ',' || (end == 0 && s[end] == '-')) {
		end++
	}
	v, err := strconv.ParseFloat(strings.ReplaceAll(s[:end], ",", "."), 64)
	if err != nil {
		return math.NaN()
	}
	return v
}

// ---------- CPU load ----------

// CoreTimes is one core's busy and total time since boot.
type CoreTimes struct{ Busy, Total uint64 }

// CPULoad works out total and busiest-core use between two readings.
func CPULoad(prev, cur []CoreTimes) (total, maxCore float64) {
	if len(prev) != len(cur) || len(cur) == 0 {
		return math.NaN(), math.NaN()
	}
	var b, t uint64
	maxCore = 0
	for i := range cur {
		db, dt := cur[i].Busy-prev[i].Busy, cur[i].Total-prev[i].Total
		if cur[i].Busy < prev[i].Busy || cur[i].Total < prev[i].Total || dt == 0 {
			continue
		}
		b += db
		t += dt
		maxCore = math.Max(maxCore, 100*float64(db)/float64(dt))
	}
	if t == 0 {
		return math.NaN(), math.NaN()
	}
	return 100 * float64(b) / float64(t), math.Min(maxCore, 100)
}

// MaxClock is the fastest core's effective clock: each core's "% Processor
// Performance" (above 100 when boosting) times the base frequency.
func MaxClock(baseMHz float64, perf []float64) float64 {
	if baseMHz <= 0 || len(perf) == 0 {
		return math.NaN()
	}
	sort.Float64s(perf)
	return baseMHz * perf[len(perf)-1] / 100
}
