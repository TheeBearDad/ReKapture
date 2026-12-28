package main

// The Performance page: one reading per second of every sensor ReKapture
// knows, plus what ReKapture itself is using. Readings are taken only while
// the page is open (see perf_windows.go); history lives in the page.

import (
	"math"
	"strconv"
	"strings"
)

// Num is a reading that may be missing: NaN becomes null in JSON.
type Num float64

func (n Num) MarshalJSON() ([]byte, error) {
	f := float64(n)
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return []byte("null"), nil
	}
	return []byte(strconv.FormatFloat(math.Round(f*10)/10, 'f', -1, 64)), nil
}

var nan = Num(math.NaN())

type PerfGPU struct {
	Name       string `json:"name"`
	Temp       Num    `json:"temp"`       // °C
	Usage      Num    `json:"usage"`      // %
	Clock      Num    `json:"clock"`      // MHz
	MemClock   Num    `json:"memClock"`   // MHz
	Power      Num    `json:"power"`      // W
	PowerLimit Num    `json:"powerLimit"` // W
	VRAMUsed   Num    `json:"vramUsed"`   // GB
	VRAMTotal  Num    `json:"vramTotal"`  // GB
	Fan        Num    `json:"fan"`        // %
	Encoder    Num    `json:"encoder"`    // % of the video encoder (NVENC)
}

type PerfCPU struct {
	Name    string `json:"name"`
	Temp    Num    `json:"temp"`
	Usage   Num    `json:"usage"`
	MaxCore Num    `json:"maxCore"`
	Clock   Num    `json:"clock"`
	Power   Num    `json:"power"`
	Cores   []Num  `json:"cores"` // usage of each logical core, %
}

// PerfPart is one piece of ReKapture: the app, its window, capture, FPS counter.
type PerfPart struct {
	Name  string `json:"name"`
	Count int    `json:"count"` // processes
	CPU   Num    `json:"cpu"`   // % of the whole CPU
	MemMB Num    `json:"memMB"`
}

type PerfSample struct {
	T        int64      `json:"t"` // unix ms
	GPU      PerfGPU    `json:"gpu"`
	CPU      PerfCPU    `json:"cpu"`
	RAMUsed  Num        `json:"ramUsed"`
	RAMTotal Num        `json:"ramTotal"`
	App      PerfPart   `json:"app"` // all of ReKapture
	Parts    []PerfPart `json:"parts"`
	Sensors  string     `json:"sensors"` // hwinfo|lhm|none
}

// CoreLoads is each core's busy share between two readings, in %.
func CoreLoads(prev, cur []CoreTimes) []Num {
	if len(prev) != len(cur) || len(cur) == 0 {
		return nil
	}
	out := make([]Num, len(cur))
	for i := range cur {
		dt := float64(cur[i].Total - prev[i].Total)
		if dt <= 0 || cur[i].Total < prev[i].Total {
			out[i] = 0
			continue
		}
		out[i] = Num(math.Max(0, math.Min(100, 100*float64(cur[i].Busy-prev[i].Busy)/dt)))
	}
	return out
}

// ProcEntry is a running process as the process list gives it.
type ProcEntry struct {
	PID, Parent uint32
	Exe         string
}

// Descendants returns root and every process started by it, directly or
// through others (WebView2's helpers are grandchildren).
func Descendants(procs []ProcEntry, root uint32) []ProcEntry {
	kids := map[uint32][]ProcEntry{}
	var self *ProcEntry
	for i, p := range procs {
		if p.PID == root {
			self = &procs[i]
		} else if p.PID != 0 {
			kids[p.Parent] = append(kids[p.Parent], p)
		}
	}
	if self == nil {
		return nil
	}
	out := []ProcEntry{*self}
	seen := map[uint32]bool{root: true}
	for i := 0; i < len(out); i++ {
		for _, k := range kids[out[i].PID] {
			if !seen[k.PID] { // PIDs get reused; never loop
				seen[k.PID] = true
				out = append(out, k)
			}
		}
	}
	return out
}

// PartOf names the piece of ReKapture a process belongs to.
func PartOf(exe string, self bool) string {
	switch e := strings.ToLower(exe); {
	case self:
		return "ReKapture"
	case e == "msedgewebview2.exe":
		return "App window"
	case e == "ffmpeg.exe":
		return "Capture and encoding"
	case e == "presentmon.exe":
		return "FPS counter"
	}
	return "Other"
}

// PartOrder is the order parts are listed in.
var PartOrder = []string{"ReKapture", "App window", "Capture and encoding", "FPS counter", "Other"}

// ProcUse is one process's CPU time so far and memory.
type ProcUse struct {
	PID   uint32
	Exe   string
	Self  bool
	CPU   uint64 // kernel+user time, 100 ns units
	MemMB float64
}

// SumParts groups processes into parts. CPU % comes from the CPU time used
// since the previous reading (by PID) over the wall time, across all cores.
func SumParts(prev map[uint32]uint64, cur []ProcUse, wall100ns uint64, cores int) (all PerfPart, parts []PerfPart) {
	by := map[string]*PerfPart{}
	all = PerfPart{Name: "ReKapture", CPU: nan}
	haveCPU := prev != nil && wall100ns > 0 && cores > 0
	if haveCPU {
		all.CPU = 0
	}
	for _, p := range cur {
		name := PartOf(p.Exe, p.Self)
		pp := by[name]
		if pp == nil {
			pp = &PerfPart{Name: name, CPU: nan}
			if haveCPU {
				pp.CPU = 0
			}
			by[name] = pp
		}
		pp.Count++
		all.Count++
		pp.MemMB += Num(p.MemMB)
		all.MemMB += Num(p.MemMB)
		if before, ok := prev[p.PID]; haveCPU && ok && p.CPU >= before {
			pct := 100 * float64(p.CPU-before) / float64(wall100ns) / float64(cores)
			pp.CPU += Num(pct)
			all.CPU += Num(pct)
		}
	}
	for _, n := range PartOrder {
		if p := by[n]; p != nil {
			parts = append(parts, *p)
		}
	}
	return all, parts
}
