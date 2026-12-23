package main

// The performance overlay's layout and look: which rows and columns show,
// in what order, the three ready-made layouts, colors, hot limits and fonts.

import (
	"os"
	"path/filepath"
	"strings"
)

// StatsItem is one row or column and whether it shows.
type StatsItem struct {
	ID string `json:"id"`
	On bool   `json:"on"`
}

// Rows, top to bottom by default. "fps" is the game name with the FPS
// readout; "graph" is the frame-time line; the rest are table rows.
var (
	StatsRowIDs    = []string{"fps", "graph", "clock", "temp", "power", "usage", "memory"}
	StatsColumnIDs = []string{"gpu", "cpu"}
)

// The ready-made layouts: Detailed shows everything (the default), Medium
// shows FPS with temperatures and usage, Simple shows only FPS.
var statsPresets = map[string]struct{ rows, cols []string }{
	"detailed": {StatsRowIDs, StatsColumnIDs},
	"medium":   {[]string{"fps", "temp", "usage"}, StatsColumnIDs},
	"simple":   {[]string{"fps"}, StatsColumnIDs},
}

func has(l []string, v string) bool {
	for _, x := range l {
		if x == v {
			return true
		}
	}
	return false
}

// cleanItems keeps known ids once each in the given order and adds missing
// ones (off) at the end.
func cleanItems(in []StatsItem, ids []string) []StatsItem {
	out := []StatsItem{}
	seen := map[string]bool{}
	for _, it := range in {
		if has(ids, it.ID) && !seen[it.ID] {
			seen[it.ID] = true
			out = append(out, it)
		}
	}
	for _, id := range ids {
		if !seen[id] {
			out = append(out, StatsItem{ID: id})
		}
	}
	return out
}

// normalizeStatsLayout fills in rows and columns (carrying over a 2.12
// choice the first time), applies a ready-made layout's visibility while
// keeping the user's order, and makes sure something shows.
func normalizeStatsLayout(s *Settings) {
	if len(s.StatsRows) == 0 { // first run of 2.13: from the 2.12 switches
		table := s.StatsGPU || s.StatsCPU
		on := map[string]bool{"fps": s.StatsFPS, "graph": s.StatsGraph, "clock": table, "temp": table,
			"power": table, "usage": table, "memory": s.StatsMemory && table}
		for _, id := range StatsRowIDs {
			s.StatsRows = append(s.StatsRows, StatsItem{ID: id, On: on[id]})
		}
		s.StatsColumns = []StatsItem{{"gpu", s.StatsGPU}, {"cpu", s.StatsCPU}}
		if s.StatsLayout == "" || s.StatsLayout == "detailed" {
			s.StatsLayout = DetectStatsLayout(s.StatsRows, s.StatsColumns)
		}
	}
	s.StatsRows = cleanItems(s.StatsRows, StatsRowIDs)
	s.StatsColumns = cleanItems(s.StatsColumns, StatsColumnIDs)
	s.StatsLayout = oneOf(s.StatsLayout, []string{"detailed", "medium", "simple", "custom"}, "detailed")
	if p, ok := statsPresets[s.StatsLayout]; ok {
		for i := range s.StatsRows {
			s.StatsRows[i].On = has(p.rows, s.StatsRows[i].ID)
		}
		for i := range s.StatsColumns {
			s.StatsColumns[i].On = has(p.cols, s.StatsColumns[i].ID)
		}
	}
	any := false
	for _, r := range s.StatsRows {
		any = any || r.On
	}
	if !any { // never an empty overlay
		for i := range s.StatsRows {
			if s.StatsRows[i].ID == "fps" {
				s.StatsRows[i].On = true
			}
		}
	}
}

// DetectStatsLayout names the ready-made layout rows and columns match, or
// "custom".
func DetectStatsLayout(rows, cols []StatsItem) string {
	for _, name := range []string{"detailed", "medium", "simple"} {
		p := statsPresets[name]
		match := true
		for _, r := range rows {
			match = match && r.On == has(p.rows, r.ID)
		}
		for _, c := range cols {
			match = match && c.On == has(p.cols, c.ID)
		}
		if match {
			return name
		}
	}
	return "custom"
}

func visible(items []StatsItem) []string {
	var out []string
	for _, it := range items {
		if it.On {
			out = append(out, it.ID)
		}
	}
	return out
}

// ---------- colors ----------

// StatsPalette holds the overlay's colors as #RRGGBB.
type StatsPalette struct {
	Label      string `json:"label"`
	GPU        string `json:"gpu"`
	CPU        string `json:"cpu"`
	FPS        string `json:"fps"`
	Hot        string `json:"hot"`
	Graph      string `json:"graph"`
	Background string `json:"background"`
}

// DefaultStatsPalette is the classic look: white labels, green GPU, blue
// CPU, red FPS and hot values, a green graph on a near-black panel.
func DefaultStatsPalette() StatsPalette {
	return StatsPalette{Label: "#E8EAEC", GPU: "#8CCB2E", CPU: "#4BA3F0", FPS: "#FF4040", Hot: "#FF4D4D", Graph: "#8CCB2E", Background: "#0E1012"}
}

// Clean replaces missing or bad colors with the defaults.
func (p StatsPalette) Clean() StatsPalette {
	d := DefaultStatsPalette()
	fix := func(v, def string) string {
		if hexColor.MatchString(v) {
			return strings.ToUpper(v)
		}
		return def
	}
	return StatsPalette{fix(p.Label, d.Label), fix(p.GPU, d.GPU), fix(p.CPU, d.CPU), fix(p.FPS, d.FPS),
		fix(p.Hot, d.Hot), fix(p.Graph, d.Graph), fix(p.Background, d.Background)}
}

// ---------- fonts ----------

// StatsFont is a font the overlay can use: the built-in one, or one that
// comes with Windows (read from the Windows Fonts folder; never bundled).
type StatsFont struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Regular  string `json:"-"` // file names in the Windows Fonts folder
	SemiBold string `json:"-"`
	Bold     string `json:"-"`
}

var StatsFonts = []StatsFont{
	{ID: "barlow", Name: "Barlow Semi Condensed (built in)"},
	{"bahnschrift", "Bahnschrift", "bahnschrift.ttf", "bahnschrift.ttf", "bahnschrift.ttf"},
	{"segoe", "Segoe UI", "segoeui.ttf", "seguisb.ttf", "segoeuib.ttf"},
	{"arial", "Arial", "arial.ttf", "arialbd.ttf", "arialbd.ttf"},
	{"calibri", "Calibri", "calibri.ttf", "calibrib.ttf", "calibrib.ttf"},
	{"verdana", "Verdana", "verdana.ttf", "verdanab.ttf", "verdanab.ttf"},
	{"tahoma", "Tahoma", "tahoma.ttf", "tahomabd.ttf", "tahomabd.ttf"},
	{"trebuchet", "Trebuchet MS", "trebuc.ttf", "trebucbd.ttf", "trebucbd.ttf"},
	{"franklin", "Franklin Gothic", "framd.ttf", "framd.ttf", "framd.ttf"},
	{"consolas", "Consolas", "consola.ttf", "consolab.ttf", "consolab.ttf"},
	{"cascadia", "Cascadia Mono", "CascadiaMono.ttf", "CascadiaMono.ttf", "CascadiaMono.ttf"},
	{"impact", "Impact", "impact.ttf", "impact.ttf", "impact.ttf"},
	{"georgia", "Georgia", "georgia.ttf", "georgiab.ttf", "georgiab.ttf"},
}

// SystemFontsDir is the Windows Fonts folder ("" where there is none).
var SystemFontsDir = ""

// StatsFontByID finds a font, falling back to the built-in one.
func StatsFontByID(id string) StatsFont {
	for _, f := range StatsFonts {
		if f.ID == id {
			return f
		}
	}
	return StatsFonts[0]
}

// file is the path of one weight of a Windows font.
func (f StatsFont) file(weight string) string {
	name := map[string]string{"Medium": f.Regular, "SemiBold": f.SemiBold, "Bold": f.Bold}[weight]
	if name == "" || SystemFontsDir == "" {
		return ""
	}
	return filepath.Join(SystemFontsDir, name)
}

// AvailableStatsFonts lists the built-in font and the Windows fonts this PC has.
func AvailableStatsFonts() []StatsFont {
	out := []StatsFont{StatsFonts[0]}
	for _, f := range StatsFonts[1:] {
		if p := f.file("Medium"); p != "" {
			if _, err := os.Stat(p); err == nil {
				out = append(out, f)
			}
		}
	}
	return out
}
