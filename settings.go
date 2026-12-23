package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Hotkey is a global keyboard shortcut. Mods uses the Win32 MOD_* bits
// (Alt=1, Ctrl=2, Shift=4, Win=8); Key is a Windows virtual-key code.
type Hotkey struct {
	Mods uint32 `json:"mods"`
	Key  uint32 `json:"key"`
}

type Settings struct {
	// Capture source
	CaptureMode string `json:"captureMode"` // "auto" (follow the game) | "monitor" | "window"
	MonitorID   string `json:"monitorId"`   // device name like \\.\DISPLAY1 ("" = primary)
	WindowExe   string `json:"windowExe"`   // e.g. "cs2.exe" when CaptureMode == "window"
	AutoTarget  string `json:"autoTarget"`  // automatic mode records the game's "window" or its "monitor"
	ShowCursor  bool   `json:"showCursor"`

	// Video
	Resolution   string `json:"resolution"` // "native" | "2160" | "1440" | "1080" | "900" | "720" | "custom"
	CustomWidth  int    `json:"customWidth"`
	CustomHeight int    `json:"customHeight"`
	Aspect       string `json:"aspect"`    // "source" | "16:9" | "21:9" | "32:9" | "4:3" | "9:16" | "1:1"
	AspectFit    string `json:"aspectFit"` // "fit" | "crop" | "stretch"
	FPS          int    `json:"fps"`
	Codec        string `json:"codec"`       // "h264" | "hevc" | "av1"
	RateControl  string `json:"rateControl"` // "cbr" | "vbr" | "cq"
	BitrateMbps  int    `json:"bitrateMbps"`
	CQ           int    `json:"cq"`
	Preset       int    `json:"preset"` // 1..7 (NVENC p1..p7)
	Container    string `json:"container"`

	// Audio
	SystemAudio    bool   `json:"systemAudio"`
	SystemDeviceID string `json:"systemDeviceId"` // "" = default output
	Mic            bool   `json:"mic"`
	MicDeviceID    string `json:"micDeviceId"`  // "" = default input
	AudioTracks    string `json:"audioTracks"`  // "mixed" | "separate" | "both"
	DiscordAudio   string `json:"discordAudio"` // "separate" (own track) | "mix" (in game audio) | "exclude" (left out)
	AudioKbps      int    `json:"audioKbps"`

	// Replay / recording
	ReplayEnabled bool   `json:"replayEnabled"`
	ReplayWhen    string `json:"replayWhen"` // "always" | "games" (only while a game is running)
	ReplaySeconds int    `json:"replaySeconds"`
	OutputDir     string `json:"outputDir"`
	FolderPerGame bool   `json:"folderPerGame"`
	HotkeySave    Hotkey `json:"hotkeySave"`
	HotkeyRecord  Hotkey `json:"hotkeyRecord"`
	HotkeyToggle  Hotkey `json:"hotkeyToggle"`
	HotkeyShot    Hotkey `json:"hotkeyShot"`

	// Screenshots: "png" (lossless, full quality) | "jpg" (smaller files)
	ScreenshotFormat string `json:"screenshotFormat"`
	ScreenshotDir    string `json:"screenshotDir"` // default Pictures\Screenshots

	// Controller shortcuts: action ("save" | "record" | "toggle" | "shot") -> buttons.
	PadEnabled    bool                `json:"padEnabled"`
	PadHold       bool                `json:"padHold"` // buttons must be held half a second
	PadXbox       map[string][]string `json:"padXbox"`
	PadPS         map[string][]string `json:"padPS"`
	OverlayToasts bool                `json:"overlayToasts"`
	OverlayRec    bool                `json:"overlayRec"`
	OverlayCorner string              `json:"overlayCorner"` // "tl" | "tr" | "bl" | "br"
	// "icons": small icons for saves and recording (problems still get a
	// text notice); "cards": text notices for everything.
	OverlayStyle      string  `json:"overlayStyle"`
	OverlaySeconds    float64 `json:"overlaySeconds"` // how long notices stay up
	OverlaySize       string  `json:"overlaySize"`    // "small" | "medium" | "large"
	ReplayIconColor   string  `json:"replayIconColor"`
	ReplayIconOpacity int     `json:"replayIconOpacity"` // percent
	RecDotColor       string  `json:"recDotColor"`
	RecDotOpacity     int     `json:"recDotOpacity"`
	ShotIconColor     string  `json:"shotIconColor"`

	// Quick bar: on-screen Save replay / Screenshot / Record buttons.
	DockEnabled       bool    `json:"dockEnabled"`
	DockCorner        string  `json:"dockCorner"` // tl|tr|bl|br|custom
	DockX             float64 `json:"dockX"`      // custom spot, 0..1 across the free space
	DockY             float64 `json:"dockY"`
	DockIdleOpacity   int     `json:"dockIdleOpacity"`  // 0 = invisible until the mouse comes near
	DockHoverOpacity  int     `json:"dockHoverOpacity"` // when hovered or pinned
	DockSize          string  `json:"dockSize"`         // small|medium|large
	DockHideAntiCheat bool    `json:"dockHideAntiCheat"`
	DockPinned        bool    `json:"dockPinned"` // right-click keeps it visible
	ShotIconOpacity   int     `json:"shotIconOpacity"`
	StartWithWindows  bool    `json:"startWithWindows"`
	StartMinimized    bool    `json:"startMinimized"`

	// Games: what ReKapture has detected, and the user's corrections.
	Games []GameRule `json:"games"`
	// Screen changes: ask what to record at when the captured screen's size
	// changes, and the resolution remembered for each screen ("3440x1440").
	ScreenPrompt      bool              `json:"screenPrompt"`
	ScreenResolutions map[string]string `json:"screenResolutions"`
	LastScreen        string            `json:"lastScreen"` // set by the engine
	// Performance overlay (FPS, GPU, CPU, memory).
	StatsEnabled bool   `json:"statsEnabled"`
	StatsCorner  string `json:"statsCorner"`  // tl|tr|bl|br
	StatsSize    string `json:"statsSize"`    // 2.12 size, read once into StatsScale
	StatsScale   int    `json:"statsScale"`   // overall size, % (40..300)
	StatsOpacity int    `json:"statsOpacity"` // background, 0..100
	// What it shows. Since 2.13 the layout lives in StatsLayout/Rows/Columns;
	// these five are read once to carry over a 2.12 choice.
	StatsFPS           bool         `json:"statsFps"`
	StatsGraph         bool         `json:"statsGraph"`
	StatsGPU           bool         `json:"statsGpu"`
	StatsCPU           bool         `json:"statsCpu"`
	StatsMemory        bool         `json:"statsMemory"`
	StatsLayout        string       `json:"statsLayout"`  // detailed|medium|simple|custom
	StatsRows          []StatsItem  `json:"statsRows"`    // rows top to bottom, each shown or not
	StatsColumns       []StatsItem  `json:"statsColumns"` // gpu, cpu, left to right
	StatsFont          string       `json:"statsFont"`    // a StatsFonts id; "" = built in
	StatsColors        StatsPalette `json:"statsColors"`
	StatsHotGPU        int          `json:"statsHotGpu"`  // °C at which the GPU temperature turns red
	StatsHotCPU        int          `json:"statsHotCpu"`  // °C, CPU temperature
	StatsHotCore       int          `json:"statsHotCore"` // %, busiest CPU core
	StatsTitle         bool         `json:"statsTitle"`   // game name next to FPS
	StatsWhen          string       `json:"statsWhen"`    // games|always
	StatsInClips       bool         `json:"statsInClips"`
	StatsHideAntiCheat bool         `json:"statsHideAntiCheat"`
	HotkeyStats        Hotkey       `json:"hotkeyStats"`
	// Programs ReKapture never captures.
	BlockedApps []BlockedApp `json:"blockedApps"`

	// Appearance
	Accent string `json:"accent"` // #RRGGBB

	// Updates
	AutoUpdate  bool   `json:"autoUpdate"`  // check GitHub for new versions
	LastVersion string `json:"lastVersion"` // version that last ran (to say "Updated to …")

	// Sharing
	Webhooks      []Webhook `json:"webhooks"`
	DiscordMB     int       `json:"discordMB"`     // server upload limit: 20, 50 or 100
	ShareGameName bool      `json:"shareGameName"` // start the post with the game name
	ClipboardMB   int       `json:"clipboardMB"`   // size to fit when copying: 20 (free), 50 (Nitro Basic), 500 (Nitro)
	ShareMode     string    `json:"shareMode"`     // last used: "post" | "copy"
}

// GameRule is one program in the games list. Detected games are added
// automatically; the user can mark any program as a game or not a game.
// BlockedApp is a program ReKapture never captures: while it's the window
// in front (or the chosen capture window), capture stops.
type BlockedApp struct {
	Exe  string `json:"exe"`  // e.g. "1Password.exe"
	Name string `json:"name"` // e.g. "1Password"
}

const maxBlocked = 60

// normalizeBlocked trims, adds a missing ".exe", names unnamed entries and
// drops duplicates, keeping the first.
func normalizeBlocked(l []BlockedApp) []BlockedApp {
	out := []BlockedApp{}
	seen := map[string]bool{}
	for _, b := range l {
		exe := strings.TrimSpace(filepath.Base(strings.ReplaceAll(strings.TrimSpace(b.Exe), "\\", "/")))
		if exe == "" || exe == "." || exe == "/" {
			continue
		}
		if !strings.Contains(exe, ".") {
			exe += ".exe"
		}
		key := strings.ToLower(exe)
		if seen[key] {
			continue
		}
		seen[key] = true
		name := strings.TrimSpace(b.Name)
		if name == "" {
			name = strings.TrimSuffix(exe, filepath.Ext(exe))
		}
		out = append(out, BlockedApp{Exe: exe, Name: name})
		if len(out) == maxBlocked {
			break
		}
	}
	return out
}

// BlockedBy returns the name of the blocked app an exe belongs to, or "".
func BlockedBy(exe string, l []BlockedApp) string {
	if exe == "" {
		return ""
	}
	for _, b := range l {
		if strings.EqualFold(b.Exe, exe) {
			return b.Name
		}
	}
	return ""
}

type GameRule struct {
	Exe    string `json:"exe"`    // e.g. "Cyberpunk2077.exe"
	Name   string `json:"name"`   // e.g. "Cyberpunk 2077"
	IsGame bool   `json:"isGame"` // false = "not a game", never followed
}

const maxGames = 60

const (
	vkF9     = 0x78
	vkF10    = 0x79
	vkX      = 0x58
	vkF1     = 0x70
	modAlt   = 0x1
	modCtrl  = 0x2
	modShift = 0x4
	modWin   = 0x8
)

func DefaultSettings(videosDir string) Settings {
	return Settings{
		CaptureMode:        "auto",
		AutoTarget:         "window",
		ShowCursor:         true,
		Resolution:         "native",
		CustomWidth:        1920,
		CustomHeight:       1080,
		Aspect:             "source",
		AspectFit:          "fit",
		FPS:                60,
		Codec:              "h264",
		RateControl:        "vbr",
		BitrateMbps:        50,
		CQ:                 23,
		Preset:             5,
		Container:          "mp4",
		SystemAudio:        true,
		Mic:                false,
		AudioTracks:        "both",
		DiscordAudio:       "separate",
		AudioKbps:          192,
		ReplayEnabled:      true,
		ReplayWhen:         "always",
		ReplaySeconds:      120,
		OutputDir:          filepath.Join(videosDir, "ReKapture"),
		FolderPerGame:      true,
		HotkeySave:         Hotkey{Mods: modAlt | modShift, Key: vkF10},
		HotkeyRecord:       Hotkey{Mods: modAlt | modShift, Key: vkF9},
		PadEnabled:         true,
		PadXbox:            map[string][]string{"save": {"View", "Menu"}},
		PadPS:              map[string][]string{"save": {"Create", "Options"}},
		HotkeyToggle:       Hotkey{Mods: modAlt | modShift, Key: vkX},
		HotkeyShot:         Hotkey{Mods: modAlt | modShift, Key: vkF1},
		ScreenshotFormat:   "png",
		OverlayToasts:      true,
		OverlayRec:         true,
		OverlayCorner:      "tr",
		OverlayStyle:       "icons",
		OverlaySeconds:     3,
		OverlaySize:        "medium",
		ReplayIconColor:    "#76B900",
		ReplayIconOpacity:  90,
		RecDotColor:        "#E5484D",
		RecDotOpacity:      90,
		ShotIconColor:      "#0A72F0",
		ScreenPrompt:       true,
		StatsCorner:        "tl",
		StatsSize:          "medium",
		StatsScale:         100,
		StatsOpacity:       55,
		StatsFPS:           true,
		StatsGraph:         true,
		StatsGPU:           true,
		StatsCPU:           true,
		StatsMemory:        true,
		StatsWhen:          "games",
		StatsLayout:        "detailed",
		StatsColors:        DefaultStatsPalette(),
		StatsHotGPU:        80,
		StatsHotCPU:        80,
		StatsHotCore:       90,
		StatsTitle:         true,
		StatsHideAntiCheat: true,
		HotkeyStats:        Hotkey{Mods: modAlt | modShift, Key: 0x53 /* S */},
		DockCorner:         "br",
		DockX:              1,
		DockY:              1,
		DockIdleOpacity:    0,
		DockHoverOpacity:   95,
		DockSize:           "medium",
		DockHideAntiCheat:  true,
		ShotIconOpacity:    90,
		ScreenshotDir:      filepath.Join(PicturesDir(videosDir), "Screenshots"),
		Accent:             DefaultAccent,
		AutoUpdate:         true,
		DiscordMB:          20,
		ShareGameName:      true,
		ClipboardMB:        20,
		ShareMode:          "copy",
	}
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func oneOf(v string, allowed []string, def string) string {
	for _, a := range allowed {
		if v == a {
			return v
		}
	}
	return def
}

// Normalize fixes any out-of-range or unknown values so a hand-edited or
// older settings file can never produce an invalid ffmpeg command.
func (s *Settings) Normalize(def Settings) {
	s.CaptureMode = oneOf(s.CaptureMode, []string{"auto", "monitor", "window"}, "monitor")
	if s.CaptureMode == "window" && strings.TrimSpace(s.WindowExe) == "" {
		s.CaptureMode = "monitor"
	}
	s.AutoTarget = oneOf(s.AutoTarget, []string{"window", "monitor"}, "window")
	s.Resolution = oneOf(s.Resolution, resolutionValues, "native")
	s.CustomWidth = clamp(s.CustomWidth, 160, 8192) &^ 1
	s.CustomHeight = clamp(s.CustomHeight, 160, 8192) &^ 1
	s.Aspect = oneOf(s.Aspect, []string{"source", "16:9", "21:9", "32:9", "4:3", "9:16", "1:1"}, "source")
	s.AspectFit = oneOf(s.AspectFit, []string{"fit", "crop", "stretch"}, "fit")
	s.FPS = clamp(s.FPS, 10, 240)
	s.Codec = oneOf(s.Codec, []string{"h264", "hevc", "av1"}, "h264")
	s.RateControl = oneOf(s.RateControl, []string{"cbr", "vbr", "cq"}, "vbr")
	s.BitrateMbps = clamp(s.BitrateMbps, 1, 300)
	s.CQ = clamp(s.CQ, 1, 51)
	s.Preset = clamp(s.Preset, 1, 7)
	s.Container = oneOf(s.Container, []string{"mp4", "mkv"}, "mp4")
	s.AudioTracks = oneOf(s.AudioTracks, []string{"mixed", "separate", "both"}, "both")
	s.DiscordAudio = oneOf(s.DiscordAudio, []string{"separate", "mix", "exclude"}, def.DiscordAudio)
	s.ReplayWhen = oneOf(s.ReplayWhen, []string{"always", "games"}, "always")
	s.Games = normalizeGames(s.Games)
	s.BlockedApps = normalizeBlocked(s.BlockedApps)
	clean := map[string]string{}
	for k, v := range s.ScreenResolutions {
		if _, _, ok := ParseScreenKey(k); ok && len(clean) < 20 && oneOf(v, resolutionValues, "") != "" {
			clean[k] = v
		}
	}
	s.ScreenResolutions = clean
	if _, _, ok := ParseScreenKey(s.LastScreen); !ok {
		s.LastScreen = ""
	}
	s.AudioKbps = clamp(s.AudioKbps, 64, 320)
	s.ReplaySeconds = clamp(s.ReplaySeconds, 10, 1200)
	if strings.TrimSpace(s.OutputDir) == "" {
		s.OutputDir = def.OutputDir
	}
	if strings.TrimSpace(s.ScreenshotDir) == "" {
		s.ScreenshotDir = def.ScreenshotDir
	}
	if s.ClipboardMB != 20 && s.ClipboardMB != 50 && s.ClipboardMB != 500 {
		s.ClipboardMB = 20
	}
	s.ShareMode = oneOf(s.ShareMode, []string{"post", "copy"}, "copy")
	if s.DiscordMB != 20 && s.DiscordMB != 50 && s.DiscordMB != 100 {
		s.DiscordMB = 20
	}
	var hooks []Webhook
	for _, w := range s.Webhooks {
		if u, err := NormalizeWebhookURL(w.URL); err == nil && len(hooks) < 10 {
			w.URL = u
			w.Name = strings.TrimSpace(w.Name)
			if w.Name == "" {
				w.Name = "Discord channel"
			}
			hooks = append(hooks, w)
		}
	}
	s.Webhooks = hooks
	if !hexColor.MatchString(s.Accent) {
		s.Accent = DefaultAccent
	}
	s.Accent = strings.ToUpper(s.Accent)
	s.OverlayCorner = oneOf(s.OverlayCorner, []string{"tl", "tr", "bl", "br"}, "tr")
	s.PadXbox = normalizePad(PadXbox, s.PadXbox)
	s.PadPS = normalizePad(PadPS, s.PadPS)
	s.OverlayStyle = oneOf(s.OverlayStyle, []string{"icons", "cards"}, def.OverlayStyle)
	s.OverlaySize = oneOf(s.OverlaySize, []string{"small", "medium", "large"}, "medium")
	if s.OverlaySeconds <= 0 {
		s.OverlaySeconds = def.OverlaySeconds
	}
	s.OverlaySeconds = math.Round(math.Max(0.5, math.Min(30, s.OverlaySeconds))*10) / 10
	if !hexColor.MatchString(s.ReplayIconColor) {
		s.ReplayIconColor = def.ReplayIconColor
	}
	if !hexColor.MatchString(s.RecDotColor) {
		s.RecDotColor = def.RecDotColor
	}
	if s.ReplayIconOpacity == 0 {
		s.ReplayIconOpacity = def.ReplayIconOpacity
	}
	if s.RecDotOpacity == 0 {
		s.RecDotOpacity = def.RecDotOpacity
	}
	if !hexColor.MatchString(s.ShotIconColor) {
		s.ShotIconColor = def.ShotIconColor
	}
	if s.ShotIconOpacity == 0 {
		s.ShotIconOpacity = def.ShotIconOpacity
	}
	s.ShotIconOpacity = clamp(s.ShotIconOpacity, 10, 100)
	s.DockCorner = oneOf(s.DockCorner, []string{"tl", "tr", "bl", "br", "custom"}, def.DockCorner)
	s.DockSize = oneOf(s.DockSize, []string{"small", "medium", "large"}, def.DockSize)
	s.DockIdleOpacity = clamp(s.DockIdleOpacity, 0, 100)
	if s.DockHoverOpacity == 0 {
		s.DockHoverOpacity = def.DockHoverOpacity
	}
	s.DockHoverOpacity = clamp(s.DockHoverOpacity, 20, 100)
	if math.IsNaN(s.DockX) || math.IsNaN(s.DockY) {
		s.DockX, s.DockY = def.DockX, def.DockY
	}
	s.DockX, s.DockY = clampF(s.DockX, 0, 1), clampF(s.DockY, 0, 1)
	s.ReplayIconOpacity = clamp(s.ReplayIconOpacity, 10, 100)
	s.RecDotOpacity = clamp(s.RecDotOpacity, 10, 100)
	if s.HotkeySave.Key == 0 {
		s.HotkeySave = def.HotkeySave
	}
	if s.HotkeyRecord.Key == 0 {
		s.HotkeyRecord = def.HotkeyRecord
	}
	if s.HotkeyToggle.Key == 0 {
		s.HotkeyToggle = def.HotkeyToggle
	}
	if s.HotkeyShot.Key == 0 {
		s.HotkeyShot = def.HotkeyShot
	}
	if s.HotkeyStats.Key == 0 {
		s.HotkeyStats = def.HotkeyStats
	}
	s.StatsCorner = oneOf(s.StatsCorner, []string{"tl", "tr", "bl", "br"}, def.StatsCorner)
	s.StatsSize = oneOf(s.StatsSize, []string{"small", "medium", "large"}, def.StatsSize)
	if s.StatsScale == 0 { // from a 2.13 or older file: carry the size over
		s.StatsScale = int(math.Round(StatsScale(s.StatsSize) * 100))
	}
	s.StatsScale = clamp(s.StatsScale, StatsScaleMin, StatsScaleMax)
	s.StatsWhen = oneOf(s.StatsWhen, []string{"games", "always"}, def.StatsWhen)
	s.StatsOpacity = clamp(s.StatsOpacity, 0, 100)
	normalizeStatsLayout(s)
	s.StatsFont = StatsFontByID(s.StatsFont).ID
	s.StatsColors = s.StatsColors.Clean()
	if s.StatsHotGPU == 0 {
		s.StatsHotGPU = def.StatsHotGPU
	}
	if s.StatsHotCPU == 0 {
		s.StatsHotCPU = def.StatsHotCPU
	}
	if s.StatsHotCore == 0 {
		s.StatsHotCore = def.StatsHotCore
	}
	s.StatsHotGPU, s.StatsHotCPU, s.StatsHotCore = clamp(s.StatsHotGPU, 30, 120), clamp(s.StatsHotCPU, 30, 120), clamp(s.StatsHotCore, 10, 100)
	s.ScreenshotFormat = oneOf(s.ScreenshotFormat, []string{"png", "jpg"}, "png")
}

func normalizePad(family string, in map[string][]string) map[string][]string {
	// Every action is kept, cleared ones as an empty list, so a cleared
	// shortcut stays cleared (loading merges the file over the defaults).
	out := map[string][]string{}
	for _, act := range PadActions {
		c := NormalizeCombo(family, in[act])
		if c == nil {
			c = []string{}
		}
		out[act] = c
	}
	return out
}

// PadBindingsOf converts settings into detector bindings.
func PadBindingsOf(s Settings) map[string]PadBindings {
	b := map[string]PadBindings{PadXbox: {}, PadPS: {}}
	for act, names := range s.PadXbox {
		b[PadXbox][act] = PadSetOf(PadXbox, names)
	}
	for act, names := range s.PadPS {
		b[PadPS][act] = PadSetOf(PadPS, names)
	}
	return b
}

func normalizeGames(in []GameRule) []GameRule {
	seen := map[string]bool{}
	var out []GameRule
	for _, g := range in {
		g.Exe = strings.TrimSpace(g.Exe)
		k := strings.ToLower(g.Exe)
		if k == "" || seen[k] || strings.ContainsAny(g.Exe, `\/:*?"<>|`) || len(out) >= maxGames {
			continue
		}
		seen[k] = true
		g.Name = strings.TrimSpace(g.Name)
		if g.Name == "" {
			g.Name = strings.TrimSuffix(g.Exe, filepath.Ext(g.Exe))
		}
		out = append(out, g)
	}
	return out
}

const DefaultAccent = "#76B900"

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// AccentRGB parses a #RRGGBB accent (falls back to the default green).
func AccentRGB(hexStr string) (r, g, b uint8) {
	if !hexColor.MatchString(hexStr) {
		hexStr = DefaultAccent
	}
	var v uint32
	fmt.Sscanf(hexStr[1:], "%06x", &v)
	return uint8(v >> 16), uint8(v >> 8), uint8(v)
}

func LoadSettings(path string, def Settings) Settings {
	s := def
	b, err := os.ReadFile(path)
	if err == nil {
		if err := json.Unmarshal(b, &s); err != nil {
			s = def
		}
	}
	s.Normalize(def)
	return s
}

func SaveSettings(path string, s Settings) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// VideoChanged reports whether a change between two settings requires the
// capture pipeline to restart (anything that affects the ffmpeg command).
func VideoChanged(a, b Settings) bool {
	type key struct {
		CaptureMode, MonitorID, WindowExe string
		AutoTarget                        string
		ShowCursor                        bool
		Resolution                        string
		CW, CH                            int
		Aspect, AspectFit                 string
		FPS                               int
		Codec, RC                         string
		Br, CQ, Preset                    int
		Sys                               bool
		SysID                             string
		Mic                               bool
		MicID                             string
		Tracks, Discord                   string
		AKbps                             int
		OutputDir                         string
	}
	k := func(s Settings) key {
		return key{s.CaptureMode, s.MonitorID, s.WindowExe, s.AutoTarget, s.ShowCursor, s.Resolution,
			s.CustomWidth, s.CustomHeight, s.Aspect, s.AspectFit, s.FPS, s.Codec, s.RateControl,
			s.BitrateMbps, s.CQ, s.Preset, s.SystemAudio, s.SystemDeviceID, s.Mic, s.MicDeviceID,
			s.AudioTracks, s.DiscordAudio, s.AudioKbps, s.OutputDir}
	}
	return k(a) != k(b)
}

func HotkeyString(h Hotkey) string {
	var parts []string
	if h.Mods&modCtrl != 0 {
		parts = append(parts, "Ctrl")
	}
	if h.Mods&modAlt != 0 {
		parts = append(parts, "Alt")
	}
	if h.Mods&modShift != 0 {
		parts = append(parts, "Shift")
	}
	if h.Mods&modWin != 0 {
		parts = append(parts, "Win")
	}
	parts = append(parts, vkName(h.Key))
	return strings.Join(parts, "+")
}

func vkName(vk uint32) string {
	switch {
	case vk >= 0x70 && vk <= 0x87:
		return fmt.Sprintf("F%d", vk-0x6F)
	case vk >= 0x30 && vk <= 0x39, vk >= 0x41 && vk <= 0x5A:
		return string(rune(vk))
	case vk >= 0x60 && vk <= 0x69:
		return fmt.Sprintf("Num%d", vk-0x60)
	}
	names := map[uint32]string{0x20: "Space", 0x2C: "PrtSc", 0x13: "Pause", 0x91: "ScrollLock",
		0x2D: "Insert", 0x2E: "Delete", 0x24: "Home", 0x23: "End", 0x21: "PgUp", 0x22: "PgDn",
		0xC0: "`", 0xBD: "-", 0xBB: "=", 0xDB: "[", 0xDD: "]", 0xDC: "\\", 0xBA: ";", 0xDE: "'",
		0xBC: ",", 0xBE: ".", 0xBF: "/"}
	if n, ok := names[vk]; ok {
		return n
	}
	return fmt.Sprintf("Key%d", vk)
}

// PicturesDir finds the Pictures folder. Windows asks the shell (it can be
// moved, e.g. into OneDrive); elsewhere it's next to the Videos folder.
var PicturesDir = func(videosDir string) string {
	return filepath.Join(filepath.Dir(videosDir), "Pictures")
}
