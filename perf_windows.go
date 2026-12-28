package main

// Reading sensors for the Performance page. Nothing runs until the page asks
// for a reading; the reader stops on its own 3 seconds after the page stops
// asking (another page, the window hidden or minimized), and closes NVML and
// the CPU counters. It never opens a game or any process but ReKapture's own.

import (
	"log"
	"math"
	"os"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var pK32GetProcessMemoryInfo = windows.NewLazySystemDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")

type perfMon struct {
	mu      sync.Mutex
	running bool
	asked   time.Time
	last    *PerfSample
	visible func() bool // the app window is on screen
}

var pm = &perfMon{}

// Sample returns the newest reading (nil until the first one, about a second
// after the page opens) and keeps the reader going.
func (m *perfMon) Sample() *PerfSample {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.asked = time.Now()
	if !m.running {
		m.running = true
		go m.run()
	}
	return m.last
}

func (m *perfMon) wanted() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return time.Since(m.asked) < 3*time.Second
}

func (m *perfMon) run() {
	log.Printf("performance page: reading sensors")
	var nv nvml
	nv.open()
	cpuName := registryCPUName()
	perf := newPerfCounters()
	prevCores := coreTimes()
	prevProcs, prevAt := map[uint32]uint64(nil), time.Now()
	lhmNext := time.Time{}
	t := time.NewTicker(time.Second)
	defer func() {
		t.Stop()
		perf.close()
		nv.close()
		m.mu.Lock()
		m.running, m.last = false, nil
		m.mu.Unlock()
		log.Printf("performance page: stopped reading sensors")
	}()
	for {
		if !m.wanted() {
			return
		}
		if m.visible == nil || m.visible() {
			s := &PerfSample{T: time.Now().UnixMilli(), Sensors: "none"}
			g, _ := nv.read()
			if !nv.ok {
				g = gpuReading{clock: math.NaN(), temp: math.NaN(), power: math.NaN(), usage: math.NaN(), memUsed: math.NaN(), memTotal: math.NaN()}
			}
			x := nv.extra()
			s.GPU = PerfGPU{Name: nv.name, Temp: Num(g.temp), Usage: Num(g.usage), Clock: Num(g.clock), MemClock: Num(x.memClock),
				Power: Num(g.power), PowerLimit: Num(x.powerLimit), VRAMUsed: Num(g.memUsed), VRAMTotal: Num(g.memTotal),
				Fan: Num(x.fan), Encoder: Num(x.encoder)}
			cur := coreTimes()
			total, maxCore := CPULoad(prevCores, cur)
			s.CPU = PerfCPU{Name: ShortCPUName(cpuName), Usage: Num(total), MaxCore: Num(maxCore), Clock: Num(perf.maxClock()),
				Temp: nan, Power: nan, Cores: CoreLoads(prevCores, cur)}
			prevCores = cur
			if temp, power, ok := readHWiNFO(); ok {
				s.CPU.Temp, s.CPU.Power, s.Sensors = Num(temp), Num(power), "hwinfo"
			} else if time.Now().After(lhmNext) {
				if temp, power, ok := readLHM(); ok {
					s.CPU.Temp, s.CPU.Power, s.Sensors = Num(temp), Num(power), "lhm"
				} else {
					lhmNext = time.Now().Add(10 * time.Second)
				}
			}
			used, tot := memoryGB()
			s.RAMUsed, s.RAMTotal = Num(used), Num(tot)
			uses := ownProcesses()
			now := time.Now()
			s.App, s.Parts = SumParts(prevProcs, uses, uint64(now.Sub(prevAt)/100), runtime.NumCPU())
			prevProcs, prevAt = map[uint32]uint64{}, now
			for _, u := range uses {
				prevProcs[u.PID] = u.CPU
			}
			m.mu.Lock()
			m.last = s
			m.mu.Unlock()
		}
		<-t.C
	}
}

// ownProcesses lists ReKapture and every process it started (its window's
// WebView2 helpers, FFmpeg, PresentMon) with CPU time and memory.
func ownProcesses() []ProcUse {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	var procs []ProcEntry
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err := windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		procs = append(procs, ProcEntry{PID: e.ProcessID, Parent: e.ParentProcessID, Exe: windows.UTF16ToString(e.ExeFile[:])})
	}
	windows.CloseHandle(snap)
	self := uint32(os.Getpid())
	var out []ProcUse
	for _, p := range Descendants(procs, self) {
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, p.PID)
		if err != nil {
			continue
		}
		u := ProcUse{PID: p.PID, Exe: p.Exe, Self: p.PID == self}
		var c, x, k, us windows.Filetime
		if windows.GetProcessTimes(h, &c, &x, &k, &us) == nil {
			u.CPU = ft(k) + ft(us)
		}
		var mc struct {
			Cb, PageFaultCount                                      uint32
			PeakWorkingSet, WorkingSet, QPP, QP, QPNP, QNP, PF, PPF uintptr
			Private                                                 uintptr
		}
		mc.Cb = uint32(unsafe.Sizeof(mc))
		if r, _, _ := pK32GetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&mc)), uintptr(mc.Cb)); r != 0 {
			u.MemMB = float64(mc.Private) / (1 << 20)
		}
		windows.CloseHandle(h)
		out = append(out, u)
	}
	return out
}

func ft(f windows.Filetime) uint64 { return uint64(f.HighDateTime)<<32 | uint64(f.LowDateTime) }
