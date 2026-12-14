//go:build linux

package main

import (
	"strings"
	"sync"
	"testing"
	"time"
)

// Switching between a 4K TV and a 3440×1440 ultrawide while Instant Replay
// runs: capture notices, keeps running (scaled to fit H.264 instead of
// failing), asks once, and later switches on its own to what was picked.
func TestScreenSwitching(t *testing.T) {
	var mu sync.Mutex
	var asked []ScreenChange
	var saved []Settings
	e, fp, _ := newTestEngine(t, func(s *Settings) {
		s.CaptureMode = "monitor"
		s.Resolution = "2160"
		s.Codec = "h264"
	})
	e.mu.Lock()
	e.onSettings = func(s Settings) { mu.Lock(); saved = append(saved, s); mu.Unlock() }
	e.mu.Unlock()
	tv := CaptureSource{Kind: "monitor", Handle: 1, Width: 3840, Height: 2160, Label: "TV"}
	uw := CaptureSource{Kind: "monitor", Handle: 2, Width: 3440, Height: 1440, Label: "Ultrawide"}
	setScreen := func(c CaptureSource) {
		fp.mu.Lock()
		fp.screen = &c
		fp.mu.Unlock()
		e.DisplayChanged()
	}
	setScreen(tv)
	e.SetScreenHandler(func(c ScreenChange) { mu.Lock(); asked = append(asked, c); mu.Unlock() })
	waitFor(t, "buffering on the TV", 15*time.Second, func() bool { return e.Status().State == "buffering" })
	if got := e.Settings().LastScreen; got != "3840x2160" {
		t.Fatalf("first screen not noted: %q", got)
	}
	mu.Lock()
	if len(asked) != 0 {
		t.Errorf("asked on the first screen: %+v", asked)
	}
	mu.Unlock()

	// Switch to the ultrawide: capture restarts on it and asks once.
	setScreen(uw)
	waitFor(t, "the question", 10*time.Second, func() bool { mu.Lock(); defer mu.Unlock(); return len(asked) == 1 })
	waitFor(t, "buffering on the ultrawide", 15*time.Second, func() bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.running && e.source.Handle == 2
	})
	st := e.Status()
	if st.State == "error" || !strings.Contains(st.Video, "4096×1714 (codec limit)") {
		t.Errorf("should keep running, scaled to fit: %s %q %q", st.State, st.Video, st.Error)
	}
	mu.Lock()
	c := asked[0]
	mu.Unlock()
	if c.Screen != "3440x1440" || c.PrevScreen != "3840x2160" || c.Current != "2160" || c.ScreenName != "3440×1440 ultrawide" || len(c.Choices) < 4 {
		t.Errorf("question: %+v", c)
	}
	// It doesn't ask again for the same screen.
	e.DisplayChanged()
	time.Sleep(2 * time.Second)
	mu.Lock()
	if len(asked) != 1 {
		t.Errorf("asked again: %d", len(asked))
	}
	mu.Unlock()

	// The answer: Native here, remembered for both screens.
	ns := e.Settings()
	ns.Resolution = "native"
	ns.ScreenResolutions = map[string]string{"3440x1440": "native", "3840x2160": "2160"}
	ns.LastScreen = "stale value from the UI"
	if err := e.Apply(ns); err != nil {
		t.Fatal(err)
	}
	if e.Settings().LastScreen != "3440x1440" {
		t.Errorf("a settings save overwrote the last screen: %q", e.Settings().LastScreen)
	}
	waitFor(t, "native on the ultrawide", 15*time.Second, func() bool {
		return e.Status().State == "buffering" && strings.Contains(e.Status().Video, "3440×1440")
	})

	// Back to the TV: switches to 2160p on its own, with a notice, no question.
	setScreen(tv)
	waitFor(t, "2160p on the TV", 15*time.Second, func() bool {
		return e.Settings().Resolution == "2160" && e.Status().State == "buffering" && strings.Contains(e.Status().Video, "3840×2160")
	})
	notes := notesOf(fp)
	if !strings.Contains(notes, "Recording at 2160p — Remembered for your 3840×2160 4K screen") {
		t.Errorf("notices:\n%s", notes)
	}
	mu.Lock()
	if len(asked) != 1 {
		t.Errorf("asked about a remembered screen")
	}
	last := saved[len(saved)-1]
	mu.Unlock()
	if last.Resolution != "2160" || last.LastScreen != "3840x2160" {
		t.Errorf("app wasn't told: %s %s", last.Resolution, last.LastScreen)
	}

	// "Don't show again": a third screen is just noted.
	ns = e.Settings()
	ns.ScreenPrompt = false
	e.Apply(ns)
	setScreen(CaptureSource{Kind: "monitor", Handle: 3, Width: 2560, Height: 1440, Label: "Laptop"})
	waitFor(t, "the third screen", 15*time.Second, func() bool { return e.Settings().LastScreen == "2560x1440" })
	mu.Lock()
	if len(asked) != 1 {
		t.Errorf("asked with the prompt turned off")
	}
	mu.Unlock()
}

// A screen change seen before the app was listening is delivered as soon
// as it starts listening.
func TestScreenChangeBeforeHandler(t *testing.T) {
	e, fp, _ := newTestEngine(t, func(s *Settings) {
		s.CaptureMode = "monitor"
		s.Resolution = "2160"
		s.LastScreen = "3840x2160"
	})
	fp.mu.Lock()
	fp.screen = &CaptureSource{Kind: "monitor", Handle: 2, Width: 3440, Height: 1440}
	fp.mu.Unlock()
	e.DisplayChanged()
	waitFor(t, "noted", 15*time.Second, func() bool { return e.Settings().LastScreen == "3440x1440" })
	got := make(chan ScreenChange, 1)
	e.SetScreenHandler(func(c ScreenChange) { got <- c })
	select {
	case c := <-got:
		if c.Screen != "3440x1440" {
			t.Errorf("got %+v", c)
		}
	case <-time.After(3 * time.Second):
		t.Error("the early screen change was lost")
	}
}
