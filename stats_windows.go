//go:build windows

package main

import (
	"bufio"
	"fmt"
	"image"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func init() {
	if win := os.Getenv("WINDIR"); win != "" {
		SystemFontsDir = filepath.Join(win, "Fonts")
	}
}

// The performance overlay's window and data collection. Nothing here opens
// the game process or loads a driver: FPS comes from PresentMon (Windows
// event tracing), GPU numbers from NVIDIA's NVML, CPU and memory from
// Windows counters, and CPU temperature and power from HWiNFO's shared
// memory or LibreHardwareMonitor's web server when one of them is running.

const (
	statsTimerID = 0x5747
	statsTickMs  = 250
)

var (
	pdh                          = windows.NewLazySystemDLL("pdh.dll")
	pPdhOpenQueryW               = pdh.NewProc("PdhOpenQueryW")
	pPdhAddEnglishCounterW       = pdh.NewProc("PdhAddEnglishCounterW")
	pPdhCollectQueryData         = pdh.NewProc("PdhCollectQueryData")
	pPdhGetFormattedCounterValue = pdh.NewProc("PdhGetFormattedCounterValue")
	pPdhGetFormattedCounterArray = pdh.NewProc("PdhGetFormattedCounterArrayW")
	pNtQuerySystemInformation    = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtQuerySystemInformation")
	pGlobalMemoryStatusEx        = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")
	pOpenFileMappingW            = windows.NewLazySystemDLL("kernel32.dll").NewProc("OpenFileMappingW")
)

// FPS counter states shown in the app.
const (
	fpsOff        = "off"        // overlay or FPS turned off
	fpsStarting   = "starting"   // PresentMon starting
	fpsOK         = "ok"         // counting frames
	fpsPermission = "permission" // Windows refused: not in Performance Log Users yet
	fpsSignOut    = "signout"    // added to the group; needs a sign-out to take effect
	fpsMissing    = "missing"    // PresentMon.exe isn't next to ReKapture
	fpsError      = "error"      // PresentMon stopped for another reason
)

// StatsInfo is what the settings page shows about the overlay's sources.
type StatsInfo struct {
	FPS     string `json:"fps"`     // one of the fps* states
	Detail  string `json:"detail"`  // the last PresentMon error line, if any
	Sensors string `json:"sensors"` // hwinfo | lhm | none
	GPU     string `json:"gpu"`
	CPU     string `json:"cpu"`
}

type statsWin struct {
	host, tickMs uintptr // timer pacing, UI thread
	mu           sync.Mutex
	opts         StatsOptions
	sample       StatsSample
	info         StatsInfo
	granted      bool // added to Performance Log Users this session

	frames     *FrameTracker
	foreground func() ForegroundApp
	onInfo     func(StatsInfo)
	onToggle   func(on bool)

	// collector
	running bool
	stop    chan struct{}
	pm      *exec.Cmd

	// UI thread only
	hwnd      uintptr
	visible   bool
	inClips   bool
	drawnKey  string
	topmostAt time.Time
}

var sw = &statsWin{frames: NewFrameTracker()}

// start begins the overlay's repaint timer on the host window (UI thread).
func (w *statsWin) start(host uintptr) {
	registerClass("ReKaptureStats", syscall.NewCallback(func(h, m, wp, lp uintptr) uintptr {
		if m == wmMouseActivate {
			return 3 // MA_NOACTIVATE
		}
		r, _, _ := pDefWindowProcW.Call(h, m, wp, lp)
		return r
	}), 0)
	w.host = host
	pace(host, statsTimerID, &w.tickMs, statsTickMs)
}

// Apply takes new settings. Safe from any goroutine.
func (w *statsWin) Apply(s Settings) {
	w.mu.Lock()
	w.opts = StatsOptionsOf(s)
	want, wantFPS := w.opts.Enabled, w.opts.NeedsFPS()
	run := w.running
	w.mu.Unlock()
	if want && !run {
		w.mu.Lock()
		w.running = true
		w.stop = make(chan struct{})
		stop := w.stop
		w.mu.Unlock()
		go w.collect(stop)
		go w.runPresentMon(stop)
	} else if want && !wantFPS {
		w.mu.Lock()
		if w.pm != nil && w.pm.Process != nil {
			w.pm.Process.Kill() // FPS turned off: stop counting frames
		}
		w.mu.Unlock()
	} else if !want && run {
		w.mu.Lock()
		w.running = false
		close(w.stop)
		if w.pm != nil && w.pm.Process != nil {
			w.pm.Process.Kill()
		}
		w.info.FPS = fpsOff
		w.mu.Unlock()
		w.pushInfo()
	}
}

// Info is the overlay's current state for the settings page.
func (w *statsWin) Info() StatsInfo {
	w.mu.Lock()
	defer w.mu.Unlock()
	i := w.info
	if !w.opts.Enabled {
		i.FPS = fpsOff
	}
	return i
}

func (w *statsWin) setInfo(f func(i *StatsInfo)) {
	w.mu.Lock()
	old := w.info
	f(&w.info)
	changed := old != w.info
	w.mu.Unlock()
	if changed {
		w.pushInfo()
	}
}

func (w *statsWin) pushInfo() {
	if w.onInfo != nil {
		w.onInfo(w.Info())
	}
}

// ---------- hardware readings ----------

func (w *statsWin) collect(stop chan struct{}) {
	var nv nvml
	nv.open()
	defer nv.close()
	cpuName := ShortCPUName(registryCPUName())
	perf := newPerfCounters()
	defer perf.close()
	prevCores := coreTimes()
	lhmNext := time.Time{}
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		s := NoStats()
		s.CPUName = cpuName
		if g, ok := nv.read(); ok {
			s.GPUName, s.GPUClock, s.GPUTemp, s.GPUPower, s.GPUUsage, s.GPUMemUsed, s.GPUMemTotal =
				g.name, g.clock, g.temp, g.power, g.usage, g.memUsed, g.memTotal
		}
		cur := coreTimes()
		s.CPUUsage, s.CPUMaxCore = CPULoad(prevCores, cur)
		prevCores = cur
		s.CPUClock = perf.maxClock()
		s.RAMUsed, s.RAMTotal = memoryGB()

		sensors := "none"
		if temp, power, ok := readHWiNFO(); ok {
			s.CPUTemp, s.CPUPower, sensors = temp, power, "hwinfo"
		} else if time.Now().After(lhmNext) {
			if temp, power, ok := readLHM(); ok {
				s.CPUTemp, s.CPUPower, sensors = temp, power, "lhm"
			} else {
				lhmNext = time.Now().Add(10 * time.Second) // not running: look again later
			}
		}
		w.mu.Lock()
		keepFPS := w.sample.Title
		w.sample = s
		w.sample.Title = keepFPS
		w.mu.Unlock()
		w.setInfo(func(i *StatsInfo) { i.Sensors, i.GPU, i.CPU = sensors, s.GPUName, s.CPUName })
	}
}

// nvml reads the NVIDIA GPU through nvml.dll, which comes with the driver.
type nvml struct {
	ok                            bool
	dev                           uintptr
	name                          string
	temp, clock, power, util, mem *windows.LazyProc
	fan, enc, limit               *windows.LazyProc // used by the Performance page
	shutdown                      *windows.LazyProc
}

// close ends this NVML session (NVML counts them, so the overlay and the
// Performance page can each have one).
func (n *nvml) close() {
	if n.ok {
		n.shutdown.Call()
		n.ok = false
	}
}

type gpuReading struct {
	name                                         string
	clock, temp, power, usage, memUsed, memTotal float64
}

// gpuExtra is what the Performance page shows beyond the overlay.
type gpuExtra struct{ memClock, powerLimit, fan, encoder float64 }

func (n *nvml) extra() gpuExtra {
	nan := math.NaN()
	x := gpuExtra{nan, nan, nan, nan}
	if !n.ok {
		return x
	}
	var v, period uint32
	if r, _, _ := n.clock.Call(n.dev, 2 /*MEM*/, uintptr(unsafe.Pointer(&v))); r == 0 {
		x.memClock = float64(v)
	}
	if n.limit == nil || n.fan == nil || n.enc == nil {
		return x
	}
	if r, _, _ := n.limit.Call(n.dev, uintptr(unsafe.Pointer(&v))); r == 0 && v > 0 {
		x.powerLimit = float64(v) / 1000
	}
	if r, _, _ := n.fan.Call(n.dev, uintptr(unsafe.Pointer(&v))); r == 0 {
		x.fan = float64(v)
	}
	if r, _, _ := n.enc.Call(n.dev, uintptr(unsafe.Pointer(&v)), uintptr(unsafe.Pointer(&period))); r == 0 {
		x.encoder = float64(v)
	}
	return x
}

func (n *nvml) open() {
	var dll *windows.LazyDLL
	for _, p := range []string{filepath.Join(os.Getenv("SystemRoot"), "System32", "nvml.dll"),
		filepath.Join(os.Getenv("ProgramFiles"), "NVIDIA Corporation", "NVSMI", "nvml.dll")} {
		if _, err := os.Stat(p); err == nil {
			dll = windows.NewLazyDLL(p)
			break
		}
	}
	if dll == nil || dll.Load() != nil {
		log.Printf("stats: nvml.dll not found; GPU numbers won't show")
		return
	}
	if r, _, _ := dll.NewProc("nvmlInit_v2").Call(); r != 0 {
		log.Printf("stats: nvmlInit failed (%d)", r)
		return
	}
	if r, _, _ := dll.NewProc("nvmlDeviceGetHandleByIndex_v2").Call(0, uintptr(unsafe.Pointer(&n.dev))); r != 0 {
		return
	}
	buf := make([]byte, 96)
	dll.NewProc("nvmlDeviceGetName").Call(n.dev, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	n.name = ShortGPUName(strings.TrimRight(string(buf), "\x00"))
	n.temp, n.clock, n.power = dll.NewProc("nvmlDeviceGetTemperature"), dll.NewProc("nvmlDeviceGetClockInfo"), dll.NewProc("nvmlDeviceGetPowerUsage")
	n.util, n.mem = dll.NewProc("nvmlDeviceGetUtilizationRates"), dll.NewProc("nvmlDeviceGetMemoryInfo")
	n.fan, n.enc, n.limit = dll.NewProc("nvmlDeviceGetFanSpeed"), dll.NewProc("nvmlDeviceGetEncoderUtilization"), dll.NewProc("nvmlDeviceGetEnforcedPowerLimit")
	for _, p := range []**windows.LazyProc{&n.fan, &n.enc, &n.limit} {
		if (*p).Find() != nil { // an old driver: that reading stays empty
			*p = nil
		}
	}
	n.shutdown = dll.NewProc("nvmlShutdown")
	n.ok = true
	log.Printf("stats: reading %s through NVML", n.name)
}

func (n *nvml) read() (g gpuReading, ok bool) {
	if !n.ok {
		return g, false
	}
	nan := math.NaN()
	g = gpuReading{name: n.name, clock: nan, temp: nan, power: nan, usage: nan, memUsed: nan, memTotal: nan}
	var v uint32
	if r, _, _ := n.temp.Call(n.dev, 0 /*GPU*/, uintptr(unsafe.Pointer(&v))); r == 0 {
		g.temp = float64(v)
	}
	if r, _, _ := n.clock.Call(n.dev, 0 /*GRAPHICS*/, uintptr(unsafe.Pointer(&v))); r == 0 {
		g.clock = float64(v)
	}
	if r, _, _ := n.power.Call(n.dev, uintptr(unsafe.Pointer(&v))); r == 0 {
		g.power = float64(v) / 1000
	}
	var u struct{ GPU, Mem uint32 }
	if r, _, _ := n.util.Call(n.dev, uintptr(unsafe.Pointer(&u))); r == 0 {
		g.usage = float64(u.GPU)
	}
	var m struct{ Total, Free, Used uint64 }
	if r, _, _ := n.mem.Call(n.dev, uintptr(unsafe.Pointer(&m))); r == 0 && m.Total > 0 {
		g.memUsed, g.memTotal = float64(m.Used)/(1<<30), float64(m.Total)/(1<<30)
	}
	return g, true
}

func registryCPUName() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\CentralProcessor\0`, registry.QUERY_VALUE)
	if err != nil {
		return "CPU"
	}
	defer k.Close()
	v, _, err := k.GetStringValue("ProcessorNameString")
	if err != nil || strings.TrimSpace(v) == "" {
		return "CPU"
	}
	return v
}

// coreTimes reads each core's busy and total time (SystemProcessorPerformanceInformation).
func coreTimes() []CoreTimes {
	type info struct {
		Idle, Kernel, User, Dpc, Interrupt int64
		Count                              uint32
		_                                  uint32
	}
	buf := make([]info, 512)
	var ret uint32
	r, _, _ := pNtQuerySystemInformation.Call(8, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))*unsafe.Sizeof(buf[0]), uintptr(unsafe.Pointer(&ret)))
	if r != 0 {
		return nil
	}
	n := int(uintptr(ret) / unsafe.Sizeof(buf[0]))
	out := make([]CoreTimes, n)
	for i := 0; i < n; i++ {
		total := uint64(buf[i].Kernel + buf[i].User) // kernel time includes idle
		out[i] = CoreTimes{Busy: total - uint64(buf[i].Idle), Total: total}
	}
	return out
}

func memoryGB() (used, total float64) {
	var m struct {
		Length, Load                                uint32
		TotalPhys, AvailPhys, TotalPage, AvailPage  uint64
		TotalVirtual, AvailVirtual, AvailExtVirtual uint64
	}
	m.Length = uint32(unsafe.Sizeof(m))
	if r, _, _ := pGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&m))); r == 0 {
		return math.NaN(), math.NaN()
	}
	return float64(m.TotalPhys-m.AvailPhys) / (1 << 30), float64(m.TotalPhys) / (1 << 30)
}

// perfCounters reads the effective CPU clock from Windows' performance
// counters: "% Processor Performance" per core times the base frequency.
type perfCounters struct {
	q, perf, base uintptr
}

func newPerfCounters() *perfCounters {
	p := &perfCounters{}
	if r, _, _ := pPdhOpenQueryW.Call(0, 0, uintptr(unsafe.Pointer(&p.q))); r != 0 {
		return p
	}
	pPdhAddEnglishCounterW.Call(p.q, uintptr(unsafe.Pointer(utf16(`\Processor Information(*)\% Processor Performance`))), 0, uintptr(unsafe.Pointer(&p.perf)))
	pPdhAddEnglishCounterW.Call(p.q, uintptr(unsafe.Pointer(utf16(`\Processor Information(_Total)\Processor Frequency`))), 0, uintptr(unsafe.Pointer(&p.base)))
	pPdhCollectQueryData.Call(p.q)
	return p
}

func (p *perfCounters) close() {
	if p.q != 0 {
		windows.NewLazySystemDLL("pdh.dll").NewProc("PdhCloseQuery").Call(p.q)
	}
}

const pdhFmtDouble = 0x00000200 | 0x00008000 // PDH_FMT_DOUBLE | PDH_FMT_NOCAP100

func (p *perfCounters) maxClock() float64 {
	if p.q == 0 || p.perf == 0 || p.base == 0 {
		return math.NaN()
	}
	if r, _, _ := pPdhCollectQueryData.Call(p.q); r != 0 {
		return math.NaN()
	}
	var bv struct {
		Status uint32
		_      uint32
		Value  float64
	}
	if r, _, _ := pPdhGetFormattedCounterValue.Call(p.base, pdhFmtDouble, 0, uintptr(unsafe.Pointer(&bv))); r != 0 || bv.Status > 1 {
		return math.NaN()
	}
	var size, count uint32
	pPdhGetFormattedCounterArray.Call(p.perf, pdhFmtDouble, uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&count)), 0)
	if size == 0 {
		return math.NaN()
	}
	buf := make([]byte, size)
	if r, _, _ := pPdhGetFormattedCounterArray.Call(p.perf, pdhFmtDouble, uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&buf[0]))); r != 0 {
		return math.NaN()
	}
	type item struct {
		Name   *uint16
		Status uint32
		_      uint32
		Value  float64
	}
	items := unsafe.Slice((*item)(unsafe.Pointer(&buf[0])), count)
	var perf []float64
	for _, it := range items {
		if strings.Contains(windows.UTF16PtrToString(it.Name), "_Total") || it.Status > 1 {
			continue
		}
		perf = append(perf, it.Value)
	}
	return MaxClock(bv.Value, perf)
}

// readHWiNFO copies HWiNFO's shared memory, if it's running with "Shared
// Memory Support" on, and finds the CPU temperature and power.
func readHWiNFO() (temp, power float64, ok bool) {
	h, _, _ := pOpenFileMappingW.Call(windows.FILE_MAP_READ, 0, uintptr(unsafe.Pointer(utf16(`Global\HWiNFO_SENS_SM2`))))
	if h == 0 {
		return math.NaN(), math.NaN(), false
	}
	defer windows.CloseHandle(windows.Handle(h))
	addr, err := windows.MapViewOfFile(windows.Handle(h), windows.FILE_MAP_READ, 0, 0, 0)
	if err != nil {
		return math.NaN(), math.NaN(), false
	}
	defer windows.UnmapViewOfFile(addr)
	var mbi windows.MemoryBasicInformation
	if windows.VirtualQuery(addr, &mbi, unsafe.Sizeof(mbi)) != nil || mbi.RegionSize < 44 {
		return math.NaN(), math.NaN(), false
	}
	n := int(mbi.RegionSize)
	if n > 8<<20 {
		n = 8 << 20
	}
	b := make([]byte, n)
	copy(b, unsafe.Slice((*byte)(unsafe.Pointer(addr)), n))
	return ParseHWiNFO(b)
}

var lhmClient = &http.Client{Timeout: 400 * time.Millisecond}

// readLHM asks LibreHardwareMonitor's web server (Options → Remote Web Server).
func readLHM() (temp, power float64, ok bool) {
	resp, err := lhmClient.Get(LHMDataURL)
	if err != nil {
		return math.NaN(), math.NaN(), false
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil || resp.StatusCode != 200 {
		return math.NaN(), math.NaN(), false
	}
	return ParseLHM(b)
}

// ---------- FPS through PresentMon ----------

func presentMonPath() string {
	d := exeDir()
	for _, p := range []string{filepath.Join(d, "tools", "PresentMon.exe"), filepath.Join(d, "PresentMon.exe")} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// inPerfLogUsers reports whether this process may start trace sessions:
// elevated, or its sign-in includes the Performance Log Users group.
func inPerfLogUsers() bool {
	tok := windows.GetCurrentProcessToken()
	if tok.IsElevated() {
		return true
	}
	sid, err := windows.StringToSid("S-1-5-32-559")
	if err != nil {
		return false
	}
	ok, err := tok.IsMember(sid)
	return err == nil && ok
}

func (w *statsWin) runPresentMon(stop chan struct{}) {
	backoff := 5 * time.Second
	for {
		select {
		case <-stop:
			return
		default:
		}
		w.mu.Lock()
		wantFPS := w.opts.NeedsFPS()
		granted := w.granted
		w.mu.Unlock()
		if !wantFPS {
			w.setInfo(func(i *StatsInfo) { i.FPS, i.Detail = fpsOff, "" })
			if sleepOrStop(stop, 2*time.Second) {
				return
			}
			continue
		}
		exe := presentMonPath()
		if exe == "" {
			w.setInfo(func(i *StatsInfo) { i.FPS, i.Detail = fpsMissing, "" })
			if sleepOrStop(stop, 30*time.Second) {
				return
			}
			continue
		}
		if !inPerfLogUsers() {
			st := fpsPermission
			if granted {
				st = fpsSignOut
			}
			w.setInfo(func(i *StatsInfo) { i.FPS, i.Detail = st, "" })
			if sleepOrStop(stop, 5*time.Second) {
				return
			}
			continue
		}
		w.setInfo(func(i *StatsInfo) { i.FPS, i.Detail = fpsStarting, "" })
		cmd := exec.Command(exe, PresentMonArgs()...)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000 /* CREATE_NO_WINDOW */}
		out, _ := cmd.StdoutPipe()
		var errBuf strings.Builder
		var errMu sync.Mutex
		cmd.Stderr = &limitedWriter{b: &errBuf, n: 8 << 10, mu: &errMu}
		if err := cmd.Start(); err != nil {
			w.setInfo(func(i *StatsInfo) { i.FPS, i.Detail = fpsError, err.Error() })
			if sleepOrStop(stop, backoff) {
				return
			}
			continue
		}
		if killJob != 0 { // closes with ReKapture, even after a crash
			if h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid)); err == nil {
				windows.AssignProcessToJobObject(killJob, h)
				windows.CloseHandle(h)
			}
		}
		w.mu.Lock()
		w.pm = cmd
		w.mu.Unlock()
		log.Printf("stats: PresentMon started (FPS counter)")
		started := time.Now()
		var csv PresentMonCSV
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		gotFrame := false
		for sc.Scan() {
			line := sc.Text()
			if !strings.Contains(line, ",") && strings.TrimSpace(line) != "" {
				errMu.Lock()
				if errBuf.Len() < 8<<10 {
					errBuf.WriteString(line + "\n") // messages, not CSV
				}
				errMu.Unlock()
			}
			if f, ok := csv.Line(line); ok {
				w.frames.Add(f, time.Now())
				if !gotFrame {
					gotFrame = true
					w.setInfo(func(i *StatsInfo) { i.FPS, i.Detail = fpsOK, "" })
				}
			}
		}
		cmd.Wait()
		w.mu.Lock()
		w.pm = nil
		stopped := !w.running
		w.mu.Unlock()
		if stopped {
			return
		}
		msg := strings.TrimSpace(errBuf.String())
		if i := strings.LastIndex(msg, "\n"); i >= 0 && len(msg)-i > 3 {
			msg = strings.TrimSpace(msg[i:])
		}
		problem := PresentMonProblem(errBuf.String())
		log.Printf("stats: PresentMon stopped after %s: %s", time.Since(started).Round(time.Second), msg)
		w.setInfo(func(i *StatsInfo) {
			if problem == "permission" {
				i.FPS = fpsPermission
			} else {
				i.FPS = fpsError
			}
			i.Detail = msg
		})
		if time.Since(started) > time.Minute {
			backoff = 5 * time.Second // it ran fine for a while: restart soon
		} else if backoff < 2*time.Minute {
			backoff *= 2
		}
		if sleepOrStop(stop, backoff) {
			return
		}
	}
}

type limitedWriter struct {
	b  *strings.Builder
	n  int
	mu *sync.Mutex
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if room := l.n - l.b.Len(); room > 0 {
		if len(p) > room {
			l.b.Write(p[:room])
		} else {
			l.b.Write(p)
		}
	}
	return len(p), nil
}

func sleepOrStop(stop chan struct{}, d time.Duration) bool {
	select {
	case <-stop:
		return true
	case <-time.After(d):
		return false
	}
}

// GrantFPS adds the signed-in user to Performance Log Users, the Windows
// group allowed to read frame events, after one administrator prompt. It
// takes effect at the next sign-in.
func (w *statsWin) GrantFPS() error {
	user, err := currentUserName()
	if err != nil {
		return err
	}
	ps := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	// The group by its well-known SID, so this works in any Windows language;
	// "already a member" is fine.
	script := fmt.Sprintf(`try { Add-LocalGroupMember -SID 'S-1-5-32-559' -Member '%s' -ErrorAction Stop } catch { if ($_.FullyQualifiedErrorId -notlike '*MemberExists*') { exit 1 } }`,
		strings.ReplaceAll(user, "'", "''"))
	code, err := runElevatedWait(ps, `-NoProfile -NonInteractive -WindowStyle Hidden -Command "`+script+`"`)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("Windows couldn't add you to the group (code %d)", code)
	}
	log.Printf("stats: added %s to Performance Log Users", user)
	w.mu.Lock()
	w.granted = true
	w.mu.Unlock()
	w.setInfo(func(i *StatsInfo) {
		if i.FPS == fpsPermission {
			i.FPS = fpsSignOut
		}
	})
	return nil
}

func currentUserName() (string, error) {
	n := uint32(256)
	buf := make([]uint16, n)
	if err := windows.GetUserNameEx(windows.NameSamCompatible, &buf[0], &n); err != nil {
		return "", err
	}
	return windows.UTF16ToString(buf[:n]), nil
}

var pShellExecuteExW = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")

// runElevatedWait runs a program as administrator (one Windows prompt) and
// waits for it, returning its exit code.
func runElevatedWait(file, params string) (uint32, error) {
	type shellExecuteInfo struct {
		Size               uint32
		Mask               uint32
		Hwnd               uintptr
		Verb, File, Params *uint16
		Dir                *uint16
		Show               int32
		InstApp            uintptr
		IDList             uintptr
		Class              *uint16
		KeyClass           uintptr
		HotKey             uint32
		IconOrMonitor      uintptr
		Process            windows.Handle
	}
	si := shellExecuteInfo{Mask: 0x40 /* SEE_MASK_NOCLOSEPROCESS */, Verb: utf16("runas"), File: utf16(file), Params: utf16(params), Show: 0}
	si.Size = uint32(unsafe.Sizeof(si))
	if r, _, err := pShellExecuteExW.Call(uintptr(unsafe.Pointer(&si))); r == 0 {
		if errno, ok := err.(syscall.Errno); ok && errno == 1223 { // ERROR_CANCELLED
			return 0, fmt.Errorf("cancelled. Click Allow again when you're ready")
		}
		return 0, fmt.Errorf("couldn't ask Windows for permission: %v", err)
	}
	if si.Process == 0 {
		return 0, nil
	}
	defer windows.CloseHandle(si.Process)
	windows.WaitForSingleObject(si.Process, 60_000)
	var code uint32
	windows.GetExitCodeProcess(si.Process, &code)
	return code, nil
}

// ---------- the window ----------

// shown decides whether the overlay is on screen now.
func (w *statsWin) shown(o StatsOptions, fg ForegroundApp) bool {
	if !o.Enabled || fg.Shell {
		return false
	}
	if o.HideAntiCheat && cachedAntiCheat() != "" {
		return false
	}
	if o.When == "always" {
		return true
	}
	// While playing: the window in front is drawing frames, or is a full-screen app.
	return w.frames.Presenting(uint32(fg.PID), time.Now()) || fg.Fullscreen
}

// tick repaints the overlay four times a second (UI thread).
func (w *statsWin) tick() {
	w.mu.Lock()
	o := w.opts
	s := w.sample
	w.mu.Unlock()
	if !o.Enabled { // off: no work, and wake only once a second
		w.hide()
		pace(w.host, statsTimerID, &w.tickMs, idleTickMs)
		return
	}
	pace(w.host, statsTimerID, &w.tickMs, statsTickMs)
	fg := ForegroundApp{}
	if w.foreground != nil {
		fg = w.foreground()
	}
	if !w.shown(o, fg) {
		w.hide()
		return
	}
	now := time.Now()
	s.Title = GameName(fg)
	s.FPS, s.Frametimes = w.frames.FPS(uint32(fg.PID), now)
	mon, _, _ := pMonitorFromWindow.Call(uintptr(windows.GetForegroundWindow()), 2)
	full, scale := monitorRect(mon)
	img := RenderStats(s, o, o.Scale*scale)
	margin := int(12 * scale)
	sz := img.Rect.Size()
	var pos image.Point
	switch o.Corner {
	case "tr":
		pos = image.Pt(full.Max.X-sz.X-margin, full.Min.Y+margin)
	case "bl":
		pos = image.Pt(full.Min.X+margin, full.Max.Y-sz.Y-margin)
	case "br":
		pos = image.Pt(full.Max.X-sz.X-margin, full.Max.Y-sz.Y-margin)
	default:
		pos = image.Pt(full.Min.X+margin, full.Min.Y+margin)
	}
	if w.hwnd == 0 {
		w.hwnd = createWindow("ReKaptureStats", exLayer|exTop|exTool|exTransp|exNoAct, wsPopup)
		w.inClips = !o.InClips // force the affinity below
	}
	if w.inClips != o.InClips {
		aff := uintptr(0x11) // WDA_EXCLUDEFROMCAPTURE: not in clips or screenshots
		if o.InClips {
			aff = 0 // WDA_NONE
		}
		pSetWindowDisplayAffinity.Call(w.hwnd, aff)
		w.inClips = o.InClips
	}
	ulwPaint(w.hwnd, img, pos, 255)
	if !w.visible || now.Sub(w.topmostAt) > time.Second {
		pSetWindowPos.Call(w.hwnd, ^uintptr(0) /*HWND_TOPMOST*/, 0, 0, 0, 0, 0x1|0x2|0x10|0x40)
		w.topmostAt = now
		w.visible = true
	}
}

func (w *statsWin) hide() {
	if w.visible && w.hwnd != 0 {
		pShowWindow.Call(w.hwnd, 0)
	}
	w.visible = false
}

// monitorRect is a monitor's full area (the overlay may sit over the
// taskbar's spot: games hide it) and its scale.
func monitorRect(mon uintptr) (image.Rectangle, float64) {
	var mi [40]byte
	*(*uint32)(unsafe.Pointer(&mi[0])) = 40
	pGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi[0])))
	r := *(*rect)(unsafe.Pointer(&mi[4]))
	_, scale := monitorWork(mon)
	return image.Rect(int(r.Left), int(r.Top), int(r.Right), int(r.Bottom)), scale
}

// ulwPaint shows a premultiplied RGBA image in a layered window at pos.
func ulwPaint(h uintptr, img *image.RGBA, pos image.Point, alpha byte) {
	w, hh := img.Rect.Dx(), img.Rect.Dy()
	if w == 0 || hh == 0 {
		return
	}
	screen, _, _ := pGetDC.Call(0)
	mem, _, _ := pCreateCompatibleDC.Call(screen)
	bi := bitmapInfoHeader{Width: int32(w), Height: -int32(hh), Planes: 1, BitCount: 32}
	bi.Size = uint32(unsafe.Sizeof(bi))
	var bits uintptr
	dib, _, _ := pCreateDIBSection.Call(mem, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if dib != 0 && bits != 0 {
		dst := unsafe.Slice((*byte)(unsafe.Pointer(bits)), w*hh*4)
		for i := 0; i < len(img.Pix) && i+3 < len(dst); i += 4 { // RGBA -> BGRA
			dst[i], dst[i+1], dst[i+2], dst[i+3] = img.Pix[i+2], img.Pix[i+1], img.Pix[i], img.Pix[i+3]
		}
		old, _, _ := pSelectObject.Call(mem, dib)
		pt := [2]int32{int32(pos.X), int32(pos.Y)}
		sz := [2]int32{int32(w), int32(hh)}
		src := [2]int32{0, 0}
		blend := blendFunction{Op: 0, Alpha: alpha, Format: 1}
		pUpdateLayeredWindow.Call(h, screen, uintptr(unsafe.Pointer(&pt)), uintptr(unsafe.Pointer(&sz)), mem,
			uintptr(unsafe.Pointer(&src)), 0, uintptr(unsafe.Pointer(&blend)), 2)
		pSelectObject.Call(mem, old)
	}
	if dib != 0 {
		pDeleteObject.Call(dib)
	}
	pDeleteDC.Call(mem)
	pReleaseDC.Call(0, screen)
}

// cachedAntiCheat checks running processes for an anti-cheat at most every
// 3 seconds (shared by the overlay's 4 repaints a second).
var (
	acMu   sync.Mutex
	acAt   time.Time
	acName string
)

func cachedAntiCheat() string {
	acMu.Lock()
	defer acMu.Unlock()
	if time.Since(acAt) > 3*time.Second {
		acName = AntiCheatRunning(processNames())
		acAt = time.Now()
	}
	return acName
}
