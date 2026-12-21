package tui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dmitriyb/faber/config"
	"github.com/dmitriyb/faber/failure"
	"github.com/dmitriyb/faber/pipeline"
)

// Verifies 38b440a94d4c (test_tui scenario 36).
func TestLayoutFile(t *testing.T) {
	if _, err := parseLayout(layoutJSON); err != nil {
		t.Fatalf("the embedded layout file: %v", err)
	}
	if layout.Glyphs["ascii"].TL != "+" || layout.Glyphs["unicode"].TL != "╭" || layout.Glyphs["ascii"].Loop != "" {
		t.Errorf("glyph sets %+v", layout.Glyphs)
	}
	var base map[string]any
	if err := json.Unmarshal(layoutJSON, &base); err != nil {
		t.Fatal(err)
	}
	broken := func(edit func(map[string]any)) []byte {
		var l map[string]any
		json.Unmarshal(layoutJSON, &l)
		edit(l)
		raw, _ := json.Marshal(l)
		return raw
	}
	glyphs := func(l map[string]any, set string) map[string]any {
		return l["glyphs"].(map[string]any)[set].(map[string]any)
	}
	for name, raw := range map[string][]byte{
		"no ascii set":              broken(func(l map[string]any) { delete(l["glyphs"].(map[string]any), "ascii") }),
		"a two-cell corner":         broken(func(l map[string]any) { glyphs(l, "unicode")["tl"] = "╭─" }),
		"an empty rule glyph":       broken(func(l map[string]any) { glyphs(l, "ascii")["h"] = "" }),
		"a two-glyph plate":         broken(func(l map[string]any) { glyphs(l, "unicode")["plate_l"] = "▐▐" }),
		"a share past 100":          broken(func(l map[string]any) { l["left_share"].(map[string]any)["flow"] = 120 }),
		"no preview share":          broken(func(l map[string]any) { delete(l["left_share"].(map[string]any), "preview") }),
		"tiers that fall":           broken(func(l map[string]any) { l["tiers"].(map[string]any)["frames"] = 120 }),
		"a step share of 0":         broken(func(l map[string]any) { l["step_share"] = 0 }),
		"no footer rows":            broken(func(l map[string]any) { l["footer_rows"] = 0 }),
		"no step key column":        broken(func(l map[string]any) { delete(l, "step_key_w") }),
		"a tree name under its min": broken(func(l map[string]any) { l["tree"].(map[string]any)["name"] = 4 }),
		"a Home share past 100":     broken(func(l map[string]any) { l["home"].(map[string]any)["share"] = 100 }),
		"a home tier under the floor": broken(func(l map[string]any) {
			l["tiers"].(map[string]any)["home_two_panes"] = 20
		}),
		"not json": []byte("{"),
	} {
		if _, err := parseLayout(raw); err == nil {
			t.Errorf("%s: parsed", name)
		}
	}
}

// Verifies 38b440a94d4c (test_tui scenario 36).
func TestGlyphsFor(t *testing.T) {
	env := func(kv ...string) func(string) string {
		return func(k string) string {
			for i := 0; i+1 < len(kv); i += 2 {
				if kv[i] == k {
					return kv[i+1]
				}
			}
			return ""
		}
	}
	for _, c := range []struct {
		mode  string
		env   func(string) string
		want  string
		probe bool
	}{
		{"unicode", env(), "╭", false},
		{"ascii", env("LANG", "en_US.UTF-8"), "+", false},
		{"auto", env("LANG", "en_US.UTF-8"), "╭", true},
		{"auto", env("LANG", "en_US.utf8"), "╭", true},
		{"auto", env("LC_ALL", "C", "LANG", "en_US.UTF-8"), "+", false},
		{"auto", env("LC_CTYPE", "ru_RU.UTF-8", "LANG", "C"), "╭", true},
		{"auto", env(), "+", false},
		{"", env("LANG", "en_US.UTF-8"), "+", false},
	} {
		g, probe := glyphsFor(c.mode, c.env)
		if g.TL != c.want || probe != c.probe {
			t.Errorf("%q: corner %q probe %v, want %q %v", c.mode, g.TL, probe, c.want, c.probe)
		}
	}
}

// Verifies 38b440a94d4c (test_tui scenario 36).
func TestWideGlyphProbe(t *testing.T) {
	keys := make(chan key, 4)
	go readKeys(strings.NewReader("\x1b[12;3Rj\x1b[1;2R"), keys)
	var got []key
	for k := range keys {
		got = append(got, k)
	}
	if len(got) != 3 || got[0] != (key{name: "cpr", col: 3}) || got[1].r != 'j' || got[2] != (key{name: "cpr", col: 2}) {
		t.Fatalf("decoded %+v", got)
	}
	for _, c := range []struct {
		probing bool
		col     int
		want    string
	}{{true, 3, "+"}, {true, 2, "╭"}, {false, 3, "╭"}} {
		m := &model{st: style{g: glyphsNamed("unicode")}, probing: c.probing}
		if !m.handle(context.Background(), key{name: "cpr", col: c.col}) {
			t.Errorf("a cursor report quit the view")
		}
		if m.st.gl().TL != c.want || m.probing {
			t.Errorf("probing %v, column %d: corner %q (probing after: %v), want %q", c.probing, c.col, m.st.gl().TL, m.probing, c.want)
		}
	}
}

// Verifies 38b440a94d4c (test_tui scenario 37).
func TestPlate(t *testing.T) {
	row := "    " + style{color: true}.ident("review") + "  " + style{color: true}.dim("ok") + "        "
	uni := style{color: true, g: glyphsNamed("unicode")}
	got := uni.selectedRow(row)
	want := " " + sgrDim + "▐" + sgrReset + sgrPlate + "▸ " + sgrIdent + "review" + sgrReset + sgrPlate + "  " + sgrLift + "ok" + sgrReset + sgrPlate + sgrReset + sgrDim + "▌" + sgrReset
	if got != want {
		t.Errorf("unicode plate\n got %q\nwant %q", got, want)
	}
	if a := (style{color: true, g: glyphsNamed("ascii")}).selectedRow(row); strings.Contains(a, "▐") || strings.Contains(a, "▌") || !strings.HasPrefix(a, "  "+sgrPlate+"> ") {
		t.Errorf("ascii plate %q: no ends, the pointer on the plate", a)
	}
	if p := (style{g: glyphsNamed("unicode")}).selectedRow(stripSGR(row)); p != "  ▸ review  ok" {
		t.Errorf("without colour %q, want the pointer alone", p)
	}
	if strings.Contains(got, "\x1b[7m") {
		t.Errorf("inverse in the selection")
	}
}

// Verifies 1d5d7c4db2fe (test_tui scenario 42).
func TestWholeOrNothing(t *testing.T) {
	if fit("abc", 3) != "abc" || fit("abcd", 3) != "" {
		t.Errorf("fit cuts")
	}
	if got := fitParts([]string{"a=1", "b=2", "c=3"}, 7, "  "); got != "a=1  +2" {
		t.Errorf("fitParts %q", got)
	}
	if got := fitLead([]string{"now", "running", "usually 4m"}, 14, "   "); got != "now   running" {
		t.Errorf("fitLead %q", got)
	}
	if got := wordWrap("a  b", 9); len(got) != 1 || got[0] != "a  b" {
		t.Errorf("a line that fits lost its spacing: %q", got)
	}
	if got := wordWrap("review.verdict == approved && x", 14); strings.Join(got, "|") != "review.verdict|== approved &&|x" {
		t.Errorf("wordWrap %q", got)
	}
	if got := wordWrap("abcdefgh", 3); strings.Join(got, "|") != "abc|def|gh" {
		t.Errorf("a long word %q: split, never cut", got)
	}
	head, tail := splitCells(sgrIdent+"abcdef"+sgrReset, 3)
	if head != sgrIdent+"abc"+sgrReset || tail != sgrIdent+"def"+sgrReset {
		t.Errorf("splitCells %q %q", head, tail)
	}
}

// Verifies 1d5d7c4db2fe (test_tui scenario 38).
func TestSizeFloor(t *testing.T) {
	store, release := seedStore(t)
	defer release()
	m := testModel(t, store)
	for _, s := range [][2]int{{39, 24}, {80, 15}} {
		f := m.render(s[0], s[1])
		want := "need 40x16, have " + itoa(s[0]) + "x" + itoa(s[1])
		if strings.TrimSpace(stripSGR(f.rows[0])) != want || strings.TrimSpace(f.plain()) != want {
			t.Errorf("%v: %q", s, f.plain())
		}
	}
	if f := m.render(40, 16).plain(); strings.Contains(f, "need ") {
		t.Errorf("40x16 is the floor, drawn:\n%s", f)
	}
}

// Verifies 1d5d7c4db2fe (test_tui scenario 38).
func TestRunTiers(t *testing.T) {
	m := epicFlow(t)
	m.st.g = glyphsNamed("unicode")
	m.fsel = flowRow(t, m, "step", "epic/cycles@8/implement")
	two := m.render(100, 30).plain()
	if !strings.Contains(two, " │ STEP") || strings.Contains(two, "tab  STEP") {
		t.Errorf("100 columns: not two panes:\n%s", two)
	}
	one := m.render(99, 30).plain()
	if strings.Contains(one, " │ STEP") || !regexp.MustCompile(`(?m)^FLOW .*tab  STEP$`).MatchString(one) || !strings.Contains(one, "╮") {
		t.Errorf("99 columns: one pane with frames and the tab hint:\n%s", one)
	}
	lines := strings.Split(one, "\n")
	if strip := stripSGR(lines[len(lines)-4]); !strings.HasPrefix(strip, "implement   ok") {
		t.Errorf("the selected row's line under the pane: %q\n%s", strip, one)
	}
	m.handle(context.Background(), key{r: '\t'})
	step := m.render(99, 30).plain()
	if !regexp.MustCompile(`(?m)^▸ STEP .*tab  OUTPUT$`).MatchString(step) || strings.Contains(step, "╭─ ↺ cycles") {
		t.Errorf("tab: STEP in the whole width:\n%s", step)
	}
	m.handle(context.Background(), key{r: '\t'})
	if out := m.render(99, 30).plain(); !regexp.MustCompile(`(?m)^▸ OUTPUT .*tab  FLOW$`).MatchString(out) {
		t.Errorf("OUTPUT on the flow names the flow:\n%s", out)
	}
	m.handle(context.Background(), key{name: "esc"})
	for m.frows[flowRow(t, m, "open", "epic/cycles")].iter != 5 {
		m.handle(context.Background(), key{name: "left"})
	}
	m.fsel = flowRow(t, m, "step", "epic/cycles@5/review-cycle@1/review")
	if f := m.render(99, 30).plain(); !strings.Contains(f, "review   ok   3m00s   attempt 3") {
		t.Errorf("the selected row's line lacks the attempt:\n%s", f)
	}
	m.fsel = flowRow(t, m, "step", "epic/cycles@5/implement")
	m.handle(context.Background(), key{r: 'f'})
	m.fsel = flowRow(t, m, "step", "epic/cycles@8/implement")
	guides := m.render(79, 30).plain()
	if strings.Contains(guides, "╮") || strings.Contains(guides, "╯") || !strings.Contains(guides, "╭ ↺ cycles") || !strings.Contains(guides, "╰ until held: loop ended") {
		t.Errorf("79 columns: left guides only:\n%s", guides)
	}
	for _, l := range flowPane(m.st, m, 79, 30) {
		if vis(l) > 79 {
			t.Errorf("a flow line past the width: %q", l)
		}
	}
	if h := strings.Split(m.render(99, 30).plain(), "\n")[0]; strings.Contains(h, "20260902-170000-0000e9c0") || !strings.Contains(h, "run   0000e9c0") {
		t.Errorf("under 100 columns the header shows the id's tail: %q", h)
	}
}

// Verifies 1d5d7c4db2fe (test_tui scenario 39).
func TestKeysOverlay(t *testing.T) {
	store, release := seedStore(t)
	defer release()
	m := testModel(t, store)
	m.openRun("20260902-170408-d0feb66b")
	wide := m.render(221, 51).plain()
	if strings.Contains(wide, "? keys") {
		t.Errorf("a footer that fits folded:\n%s", wide)
	}
	m.handle(context.Background(), key{r: '?'})
	if m.keysOpen {
		t.Errorf("? opened the overlay over a footer that lists every key")
	}
	narrow := m.render(40, 20).plain()
	rows := strings.Split(strings.TrimRight(narrow, "\n"), "\n")
	if last := strings.TrimSpace(rows[len(rows)-1]); last != "? keys   q back" {
		t.Errorf("the folded footer %q:\n%s", last, narrow)
	}
	m.handle(context.Background(), key{r: '?'})
	over := m.render(40, 20).plain()
	for _, want := range []string{"KEYS   ? or esc closes", "j/k     move", "q       back"} {
		if !strings.Contains(over, want) {
			t.Errorf("the overlay lacks %q:\n%s", want, over)
		}
	}
	m.handle(context.Background(), key{name: "esc"})
	if m.keysOpen || m.screen != "run" {
		t.Errorf("esc: overlay %v screen %q, want the overlay closed and the run kept", m.keysOpen, m.screen)
	}
}

// funcBox answers every box with the outputs f gives for its node.
type funcBox struct {
	mu sync.Mutex
	at time.Time
	f  func(id string) map[string]any
}

func (b *funcBox) RunAttempt(ctx context.Context, box pipeline.BoxAttempt) (pipeline.BoxResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	start := b.at
	b.at = b.at.Add(time.Minute)
	raw, _ := json.Marshal(b.f(box.NodeID))
	return pipeline.BoxResult{Result: failure.Result{Status: failure.StatusOK, Payload: raw, Timing: failure.Timing{Started: start, Finished: b.at}}}, nil
}

// execRun runs yaml's epic through the real executor and opens its flow.
func execRun(t *testing.T, yaml string, f func(string) map[string]any) *model {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "orchestrator.yaml")
	if err := os.WriteFile(cfgPath, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, viols, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := config.Validate(cfg, viols); err != nil {
		t.Fatal(err)
	}
	ir, err := config.Desugar(cfg, "epic")
	if err != nil {
		t.Fatal(err)
	}
	store := failure.NewStore(t.TempDir(), nil)
	ex := &pipeline.Executor{Store: store, Boxes: &funcBox{at: t0, f: f}, Images: tagsFake{},
		Meta: pipeline.RunMeta{ConfigPath: cfgPath, Supplied: map[string]string{}}}
	const id = "20260902-170000-0000e9c1"
	ex.Execute(context.Background(), ir, config.Params{"subject": {Type: "string", Value: "s"}}, config.RunOptions{RunID: id}, nil)
	m := nestedModel(t, store, cfgPath)
	m.follow = false
	m.openRun(id)
	m.view = "flow"
	m.rebuildRows()
	return m
}

// exhaustConfig: prep's done is read by a when alone, merge waits on a
// loop, and the review never approves, so the loop runs to its cap.
var exhaustConfig = pullLoopConfig[:strings.Index(pullLoopConfig, "workflows:")] + `workflows:
  epic:
    params: {subject: {type: string, required: true}}
    steps:
      - id: prep
        use: impl
        with: {input: "${params.subject}"}
      - id: notes
        use: rev
        depends_on: [prep]
        when: steps.prep.done == true
        with: {input: "${params.subject}"}
      - id: review-cycle
        loop:
          max: 2
          until: steps.review.verdict == "approved" && steps.review.verdict != "blocked-on-a-very-long-reason"
          steps:
            - id: review
              use: rev
              with: {input: "${params.subject}"}
            - id: fix
              use: rev
              when: steps.review.verdict == "changes"
              with: {input: "${params.subject}"}
      - id: merge
        use: rev
        depends_on: [review-cycle]
        with: {input: "${params.subject}"}
`

func exhaustedRun(t *testing.T) *model {
	return execRun(t, exhaustConfig, func(id string) map[string]any {
		switch leaf(id) {
		case "prep":
			return map[string]any{"done": true, "note": "unread"}
		case "review":
			return map[string]any{"verdict": "changes"}
		}
		return map[string]any{"verdict": "pushed"}
	})
}

// Verifies 1d5d7c4db2fe (test_tui scenario 40).
func TestFlowSteersWithValues(t *testing.T) {
	m := epicFlow(t)
	m.fsel = flowRow(t, m, "step", "epic/cycles@8/implement")
	for m.frows[flowRow(t, m, "open", "epic/cycles")].iter != 5 {
		m.handle(context.Background(), key{name: "left"})
	}
	frame := m.render(221, 51).plain()
	for _, want := range []string{"implement     ok", "done=false", "x3 verdict=approved", "until held: loop ended", "until did not hold: next @6"} {
		if !strings.Contains(frame, want) {
			t.Errorf("cycle 5's flow lacks %q:\n%s", want, frame)
		}
	}
	for _, l := range strings.Split(frame, "\n")[5:] {
		left := strings.SplitN(l, " | ", 2)[0]
		for _, not := range []string{" if ", "when ", "steps[", "=="} {
			if strings.Contains(left, not) {
				t.Errorf("a condition on a flow row (%q): %q", not, left)
			}
		}
	}

	e := exhaustedRun(t)
	flow := e.render(221, 51).plain()
	if !strings.Contains(flow, "until never held: exhausted") || strings.Contains(flow, "note=") || !strings.Contains(flow, "done=true") {
		t.Errorf("the exhausted loop's verdict, the value a when reads, and none nothing reads:\n%s", flow)
	}
	if !strings.Contains(flow, "verdict=changes") {
		t.Errorf("the review's verdict steers fix and the loop:\n%s", flow)
	}
}

// Verifies 1d5d7c4db2fe (test_tui scenario 40).
func TestFlowStatusWidthOverIterations(t *testing.T) {
	m := epicFlow(t)
	m.fsel = flowRow(t, m, "step", "epic/cycles@8/implement")
	col := func() int {
		f := m.render(221, 51).plain()
		for _, l := range strings.Split(f, "\n") {
			if i := strings.Index(l, "implement     ok"); i >= 0 {
				return strings.Index(l[i:], "1m00s")
			}
		}
		t.Fatalf("no implement row:\n%s", f)
		return 0
	}
	at8 := col()
	for m.frows[flowRow(t, m, "open", "epic/cycles")].iter != 3 {
		m.handle(context.Background(), key{name: "left"})
	}
	m.fsel = flowRow(t, m, "step", "epic/cycles@3/review-cycle@2/review")
	m.handle(context.Background(), key{name: "left"})
	if f := m.render(221, 51).plain(); strings.Contains(f, "not needed") || strings.Contains(f, "not run") {
		t.Fatalf("cycle 3 round 1 should show no status wider than ok:\n%s", f)
	}
	if at3 := col(); at3 != at8 || at8 < len("implement     not needed") {
		t.Errorf("the durations sit at %d on cycle 8, %d on cycle 3; want one column past every status", at8, at3)
	}
}

// Verifies 38b440a94d4c (test_tui scenario 40).
func TestPagedFrameAccent(t *testing.T) {
	m := epicFlow(t)
	m.st = style{color: true, g: glyphsNamed("unicode")}
	m.fsel = flowRow(t, m, "step", "epic/cycles@8/implement")
	f := m.render(221, 51)
	var open string
	for _, l := range f.rows {
		if strings.Contains(stripSGR(l), "↺ cycles") {
			open = l
		}
	}
	if !strings.Contains(open, sgrAccent+"╭─") || strings.Contains(open, sgrAccent+"@") || strings.Contains(open, "\x1b[7m") {
		t.Errorf("the paged edge %q: the frame in the accent, the caption plain", open)
	}
	for _, l := range f.rows {
		if p := stripSGR(l); strings.HasPrefix(p, "  │") && strings.Contains(p, "implement") && !strings.HasPrefix(l, "  "+sgrAccent+"│") {
			t.Errorf("the paged frame's side bar is not the accent: %q", l)
		}
	}
	m.rfocus = "step"
	if raw := strings.Join(m.render(221, 51).rows, "\n"); !strings.Contains(raw, sgrAccent+"▸ STEP") {
		t.Errorf("the focused title is not the pointer in the accent")
	}
}

// Verifies 1d5d7c4db2fe (test_tui scenario 40).
func TestCaptionShortens(t *testing.T) {
	m := epicFlow(t)
	m.fsel = flowRow(t, m, "step", "epic/cycles@8/implement")
	for _, c := range []struct {
		w    int
		want string
	}{{34, "+- cycles  @8 of 8, up to 45 -"}, {33, "+- cycles  @8 of 8 -"}, {22, "+- cycles  @8 -"}} {
		var got string
		for _, l := range strings.Split(strings.Join(flowPane(m.st, m, c.w, 30), "\n"), "\n") {
			if strings.Contains(l, " cycles ") {
				got = l
			}
		}
		if !strings.Contains(got, c.want) || !strings.HasSuffix(strings.TrimRight(got, " "), "+") {
			t.Errorf("%d cells: %q, want %q and its corner", c.w, got, c.want)
		}
	}
}

// Verifies 1d5d7c4db2fe (test_tui scenario 41).
func TestStepGroups(t *testing.T) {
	e := exhaustedRun(t)
	e.fsel = flowRow(t, e, "step", "epic/review-cycle@2/fix")
	frame := e.render(221, 51).plain()
	for _, want := range []string{
		"| fix   ok   1m00s   attempt 1",
		"| review-cycle 2/2",
		"when      review.verdict == \"changes\"",
		"outputs   verdict   pushed",
	} {
		if !strings.Contains(frame, want) {
			t.Errorf("fix's STEP lacks %q:\n%s", want, frame)
		}
	}
	// the long until does not fit beside its outcome: every outcome goes under its condition
	if !regexp.MustCompile(`\| +held *\n.*until     review\.verdict == "approved" && review\.verdict != "blocked-on-a-very-long-reason" *\n.*\| +never held: exhausted *\n`).MatchString(frame) {
		t.Errorf("the outcomes are not under their conditions:\n%s", frame)
	}
	// short conditions keep their outcomes in one column
	m := epicFlow(t)
	m.fsel = flowRow(t, m, "step", "epic/cycles@8/implement")
	for m.frows[flowRow(t, m, "open", "epic/cycles")].iter != 3 {
		m.handle(context.Background(), key{name: "left"})
	}
	m.fsel = flowRow(t, m, "step", "epic/cycles@3/review-cycle@2/review")
	f := m.render(221, 51).plain()
	when := regexp.MustCompile(`when      implement\.done == false +held`).FindStringIndex(f)
	until := regexp.MustCompile(`until     review\.verdict == "approved"   held: loop ended`).FindStringIndex(f)
	if when == nil || until == nil {
		t.Fatalf("the why block of cycle 3's second review:\n%s", f)
	}
	lineStart := func(at int) int { return strings.LastIndex(f[:at], "\n") }
	if when[1]-lineStart(when[0]) != strings.Index(f[until[0]:], "held")+until[0]-lineStart(until[0])+len("held") {
		t.Errorf("the outcomes are not one column past the conditions:\n%s", f)
	}
	e.fsel = flowRow(t, e, "step", "epic/notes")
	if frame := e.render(221, 51).plain(); !strings.Contains(frame, "after     prep") {
		t.Errorf("notes waits on prep by depends_on alone:\n%s", frame)
	}
	// a narrow STEP puts every outcome under its condition
	e.fsel = flowRow(t, e, "step", "epic/review-cycle@2/fix")
	e.handle(context.Background(), key{r: '\t'})
	narrow := e.render(80, 30).plain()
	if !regexp.MustCompile(`(?m)^ +held$`).MatchString(narrow) || !regexp.MustCompile(`(?m)^ +never held: exhausted$`).MatchString(narrow) {
		t.Errorf("at 80 columns the outcomes do not go under their conditions:\n%s", narrow)
	}
	for _, l := range stepPane(e.st, e, 80, 30) {
		if strings.HasSuffix(stripSGR(l), "~") || vis(l) > 80 {
			t.Errorf("a cut or overlong STEP line %q", l)
		}
	}
}

// Verifies 1d5d7c4db2fe (test_tui scenario 41).
func TestStepOnALoopEdge(t *testing.T) {
	e := exhaustedRun(t)
	e.fsel = flowRow(t, e, "open", "epic/review-cycle")
	if frame := e.render(221, 51).plain(); !strings.Contains(frame, "| review-cycle\n") && !regexp.MustCompile(`(?m)\| review-cycle *$`).MatchString(frame) || !strings.Contains(frame, "never held: exhausted") {
		t.Errorf("the loop edge's STEP:\n%s", frame)
	}
	if got := strings.Join(stepSideOf(t, e), "\n"); !strings.Contains(got, "until") {
		t.Errorf("stepSide %q", got)
	}
}

// epicFlow is the executed epic on its flow.
func epicFlow(t *testing.T) *model {
	m := executedEpic(t)()
	m.view = "flow"
	m.rebuildRows()
	return m
}

func stepSideOf(t *testing.T, m *model) []string {
	t.Helper()
	out, ok := stepSide(m.st, m, 120)
	if !ok {
		t.Fatalf("no side STEP for %+v", m.frows[m.fsel])
	}
	for i := range out {
		out[i] = stripSGR(out[i])
	}
	return out
}

// Verifies 38b440a94d4c (test_tui scenario 43).
func TestBoxValuesAreSanitized(t *testing.T) {
	e := execRun(t, exhaustConfig, func(id string) map[string]any {
		if leaf(id) == "review" {
			return map[string]any{"verdict": "chan\nges\x1b]0;pwned\x07"}
		}
		return map[string]any{"verdict": "pushed", "done": true}
	})
	e.st = style{color: true, g: glyphsNamed("unicode")}
	e.fsel = flowRow(t, e, "step", "epic/review-cycle@2/review")
	for _, l := range e.render(221, 51).rows {
		if strings.Contains(l, "\x1b]") || strings.Contains(l, "\x07") || strings.Contains(l, "\n") {
			t.Errorf("box text reached the terminal raw: %q", l)
		}
	}
	if f := e.render(221, 51).plain(); !strings.Contains(f, "verdict=chan?ges?]0;pwned?") || !strings.Contains(f, "verdict   chan?ges?]0;pwned?") {
		t.Errorf("the flow and STEP do not show the sanitized value:\n%s", f)
	}
}

// Verifies 38b440a94d4c (test_tui scenario 36).
func TestProbeWiring(t *testing.T) {
	keys := make(chan key, 4)
	go readKeys(strings.NewReader("\x1b[1;5C\x1b[3;5~\x1b[1;3Rx"), keys)
	var got []key
	for k := range keys {
		got = append(got, k)
	}
	if len(got) != 2 || got[0] != (key{name: "cpr", col: 3}) || got[1].r != 'x' {
		t.Errorf("modified keys read as reports: %+v", got)
	}
	for _, c := range []struct {
		mode string
		want string
	}{{"unicode", "╭"}, {"ascii", "+"}} {
		if m := newApp(Options{}, config.UIOptions{Glyphs: c.mode}); m.st.gl().TL != c.want || m.probing {
			t.Errorf("--glyphs %s: corner %q, probing %v", c.mode, m.st.gl().TL, m.probing)
		}
	}
	var b strings.Builder
	m := &model{probing: true, st: style{g: glyphsNamed("unicode")}}
	m.startProbe(&b)
	if b.String() != probeGlyph || !strings.Contains(probeGlyph, "─\x1b[6n") {
		t.Errorf("the probe wrote %q", b.String())
	}
	m.handle(context.Background(), key{r: 'j'})
	m.handle(context.Background(), key{name: "cpr", col: 3})
	if m.st.gl().TL != "╭" {
		t.Errorf("a report after a keypress is not the probe's answer")
	}
	b.Reset()
	(&model{}).startProbe(&b)
	if b.Len() != 0 {
		t.Errorf("probed without --glyphs auto: %q", b.String())
	}
}

// Verifies 1d5d7c4db2fe (test_tui scenario 41).
func TestStepWhyAndWhere(t *testing.T) {
	e := exhaustedRun(t)
	e.fsel = flowRow(t, e, "step", "epic/merge")
	if f := e.render(221, 51).plain(); !strings.Contains(f, "after     review-cycle") || strings.Contains(f, "after     fix") {
		t.Errorf("merge waits on the loop by depends_on:\n%s", f)
	}
	m := epicFlow(t)
	m.fsel = flowRow(t, m, "step", "epic/cycles@8/review-cycle@1/review")
	f := m.render(221, 51).plain()
	if !regexp.MustCompile(`when      implement\.done == false +did not hold`).MatchString(f) {
		t.Errorf("a guard that skipped the step:\n%s", f)
	}
	one := m.render(99, 30).plain()
	rows := strings.Split(one, "\n")
	strip := ""
	for i, l := range rows {
		if strings.HasPrefix(l, "-----") && i > 5 {
			strip = rows[i+1]
		}
	}
	if !strings.Contains(strip, "review   not needed   when implement.done == false  did not hold") {
		t.Errorf("the selected row's line lacks its guard: %q", strip)
	}
}

// Verifies 1d5d7c4db2fe (test_tui scenario 40).
func TestUntilWhileLive(t *testing.T) {
	store, cfgPath, release := journalStore(t, roundsConfig, nestedRun{id: "20260902-170000-0001ive0", live: true,
		ok:     [][2]string{{"rounds@1/review-cycle@1/review", "approved"}},
		starts: []string{"rounds@2/review-cycle@1/review"}})
	defer release()
	m := nestedModel(t, store, cfgPath)
	m.follow = false
	m.openRun("20260902-170000-0001ive0")
	m.view = "flow"
	m.rebuildRows()
	m.fsel = flowRow(t, m, "step", "epic/rounds@2/review-cycle@1/review")
	f := m.render(221, 51).plain()
	// rounds' until is "false", nothing the run can check: its edge stays bare
	if strings.Count(f, "until not evaluated yet") != 1 || strings.Contains(f, "held") {
		t.Errorf("a running loop has no verdict yet:\n%s", f)
	}
	m.fsel = flowRow(t, m, "open", "epic/rounds") // its body is only a loop: the edge is where it pages
	m.handle(context.Background(), key{name: "left"})
	if f := m.render(221, 51).plain(); !strings.Contains(f, "until held: loop ended") || strings.Contains(f, "not evaluated") {
		t.Errorf("round 1's verdicts:\n%s", f)
	}
}

// genWhenConfig: the generate's workflow and the epic both have a merge,
// only the instance's carries a guard.
var genWhenConfig = roundsGenConfig[:strings.Index(roundsGenConfig, "workflows:")] + `workflows:
  one:
    params: {input: {type: string, required: true}}
    steps:
      - id: work
        use: rev
        with: {input: "${params.input}"}
      - id: merge
        use: rev
        depends_on: [work]
        when: steps.work.verdict == "approved"
        with: {input: "${params.input}"}
  epic:
    params: {subject: {type: string, required: true}}
    steps:
      - id: list
        use: lst
        with: {input: "${params.subject}"}
      - id: tasks
        generate:
          source: "${steps.list.items}"
          workflow: one
          with: {input: "${item.id}"}
      - id: merge
        use: rev
        depends_on: [tasks]
        with: {input: "${params.subject}"}
`

// Verifies 1d5d7c4db2fe (test_tui scenario 35).
func TestInstanceStepReadsItsWorkflow(t *testing.T) {
	store, cfgPath, release := journalStore(t, genWhenConfig)
	defer release()
	cfg, viols, err := config.Load(cfgPath)
	if err != nil || config.Validate(cfg, viols) != nil {
		t.Fatalf("config: %v %v", err, viols)
	}
	ir, _ := config.Desugar(cfg, "epic")
	irHash, _ := config.HashIR(ir)
	const id = "20260902-170000-0gen0when"
	j, err := store.Begin(failure.Header{RunID: id, ConfigPath: cfgPath, Workflow: "epic", Params: map[string]string{"subject": "s"}, IRHash: irHash, IRVersion: ir.IRVersion, Started: t0})
	if err != nil {
		t.Fatal(err)
	}
	at := t0
	ok := func(step, payload string) {
		j.AppendStart(failure.StartRecord{StepID: "epic/" + step, Attempt: 1, Started: at})
		j.AppendResult(failure.ResultRecord{StepID: "epic/" + step, InputHash: "h-" + step, Result: okRes(at, at.Add(time.Minute), payload)})
		at = at.Add(2 * time.Minute)
	}
	ok("list", `{"items":{"items":[{"id":"A"}]}}`)
	ok("tasks", `{"count":1,"ids":["A"]}`)
	ok("tasks[A]/work", `{"verdict":"approved"}`)
	ok("tasks[A]/merge", `{"verdict":"pushed"}`)
	j.Close()
	e := nestedModel(t, store, cfgPath)
	e.follow = false
	e.openRun(id)
	e.view = "flow"
	e.rebuildRows()
	e.fsel = flowRow(t, e, "step", "epic/merge")
	if f := e.render(221, 51).plain(); !strings.Contains(f, "after     tasks") || strings.Contains(f, "when      work") {
		t.Errorf("the epic's merge:\n%s", f)
	}
	for i := 0; i < 20; i++ { // map order picked the workflow before: every try must agree
		n, nir := e.run.nodeOf("epic/tasks[A]/merge")
		if n == nil || n.When == nil || nir == nil || nir.Workflow != "one" {
			t.Fatalf("the instance's merge resolved to %+v", n)
		}
	}
	e.fsel = flowRow(t, e, "gen", "epic/tasks")
	e.handle(context.Background(), key{name: "enter"})
	e.handle(context.Background(), key{name: "enter"})
	e.fsel = flowRow(t, e, "step", "epic/tasks[A]/merge")
	if f := e.render(221, 51).plain(); !strings.Contains(f, `when      work.verdict == "approved"   held`) || !strings.Contains(f, "after     work") {
		t.Errorf("the instance's merge shows its own guard and order:\n%s", f)
	}
}

// Verifies 1d5d7c4db2fe (test_tui scenarios 38, 39).
func TestOnePaneAndOverlay(t *testing.T) {
	store, release := seedStore(t)
	defer release()
	m := testModel(t, store)
	m.openRun("20260902-170408-d0feb66b")
	m.handle(context.Background(), key{r: '\t'})
	step := m.render(90, 30).plain()
	if !regexp.MustCompile(`(?m)^> STEP .*tab  OUTPUT$`).MatchString(step) {
		t.Errorf("STEP's title says where tab goes:\n%s", step)
	}
	m.handle(context.Background(), key{r: '\t'})
	if out := m.render(90, 30).plain(); !regexp.MustCompile(`(?m)^> OUTPUT .*tab  STEPS$`).MatchString(out) {
		t.Errorf("OUTPUT's title says where tab goes:\n%s", out)
	}
	m.handle(context.Background(), key{r: '\t'})
	tree := m.render(40, 16).plain()
	if !strings.Contains(tree, "not reached") {
		t.Errorf("the tree at 40 columns cuts its statuses:\n%s", tree)
	}
	for _, l := range treePane(m.st, m, 40, 16) {
		if vis(l) > 40 {
			t.Errorf("a tree line past the width: %q", l)
		}
	}
	m.handle(context.Background(), key{r: '?'})
	over := m.render(40, 16).plain()
	for _, k := range m.footerKeys {
		if !strings.Contains(over, k[0]+" ") || !strings.Contains(over, k[1]) {
			t.Errorf("at the floor the overlay drops %v:\n%s", k, over)
		}
	}
	m.handle(context.Background(), key{r: 'q'})
	if m.screen != "run" || !m.keysOpen {
		t.Errorf("q under the overlay acted on the screen: %q, open %v", m.screen, m.keysOpen)
	}
	m.render(221, 51)
	if m.keysOpen {
		t.Errorf("the overlay outlived the fold")
	}
	m.run.Replay.Header.Params["repo"] = strings.Repeat("x", 60)
	if h := strings.Split(m.render(110, 30).plain(), "\n")[0]; strings.Contains(h, "repo=") || !strings.Contains(h, "item=I-1") {
		t.Errorf("a param that does not fit is not left out whole: %q", h)
	}
}

// Verifies 1d5d7c4db2fe (test_tui scenario 40).
func TestSelectedCaptionKeepsItsCorner(t *testing.T) {
	store, cfgPath, release := journalStore(t, roundsConfig, nestedRun{id: "20260902-170000-0001ive0", live: true,
		ok:     [][2]string{{"rounds@1/review-cycle@1/review", "approved"}},
		starts: []string{"rounds@2/review-cycle@1/review"}})
	defer release()
	m := nestedModel(t, store, cfgPath)
	m.follow = false
	m.openRun("20260902-170000-0001ive0")
	m.view = "flow"
	m.rebuildRows()
	m.fsel = flowRow(t, m, "open", "epic/rounds")
	// colour adds only the plate's ends, so the rule after the caption keeps its length
	for _, size := range [][2]int{{221, 51}, {90, 30}} {
		m.st = style{g: glyphsNamed("unicode")}
		plain := strings.Split(m.render(size[0], size[1]).plain(), "\n")
		m.st = style{color: true, g: glyphsNamed("unicode")}
		col := strings.Split(strings.NewReplacer("▐", " ", "▌", " ").Replace(m.render(size[0], size[1]).plain()), "\n")
		for i := range plain {
			if strings.TrimRight(plain[i], " ") != strings.TrimRight(col[i], " ") {
				t.Errorf("%v: colour moved the text:\n plain %q\ncolour %q", size, plain[i], col[i])
			}
		}
	}
	m.st = style{}
	shortened := false
	for w := 20; w <= 40; w++ {
		for _, l := range flowPane(m.st, m, w, 20) {
			p := strings.TrimRight(stripSGR(l), " ")
			if !strings.Contains(p, "> rounds") {
				continue
			}
			if vis(p) > w || !strings.HasSuffix(p, "+") {
				t.Errorf("%d cells: the selected edge %q outgrows its corner", w, p)
			}
			shortened = shortened || !strings.Contains(p, "up to")
		}
	}
	if !shortened {
		t.Errorf("no width shortened the selected caption: the check never ran at its edge")
	}
}

// Verifies 1d5d7c4db2fe (test_tui scenario 38).
func TestHomeOnePane(t *testing.T) {
	store, release := seedStore(t)
	defer release()
	m := testModel(t, store)
	two := m.render(80, 24).plain()
	if !strings.Contains(two, "PROJECT") || !strings.Contains(two, "RUNS") || strings.Contains(two, "tab  ") {
		t.Errorf("80 columns: Home's two panes:\n%s", two)
	}
	runs := m.render(45, 16).plain()
	if !regexp.MustCompile(`(?m)^RUNS .*tab  PROJECT$`).MatchString(runs) || strings.Contains(runs, "PREFLIGHT") || !strings.Contains(runs, "4fc8c4f3  LIVE") {
		t.Errorf("45 columns: the runs alone, the whole width:\n%s", runs)
	}
	floor := m.render(40, 16).plain()
	if h := strings.Split(floor, "\n")[0]; strings.Contains(h, "19:49") || !strings.HasSuffix(strings.TrimRight(h, " "), "testdata/reference.yaml") || !strings.Contains(h, "~") {
		t.Errorf("at the floor the clock gives way and the path keeps its tail: %q", h)
	}
	if strings.Contains(floor, "tab  PROJECT") {
		t.Errorf("a hint that does not fit beside the title is drawn:\n%s", floor)
	}
	band := strings.Split(m.render(45, 16).plain(), "\n")[0]
	if strings.TrimRight(band, " ") != "faber   ../config/testdata/reference.yaml" {
		t.Errorf("where the path fits and the clock does not: %q", band)
	}
	m.handle(context.Background(), key{r: '\t'})
	if f := m.render(75, 24).plain(); !strings.Contains(f, "tab  PROJECT") && !strings.Contains(f, "tab  RUNS") {
		t.Errorf("75 columns: one pane with no tab hint:\n%s", f)
	}
	proj := m.render(79, 24).plain()
	if !regexp.MustCompile(`(?m)^PROJECT .*tab  RUNS$`).MatchString(proj) || !strings.Contains(proj, "PREFLIGHT") || strings.Contains(proj, "run id") {
		t.Errorf("tab: the project alone:\n%s", proj)
	}
	m.pfDrill = "keys"
	if f := m.render(60, 20).plain(); strings.Contains(f, "tab  RUNS") {
		t.Errorf("the drill-down answers no tab, yet its title names one:\n%s", f)
	}
}

// Verifies 1d5d7c4db2fe (test_tui scenario 41).
func TestNarrowValuesGoUnderTheirNames(t *testing.T) {
	long := strings.Repeat("word ", 30)
	lines := outputsBlock(style{}, 40, map[string]any{"implementation_summary_text": long, "ok": true})
	text := 0
	for _, l := range lines {
		if vis(l) > 40 {
			t.Errorf("an output line past the width: %q", l)
		}
		if strings.Contains(l, "word") {
			text += strings.Count(l, "word")
		}
	}
	if text != 30 || !strings.Contains(lines[0], "outputs   implementation_summary_text") {
		t.Errorf("the value is not whole under its name (%d words):\n%s", text, strings.Join(lines, "\n"))
	}
	// a problem's reason in a column narrower than wrap_min is left out, not a column of letters
	cl := []PreflightClass{{Name: "keys", State: "MISSING", Detail: "1 of 1", Items: []PreflightItem{{Who: "implementer", What: "key file not found"}}}}
	for _, l := range checklistLines(style{}, cl, 26, 2, -1) {
		if t2 := strings.TrimSpace(l); t2 == "not found" || t2 == "key file" {
			t.Errorf("a reason wrapped in a column under wrap_min: %q", l)
		}
	}
}

// nestedGenConfig: a generate whose workflow holds a generate of its own.
var nestedGenConfig = roundsGenConfig[:strings.Index(roundsGenConfig, "workflows:")] + `workflows:
  leaf:
    params: {input: {type: string, required: true}}
    steps:
      - id: b
        use: rev
        when: params.input == "B"
        with: {input: "${params.input}"}
  mid:
    params: {input: {type: string, required: true}}
    steps:
      - id: sub
        use: lst
        with: {input: "${params.input}"}
      - id: inner
        generate:
          source: "${steps.sub.items}"
          workflow: leaf
          with: {input: "${item.id}"}
  epic:
    params: {subject: {type: string, required: true}}
    steps:
      - id: list
        use: lst
        with: {input: "${params.subject}"}
      - id: tasks
        generate:
          source: "${steps.list.items}"
          workflow: mid
          with: {input: "${item.id}"}
`

// Verifies 1d5d7c4db2fe (test_tui scenario 35).
func TestNestedInstanceNode(t *testing.T) {
	store, cfgPath, release := journalStore(t, nestedGenConfig)
	defer release()
	cfg, viols, err := config.Load(cfgPath)
	if err != nil || config.Validate(cfg, viols) != nil {
		t.Fatalf("config: %v %v", err, viols)
	}
	ir, _ := config.Desugar(cfg, "epic")
	irHash, _ := config.HashIR(ir)
	const id = "20260902-170000-0nested00"
	j, err := store.Begin(failure.Header{RunID: id, ConfigPath: cfgPath, Workflow: "epic", Params: map[string]string{"subject": "s"}, IRHash: irHash, IRVersion: ir.IRVersion, Started: t0})
	if err != nil {
		t.Fatal(err)
	}
	j.Close()
	m := nestedModel(t, store, cfgPath)
	m.openRun(id)
	n, nir := m.run.nodeOf("epic/tasks[A]/inner[B]/b")
	if n == nil || n.When == nil || nir == nil || nir.Workflow != "leaf" {
		t.Errorf("a generate's instance inside an instance resolved to %+v", n)
	}
	if n, _ := m.run.nodeOf("epic/tasks[A]/inner"); n == nil || n.Gen == nil || n.Gen.Workflow != "leaf" {
		t.Errorf("the inner generate resolved to %+v", n)
	}
}

// Verifies 1d5d7c4db2fe (test_tui scenario 38).
func TestWorkflowOnePane(t *testing.T) {
	store, release := seedStore(t)
	defer release()
	m := testModel(t, store)
	m.openWorkflow("task")
	if f := m.render(100, 30).plain(); !strings.Contains(f, " | > PARAMS") || strings.Contains(f, "tab  DETAILS") {
		t.Errorf("100 columns: two panes:\n%s", f)
	}
	flow := m.render(99, 30).plain()
	if !regexp.MustCompile(`(?m)^FLOW .*tab  DETAILS$`).MatchString(flow) || strings.Contains(flow, "PARAMS") {
		t.Errorf("99 columns: the flow alone:\n%s", flow)
	}
	m.handle(context.Background(), key{r: '\t'})
	det := m.render(60, 24).plain()
	if !regexp.MustCompile(`(?m)^> DETAILS .*tab  FLOW$`).MatchString(det) || !regexp.MustCompile(`(?m)^v NEEDS .*   \d+ MISSING$`).MatchString(det) || strings.Contains(det, "implement     p50") {
		t.Errorf("tab: the details alone, NEEDS keeping its verdict:\n%s", det)
	}
	m.handle(context.Background(), key{r: '\t'})
	m.handle(context.Background(), key{r: 't'})
	if f := m.render(99, 30).plain(); !regexp.MustCompile(`(?m)^STEPS .*tab  DETAILS$`).MatchString(f) {
		t.Errorf("the tree alone:\n%s", f)
	}
	m.handle(context.Background(), key{r: '\t'})
	if f := m.render(99, 30).plain(); !regexp.MustCompile(`(?m)^> DETAILS .*tab  STEPS$`).MatchString(f) {
		t.Errorf("the details name the tree as where tab goes:\n%s", f)
	}
	if got := fitVerdict("4 images   3 roles   4 templates   13 MISSING", 31); got != "4 images   3 roles   13 MISSING" {
		t.Errorf("fitVerdict %q: the verdict stays, the counts before it go", got)
	}
	if got := fitVerdict("4 images   13 MISSING", 10); got != "13 MISSING" {
		t.Errorf("fitVerdict %q", got)
	}
}
