package main

import (
	"strings"
	"testing"
)

func TestGeometryCappedToCodecLimit(t *testing.T) {
	cases := []struct {
		res, codec string
		w, h       int
		wantW      int
		wantH      int
		capped     bool
	}{
		{"2160", "h264", 3440, 1440, 4096, 1714, true}, // Tyler's case: 5160x2160 is too wide
		{"2160", "hevc", 3440, 1440, 5160, 2160, false},
		{"2160", "h264", 3840, 2160, 3840, 2160, false},
		{"native", "h264", 3440, 1440, 3440, 1440, false},
		{"native", "h264", 5120, 1440, 4096, 1152, true}, // super ultrawide at native
		{"native", "av1", 7680, 4320, 7680, 4320, false},
		{"1440", "h264", 5120, 1440, 4096, 1152, true},
		{"1080", "h264", 3440, 1440, 2580, 1080, false},
	}
	for _, c := range cases {
		s := DefaultSettings("/v")
		s.Resolution, s.Codec = c.res, c.codec
		g := ComputeGeometry(s, c.w, c.h)
		if g.Width != c.wantW || g.Height != c.wantH || g.Capped != c.capped {
			t.Errorf("%s %s on %dx%d: got %dx%d capped=%v, want %dx%d capped=%v", c.res, c.codec, c.w, c.h, g.Width, g.Height, g.Capped, c.wantW, c.wantH, c.capped)
		}
		if err := ValidateGeometry(s, g); err != nil {
			t.Errorf("%s %s on %dx%d still fails: %v", c.res, c.codec, c.w, c.h, err)
		}
		if g.Width%2 != 0 || g.Height%2 != 0 {
			t.Errorf("odd size %dx%d", g.Width, g.Height)
		}
	}
	s := DefaultSettings("/v")
	s.Resolution, s.Codec = "2160", "h264"
	if d := DescribeVideo(s, CaptureSource{Width: 3440, Height: 1440}); !strings.Contains(d, "4096×1714 (codec limit)") {
		t.Errorf("describe: %s", d)
	}
}

func TestDecideScreen(t *testing.T) {
	s := DefaultSettings("/v")
	s.Resolution, s.Codec = "2160", "h264"

	s.LastScreen = ""
	if d := DecideScreen(s, "3840x2160"); !d.Changed || d.Ask || d.Apply != "" {
		t.Errorf("first screen should just be noted: %+v", d)
	}
	s.LastScreen = "3840x2160"
	if d := DecideScreen(s, "3840x2160"); d.Changed {
		t.Errorf("same screen: %+v", d)
	}
	if d := DecideScreen(s, "3440x1440"); !d.Ask || d.Apply != "" {
		t.Errorf("new screen should ask: %+v", d)
	}
	s.ScreenResolutions = map[string]string{"3440x1440": "native"}
	if d := DecideScreen(s, "3440x1440"); d.Ask || d.Apply != "native" {
		t.Errorf("remembered screen should switch: %+v", d)
	}
	s.Resolution = "native"
	if d := DecideScreen(s, "3440x1440"); d.Ask || d.Apply != "" {
		t.Errorf("already on the remembered setting: %+v", d)
	}
	s.ScreenResolutions = nil
	if d := DecideScreen(s, "2560x1440"); d.Ask {
		t.Errorf("native follows the screen, no need to ask: %+v", d)
	}
	if d := DecideScreen(s, "5120x1440"); !d.Ask {
		t.Errorf("native too wide for H.264 should ask: %+v", d)
	}
	s.Resolution, s.ScreenPrompt = "2160", false
	if d := DecideScreen(s, "3440x1440"); d.Ask {
		t.Errorf("don't show again: %+v", d)
	}
}

func TestScreenChoices(t *testing.T) {
	s := DefaultSettings("/v")
	s.Resolution, s.Codec = "2160", "h264"
	got := map[string]ScreenChoice{}
	var order []string
	for _, c := range ScreenChoices(s, 3440, 1440) {
		got[c.Value] = c
		order = append(order, c.Value)
	}
	if strings.Join(order, ",") != "native,2160,1440,1080,720" {
		t.Errorf("order %v", order)
	}
	if c := got["native"]; c.Width != 3440 || c.Height != 1440 || c.Note != "matches this screen" {
		t.Errorf("native %+v", c)
	}
	if c := got["2160"]; c.Width != 4096 || !strings.Contains(c.Note, "too big for H.264") {
		t.Errorf("2160 %+v", c)
	}
	if c := got["1440"]; c.Note != "same as native" {
		t.Errorf("1440 %+v", c)
	}
	if c := got["1080"]; c.Width != 2580 || c.Height != 1080 || c.Note != "" {
		t.Errorf("1080 %+v", c)
	}
	s.Codec = "hevc"
	if c := ScreenChoices(s, 3440, 1440)[1]; c.Note != "upscaled" || c.Width != 5160 {
		t.Errorf("hevc 2160 %+v", c)
	}
	s.Resolution = "custom"
	if l := ScreenChoices(s, 3440, 1440); l[len(l)-1].Value != "custom" {
		t.Error("a custom setting should stay on the list")
	}
	if DescribeScreen(3440, 1440) != "3440×1440 ultrawide" || DescribeScreen(3840, 2160) != "3840×2160 4K" || DescribeScreen(5120, 1440) != "5120×1440 super ultrawide" || DescribeScreen(1920, 1080) != "1920×1080" {
		t.Error("screen names")
	}
}

func TestScreenSettingsNormalize(t *testing.T) {
	d := DefaultSettings("/v")
	if !d.ScreenPrompt {
		t.Error("should ask by default")
	}
	s := d
	s.ScreenResolutions = map[string]string{"3440x1440": "native", "3840x2160": "2160", "junk": "native", "1920x1080": "999p", "100x100": "native"}
	s.LastScreen = "nonsense"
	s.Normalize(d)
	if len(s.ScreenResolutions) != 2 || s.ScreenResolutions["3440x1440"] != "native" || s.ScreenResolutions["3840x2160"] != "2160" {
		t.Errorf("cleanup: %v", s.ScreenResolutions)
	}
	if s.LastScreen != "" {
		t.Errorf("bad last screen kept: %q", s.LastScreen)
	}
}
