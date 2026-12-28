package main

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func TestPerfJSON(t *testing.T) {
	b, err := json.Marshal(PerfSample{GPU: PerfGPU{Temp: 51.26, Usage: nan, Fan: Num(math.Inf(1))}, CPU: PerfCPU{Cores: []Num{12.04, nan}}})
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{`"temp":51.3`, `"usage":null`, `"fan":null`, `"cores":[12,null]`} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s in %s", want, s)
		}
	}
}

func TestCoreLoads(t *testing.T) {
	prev := []CoreTimes{{100, 1000}, {0, 1000}, {500, 1000}}
	cur := []CoreTimes{{600, 2000}, {0, 2000}, {400, 900}} // the last one went backwards
	got := CoreLoads(prev, cur)
	if len(got) != 3 || got[0] != 50 || got[1] != 0 || got[2] != 0 {
		t.Errorf("%v", got)
	}
	if CoreLoads(prev, cur[:2]) != nil || CoreLoads(nil, nil) != nil {
		t.Error("mismatched readings should give nothing")
	}
}

func TestDescendants(t *testing.T) {
	procs := []ProcEntry{
		{1, 0, "explorer.exe"}, {10, 1, "ReKapture.exe"}, {11, 10, "msedgewebview2.exe"},
		{12, 11, "msedgewebview2.exe"}, {13, 10, "ffmpeg.exe"}, {14, 1, "game.exe"},
		{15, 13, "conhost.exe"}, {20, 20, "loop.exe"}, {21, 22, "a.exe"}, {22, 21, "b.exe"},
	}
	var names []string
	for _, p := range Descendants(procs, 10) {
		names = append(names, p.Exe)
	}
	if strings.Join(names, ",") != "ReKapture.exe,msedgewebview2.exe,ffmpeg.exe,msedgewebview2.exe,conhost.exe" {
		t.Errorf("%v", names)
	}
	if Descendants(procs, 99) != nil {
		t.Error("missing root")
	}
	if len(Descendants(procs, 21)) != 2 { // a PID cycle doesn't hang
		t.Error("cycle")
	}
}

func TestSumParts(t *testing.T) {
	uses := []ProcUse{
		{PID: 10, Exe: "ReKapture.exe", Self: true, CPU: 3_000_000, MemMB: 40},
		{PID: 11, Exe: "msedgewebview2.exe", CPU: 1_000_000, MemMB: 90},
		{PID: 12, Exe: "MSEdgeWebView2.exe", CPU: 1_000_000, MemMB: 60},
		{PID: 13, Exe: "ffmpeg.exe", CPU: 9_000_000, MemMB: 300},
		{PID: 15, Exe: "conhost.exe", CPU: 0, MemMB: 5},
	}
	// First reading: memory only, CPU unknown.
	all, parts := SumParts(nil, uses, 10_000_000, 8)
	if !math.IsNaN(float64(all.CPU)) || all.MemMB != 495 || all.Count != 5 || len(parts) != 4 {
		t.Fatalf("first %+v %+v", all, parts)
	}
	order := []string{}
	for _, p := range parts {
		order = append(order, p.Name)
	}
	if strings.Join(order, ",") != "ReKapture,App window,Capture and encoding,Other" {
		t.Errorf("order %v", order)
	}
	// One second later (10M × 100 ns) on 8 cores.
	prev := map[uint32]uint64{10: 2_000_000, 11: 1_000_000, 12: 200_000, 13: 1_000_000, 99: 5}
	all, parts = SumParts(prev, uses, 10_000_000, 8)
	near := func(a Num, b float64) bool { return math.Abs(float64(a)-b) < 1e-9 }
	// ReKapture 1M/10M/8 = 1.25%; window 0.8M → 1%; ffmpeg 8M → 10%; conhost new: 0.
	if !near(parts[0].CPU, 1.25) || !near(parts[1].CPU, 1) || parts[1].Count != 2 || !near(parts[2].CPU, 10) || !near(parts[3].CPU, 0) {
		t.Errorf("parts %+v", parts)
	}
	if !near(all.CPU, 12.25) {
		t.Errorf("all %v", all.CPU)
	}
	if p := PartOf("PresentMon.exe", false); p != "FPS counter" {
		t.Error(p)
	}
}
