package main

// Screen changes. When the screen ReKapture records changes size (say,
// switching between a 4K TV and a 3440×1440 ultrawide), the resolution
// that suits one may not suit the other. ReKapture can switch to the
// resolution remembered for that screen on its own, or ask once with a
// small dialog. This file holds the parts that don't need Windows.

import (
	"fmt"
	"log"
	"strconv"
	"strings"
)

var resolutionValues = []string{"native", "2160", "1440", "1080", "900", "720", "custom"}

// ScreenKey names a screen by its pixel size, e.g. "3440x1440".
func ScreenKey(w, h int) string { return fmt.Sprintf("%dx%d", w, h) }

// ParseScreenKey reads a ScreenKey back.
func ParseScreenKey(k string) (w, h int, ok bool) {
	a, b, found := strings.Cut(k, "x")
	if !found {
		return 0, 0, false
	}
	w, e1 := strconv.Atoi(a)
	h, e2 := strconv.Atoi(b)
	if e1 != nil || e2 != nil || w < 160 || h < 160 || w > 16384 || h > 16384 {
		return 0, 0, false
	}
	return w, h, true
}

// DescribeScreen is a friendly name for a screen size.
func DescribeScreen(w, h int) string {
	size := fmt.Sprintf("%d×%d", w, h)
	if h == 0 {
		return size
	}
	switch a := float64(w) / float64(h); {
	case a > 3.2:
		return size + " super ultrawide"
	case a > 2.2:
		return size + " ultrawide"
	case h >= 2160 && a > 1.7 && a < 1.8:
		return size + " 4K"
	}
	return size
}

// ResolutionLabel is how a resolution setting reads in the app.
func ResolutionLabel(v string) string {
	switch v {
	case "native":
		return "Native"
	case "custom":
		return "Custom"
	}
	return v + "p"
}

// ScreenChoice is one option in the screen-change dialog.
type ScreenChoice struct {
	Value  string `json:"value"` // a Resolution setting
	Label  string `json:"label"` // "Native", "2160p"
	Width  int    `json:"width"` // what it would record at on this screen
	Height int    `json:"height"`
	Note   string `json:"note"` // "matches this screen", "upscaled", ...
}

// ScreenChange is what the dialog shows: the new screen, the setting in
// use and the choices.
type ScreenChange struct {
	Screen       string         `json:"screen"`     // "3440x1440"
	ScreenName   string         `json:"screenName"` // "3440×1440 ultrawide"
	PrevScreen   string         `json:"prevScreen"` // "3840x2160", or ""
	PrevName     string         `json:"prevName"`   // "3840×2160 4K"
	Current      string         `json:"current"`    // Resolution in use
	CurrentLabel string         `json:"currentLabel"`
	Choices      []ScreenChoice `json:"choices"`
	Codec        string         `json:"codec"`
}

// ScreenChoices lists what each resolution would record at on a w×h
// screen with the other video settings unchanged.
func ScreenChoices(s Settings, w, h int) []ScreenChoice {
	vals := []string{"native", "2160", "1440", "1080", "720"}
	if s.Resolution == "900" || s.Resolution == "custom" {
		vals = append(vals, s.Resolution) // keep the user's own setting on the list
	}
	var out []ScreenChoice
	for _, v := range vals {
		c := s
		c.Resolution = v
		g := ComputeGeometry(c, w, h)
		ch := ScreenChoice{Value: v, Label: ResolutionLabel(v), Width: g.Width, Height: g.Height}
		switch {
		case g.Capped:
			ch.Note = fmt.Sprintf("too big for %s, so it's scaled down", codecName(s.Codec))
		case v == "native":
			ch.Note = "matches this screen"
		case g.Width > w || g.Height > h:
			ch.Note = "upscaled"
		case g.Width == w && g.Height == h:
			ch.Note = "same as native"
		}
		out = append(out, ch)
	}
	return out
}

func codecName(c string) string {
	return map[string]string{"h264": "H.264", "hevc": "HEVC", "av1": "AV1"}[c]
}

// ScreenDecision is what the engine should do when the screen changed.
type ScreenDecision struct {
	Changed bool   // a different screen than last time
	Apply   string // switch Resolution to this remembered setting, or ""
	Ask     bool   // show the dialog
}

// DecideScreen works out what a screen change means. last is the screen
// seen before ("" the first time, which is just noted).
func DecideScreen(s Settings, key string) ScreenDecision {
	if key == s.LastScreen {
		return ScreenDecision{}
	}
	d := ScreenDecision{Changed: true}
	if s.LastScreen == "" {
		return d // first screen ever seen: nothing to compare with
	}
	if r, ok := s.ScreenResolutions[key]; ok {
		if r != s.Resolution {
			d.Apply = r
		}
		return d
	}
	// Native already follows the screen, so there's nothing to ask, unless
	// the screen is too big for the codec at native size.
	w, h, _ := ParseScreenKey(key)
	capped := ComputeGeometry(s, w, h).Capped
	d.Ask = s.ScreenPrompt && (s.Resolution != "native" || capped)
	return d
}

// noteScreen is called when capture starts on a monitor of w×h. It
// remembers the screen, switches to a remembered resolution, or asks.
// It returns true when it changed the settings.
func (e *Engine) noteScreen(w, h int) bool {
	key := ScreenKey(w, h)
	e.mu.Lock()
	d := DecideScreen(e.settings, key)
	if !d.Changed {
		e.mu.Unlock()
		return false
	}
	prev := e.settings.LastScreen
	e.settings.LastScreen = key
	if d.Apply != "" {
		e.settings.Resolution = d.Apply
	}
	ns := e.settings
	onScreen := e.onScreen
	e.mu.Unlock()

	if prev != "" {
		log.Printf("screen changed: %s -> %s", prev, key)
	}
	if e.onSettings != nil {
		e.onSettings(ns)
	}
	if d.Apply != "" {
		log.Printf("using the resolution remembered for %s: %s", key, d.Apply)
		e.plat.Notify("info", "Recording at "+ResolutionLabel(d.Apply), "Remembered for your "+DescribeScreen(w, h)+" screen")
	}
	if d.Ask {
		pw, ph, _ := ParseScreenKey(prev)
		c := ScreenChange{
			Screen: key, ScreenName: DescribeScreen(w, h),
			PrevScreen: prev, PrevName: DescribeScreen(pw, ph),
			Current: ns.Resolution, CurrentLabel: ResolutionLabel(ns.Resolution),
			Choices: ScreenChoices(ns, w, h), Codec: ns.Codec,
		}
		if onScreen != nil {
			onScreen(c)
		} else { // the app isn't listening yet (capture started first): hand it over then
			e.mu.Lock()
			e.pendingScreen = &c
			e.mu.Unlock()
		}
	}
	return d.Apply != ""
}

// SetScreenHandler sets what to call when the dialog should show.
func (e *Engine) SetScreenHandler(f func(ScreenChange)) {
	e.mu.Lock()
	e.onScreen = f
	p := e.pendingScreen
	e.pendingScreen = nil
	e.mu.Unlock()
	if p != nil && f != nil {
		go f(*p)
	}
}

// DisplayChanged is called when Windows reports a display change (a screen
// plugged in or out, a new main display, a new resolution). Capture checks
// its screen on the next pass instead of waiting for the periodic check.
func (e *Engine) DisplayChanged() {
	e.mu.Lock()
	e.displayDirty = true
	e.mu.Unlock()
	e.kick()
}

// checkDisplay restarts a running monitor capture when the screen it
// should capture is no longer the one it is capturing (a different main
// display, or a new size), so the screen check above runs again.
func (e *Engine) checkDisplay() {
	e.mu.Lock()
	due := e.displayDirty || e.tick%6 == 0 // every 3 s as a fallback
	run := e.running && !e.recording && !e.stopping && e.source.Kind == "monitor"
	cur := e.source
	s := e.effectiveLocked(e.settings)
	if due {
		e.displayDirty = false
	}
	e.mu.Unlock()
	if !due || !run || s.CaptureMode != "monitor" {
		return
	}
	src, err := e.plat.ResolveCapture(s)
	if err != nil || src.Kind != "monitor" {
		return
	}
	if src.Handle != cur.Handle || src.Width != cur.Width || src.Height != cur.Height {
		log.Printf("display changed: capturing %s %dx%d, now %s %dx%d; restarting capture",
			cur.Label, cur.Width, cur.Height, src.Label, src.Width, src.Height)
		e.stopPipeline()
	}
}
