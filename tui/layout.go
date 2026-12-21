package tui

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// glyphSet is every glyph the view draws of its own; a screen never
// spells one out.
type glyphSet struct {
	H      string `json:"h"`
	V      string `json:"v"`
	TL     string `json:"tl"`
	TR     string `json:"tr"`
	BL     string `json:"bl"`
	BR     string `json:"br"`
	Loop   string `json:"loop"`
	Ptr    string `json:"ptr"`
	Closed string `json:"closed"`
	Open   string `json:"open"`
	PlateL string `json:"plate_l"`
	PlateR string `json:"plate_r"`
	Bar    string `json:"bar"`
	Axis   string `json:"axis"`
	Window string `json:"window"`
}

type layoutFile struct {
	Glyphs map[string]glyphSet `json:"glyphs"`
	Tiers  struct {
		TwoPanes int `json:"two_panes"`
		Frames   int `json:"frames"`
		FloorW   int `json:"floor_w"`
		FloorH   int `json:"floor_h"`
		HomeTwo  int `json:"home_two_panes"`
	} `json:"tiers"`
	LeftShare map[string]int `json:"left_share"`
	LeftMin   int            `json:"left_min"`
	Tree      struct {
		Lead     int `json:"lead"`
		Name     int `json:"name"`
		NameMin  int `json:"name_min"`
		Status   int `json:"status"`
		Duration int `json:"duration"`
	} `json:"tree"`
	Home struct {
		Share int `json:"share"`
		Min   int `json:"min"`
		Max   int `json:"max"`
	} `json:"home"`
	StepShare       int `json:"step_share"`
	StepShareEvents int `json:"step_share_events"`
	StepGrowRows    int `json:"step_grow_rows"`
	FooterRows      int `json:"footer_rows"`
	WrapMin         int `json:"wrap_min"`
	IDFull          int `json:"id_full"`
	StepKeyW        int `json:"step_key_w"`
	FlowDurW        int `json:"flow_dur_w"`
	Header          struct {
		Params  int `json:"params"`
		Usually int `json:"usually"`
	} `json:"header"`
}

//go:embed layout.json
var layoutJSON []byte

// layout is the data the screens are drawn by; parsed once, checked by
// the package's tests, so a broken file never reaches a run.
var layout = mustLayout(layoutJSON)

func parseLayout(raw []byte) (*layoutFile, error) {
	var l layoutFile
	if err := json.Unmarshal(raw, &l); err != nil {
		return nil, fmt.Errorf("tui: layout.json: %w", err)
	}
	for _, name := range []string{"unicode", "ascii"} {
		g, ok := l.Glyphs[name]
		if !ok {
			return nil, fmt.Errorf("tui: layout.json: no %s glyph set", name)
		}
		// a glyph is one cell or none: widths are counts of runes
		for field, v := range map[string]string{"h": g.H, "v": g.V, "tl": g.TL, "tr": g.TR, "bl": g.BL, "br": g.BR,
			"ptr": g.Ptr, "closed": g.Closed, "open": g.Open, "bar": g.Bar, "axis": g.Axis, "window": g.Window} {
			if utf8.RuneCountInString(v) != 1 {
				return nil, fmt.Errorf("tui: layout.json: %s.%s must be one glyph, is %q", name, field, v)
			}
		}
		for field, v := range map[string]string{"loop": g.Loop, "plate_l": g.PlateL, "plate_r": g.PlateR} {
			if utf8.RuneCountInString(v) > 1 {
				return nil, fmt.Errorf("tui: layout.json: %s.%s must be one glyph or none, is %q", name, field, v)
			}
		}
	}
	for _, v := range []string{"flow", "tree", "timeline", "preview"} {
		if s := l.LeftShare[v]; s <= 0 || s >= 100 {
			return nil, fmt.Errorf("tui: layout.json: left_share.%s must be a percentage, is %d", v, s)
		}
	}
	for k, v := range map[string]int{"step_share": l.StepShare, "step_share_events": l.StepShareEvents} {
		if v <= 0 || v >= 100 {
			return nil, fmt.Errorf("tui: layout.json: %s must be a percentage, is %d", k, v)
		}
	}
	for k, v := range map[string]int{"id_full": l.IDFull, "step_key_w": l.StepKeyW, "flow_dur_w": l.FlowDurW} {
		if v < 1 {
			return nil, fmt.Errorf("tui: layout.json: %s must be at least 1", k)
		}
	}
	if l.Tiers.HomeTwo < l.Tiers.FloorW {
		return nil, fmt.Errorf("tui: layout.json: tiers.home_two_panes must be at least floor_w")
	}
	if t := l.Tree; t.Lead < 0 || t.NameMin < 1 || t.Name < t.NameMin || t.Status < 1 || t.Duration < 1 {
		return nil, fmt.Errorf("tui: layout.json: tree columns must be positive, name at least name_min")
	}
	if h := l.Home; h.Share <= 0 || h.Share >= 100 || h.Min < 1 || h.Max < h.Min {
		return nil, fmt.Errorf("tui: layout.json: home.share must be a percentage and min <= max")
	}
	if l.WrapMin < 1 {
		return nil, fmt.Errorf("tui: layout.json: wrap_min must be at least 1")
	}
	if l.FooterRows < 1 {
		return nil, fmt.Errorf("tui: layout.json: footer_rows must be at least 1")
	}
	if l.Tiers.FloorW <= 0 || l.Tiers.FloorW > l.Tiers.Frames || l.Tiers.Frames > l.Tiers.TwoPanes {
		return nil, fmt.Errorf("tui: layout.json: tiers must rise floor_w <= frames <= two_panes")
	}
	return &l, nil
}

func mustLayout(raw []byte) *layoutFile {
	l, err := parseLayout(raw)
	if err != nil {
		panic(err)
	}
	return l
}

func glyphsNamed(name string) *glyphSet {
	g := layout.Glyphs[name]
	return &g
}

// localeUTF8 reads the locale the way the C library does: LC_ALL, then
// LC_CTYPE, then LANG, the first one set deciding.
func localeUTF8(getenv func(string) string) bool {
	for _, k := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if v := getenv(k); v != "" {
			v = strings.ToLower(v)
			return strings.Contains(v, "utf-8") || strings.Contains(v, "utf8")
		}
	}
	return false
}

// glyphsFor resolves --glyphs. auto is unicode only on a UTF-8 locale; the
// terminal's own probe may still take it back to ascii once it is open.
func glyphsFor(mode string, getenv func(string) string) (*glyphSet, bool) {
	switch mode {
	case "unicode":
		return glyphsNamed("unicode"), false
	case "auto":
		if localeUTF8(getenv) {
			return glyphsNamed("unicode"), true
		}
	}
	return glyphsNamed("ascii"), false
}
