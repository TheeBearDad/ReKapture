//go:build linux

package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var bank = ForegroundApp{PID: 77, Exe: "BankApp.exe", Title: "My Bank - Accounts", Path: `C:\Program Files\BankApp\BankApp.exe`}

func notesOf(fp *fakePlatform) string {
	fp.mu.Lock()
	defer fp.mu.Unlock()
	return strings.Join(fp.notes, "\n")
}

// Instant Replay stops (and its buffer is thrown away) while a blocked app
// is in front; saving, recording and screenshots are refused; capture comes
// back when you switch away.
func TestBlockedAppPausesReplay(t *testing.T) {
	e, fp, s := newTestEngine(t, func(s *Settings) {
		s.BlockedApps = []BlockedApp{{Exe: "bankapp.exe", Name: "My Bank"}}
	})
	waitFor(t, "buffering", 15*time.Second, func() bool { return e.Status().State == "buffering" && e.Status().BufferSeconds >= 3 })

	fp.setForeground(bank, true)
	waitFor(t, "capture to pause", 5*time.Second, func() bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return !e.running
	})
	st := e.Status()
	if st.State != "paused" || st.Blocked != "My Bank" {
		t.Errorf("status %q blocked %q", st.State, st.Blocked)
	}
	time.Sleep(1500 * time.Millisecond)
	if left, _ := filepath.Glob(filepath.Join(s.OutputDir, BufferDirName, "*")); len(left) != 0 {
		t.Errorf("buffer with the blocked app's moment kept: %v", left)
	}
	e.SaveReplay()
	e.StartRecording()
	e.Screenshot()
	time.Sleep(1200 * time.Millisecond)
	notes := notesOf(fp)
	for _, want := range []string{"Capture paused — My Bank is on screen", "Capture is paused — My Bank", "Can't record right now — My Bank", "Screenshot skipped — My Bank"} {
		if !strings.Contains(notes, want) {
			t.Errorf("missing notice %q in:\n%s", want, notes)
		}
	}
	if e.Recording() || e.Status().State != "paused" {
		t.Errorf("should still be paused, state %s", e.Status().State)
	}
	if c, _ := filepath.Glob(filepath.Join(s.OutputDir, "*", "*.*")); len(c) != 0 {
		t.Errorf("nothing should be saved while blocked: %v", c)
	}
	// Never treated as a game.
	if g := e.Settings().Games; len(g) != 0 {
		t.Errorf("blocked app added to games: %+v", g)
	}

	fp.setForeground(ForegroundApp{Shell: true}, true)
	waitFor(t, "capture to resume", 15*time.Second, func() bool { return e.Status().State == "buffering" })
}

// A recording is saved when a blocked app comes to the front, ending just
// before it appeared, and capture stays off until you switch away.
func TestBlockedAppStopsRecording(t *testing.T) {
	e, fp, s := newTestEngine(t, func(s *Settings) {
		s.ReplayEnabled = false
		s.BlockedApps = []BlockedApp{{Exe: "BankApp.exe"}}
	})
	e.StartRecording()
	waitFor(t, "recording", 10*time.Second, func() bool { return e.Status().State == "recording" && e.running })
	time.Sleep(6 * time.Second)
	fp.setForeground(bank, true)
	waitFor(t, "recording saved", 25*time.Second, func() bool {
		return !e.Recording() && len(findClips(t, s.OutputDir, "Recording")) == 1 && e.Status().Finalizing == 0
	})
	dur := atof(ffprobe(t, findClips(t, s.OutputDir, "Recording")[0]).Format.Duration)
	if dur < 3.5 || dur > 7 {
		t.Errorf("recording %.2fs, want about 5-6s (trimmed)", dur)
	}
	if st := e.Status(); st.State != "paused" || st.Blocked != "BankApp" {
		t.Errorf("after: %s %q", st.State, st.Blocked)
	}
}

// Window capture never starts on a blocked program, even in the background.
func TestBlockedWindowNeverCaptured(t *testing.T) {
	e, fp, _ := newTestEngine(t, func(s *Settings) {
		s.CaptureMode = "window"
		s.WindowExe = "BankApp.exe"
		s.BlockedApps = []BlockedApp{{Exe: "BankApp.exe", Name: "My Bank"}}
	})
	time.Sleep(2500 * time.Millisecond)
	fp.mu.Lock()
	asked := len(fp.resolved)
	fp.mu.Unlock()
	if asked != 0 || e.Status().State != "paused" {
		t.Errorf("captured a blocked window: %d starts, state %s", asked, e.Status().State)
	}
}

func TestNormalizeBlocked(t *testing.T) {
	got := normalizeBlocked([]BlockedApp{
		{Exe: " 1Password "}, {Exe: `C:\Apps\Signal.exe`, Name: "Signal"}, {Exe: "1PASSWORD.EXE"}, {Exe: ""}, {Exe: "  "},
	})
	if len(got) != 2 || got[0] != (BlockedApp{"1Password.exe", "1Password"}) || got[1] != (BlockedApp{"Signal.exe", "Signal"}) {
		t.Errorf("got %+v", got)
	}
	if BlockedBy("signal.EXE", got) != "Signal" || BlockedBy("Game.exe", got) != "" || BlockedBy("", got) != "" {
		t.Error("matching")
	}
	var many []BlockedApp
	for i := 0; i < 100; i++ {
		many = append(many, BlockedApp{Exe: string(rune('a'+i%26)) + strings.Repeat("x", i) + ".exe"})
	}
	if n := len(normalizeBlocked(many)); n != maxBlocked {
		t.Errorf("cap: %d", n)
	}
}
