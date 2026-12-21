package tui

import (
	"context"
	"fmt"
	"github.com/dmitriyb/faber/config"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/dmitriyb/faber/pipeline"
)

// Verifies f392ecd71cd1 and 3fe064781899 (test_tui scenario 23).
func TestStepShowsHookEvents(t *testing.T) {
	store, release := seedStore(t)
	defer release()
	m := testModel(t, store)
	m.openRun("20260902-170408-d0feb66b")
	m.sel = 0
	m.handle(context.Background(), key{r: 'n'})
	frame := m.render(221, 51).plain()
	for _, want := range []string{
		"hook events   3   1 malformed",
		"> push_verify   from fetch-change   ok",
		"> checks_read   from fetch-change   FAIL",
		"malformed   line 4: not a JSON object",
		"subject   I-1", "title     graph: node editing", "summary   modified by 2026-11-23-format-v1, +5 -5 in 2 files",
		"failed at review-cycle 2/3 > review   next: resume",
	} {
		if !strings.Contains(frame, want) {
			t.Errorf("STEP lacks %q:\n%s", want, frame)
		}
	}
	for _, folded := range []string{"pr=17", "attempts", "ref=work/x", "hooks   attempt"} {
		if strings.Contains(frame, folded) {
			t.Errorf("folded STEP shows %q:\n%s", folded, frame)
		}
	}

	m.handle(context.Background(), key{r: '\t'})
	m.render(221, 51)
	for i := 0; i < len(m.slines) && !strings.HasSuffix(m.slines[m.scur].key, "|e3"); i++ {
		m.handle(context.Background(), key{r: 'j'})
		m.render(221, 51)
	}
	m.handle(context.Background(), key{name: "enter"})
	frame = m.render(221, 51).plain()
	if !strings.Contains(frame, "v checks_read   from fetch-change   FAIL") || !regexp.MustCompile(`\n.*\|         attempts   3 *\n.*\|         pr         17 *\n`).MatchString(frame) {
		t.Errorf("enter did not open checks_read to its fields:\n%s", frame)
	}
	if !strings.Contains(frame, "j/k move   enter open/close   pgup/pgdn page   tab next pane   esc/<- list   q back") {
		t.Errorf("footer for a focused STEP:\n%s", frame)
	}

	events := filepath.Join(pipeline.ResultDir(store.RunDir("20260902-170408-d0feb66b"), "task/review-cycle@2/review", 1), "hooks", "events.jsonl")
	f, err := os.OpenFile(events, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"ts":"2026-09-02T19:17:00Z","hook":"post-review","event":"halt","reason":"approval-not-boolean","next":"clear the reservation on PR 17, then resume"}` + "\n")
	f.Close()
	frame = m.render(221, 51).plain()
	for _, want := range []string{"next: clear the reservation on PR 17, then resume", "> halt          from post-review"} {
		if !strings.Contains(frame, want) {
			t.Errorf("after a halt event, STEP lacks %q:\n%s", want, frame)
		}
	}

	// a step no hook wrote about has no hooks block
	m.openRun("20260915-180538-4fc8c4f3")
	m.sel = 0
	if frame := m.render(221, 51).plain(); strings.Contains(frame, "hook events") {
		t.Errorf("live run's implement has no events file, yet:\n%s", frame)
	}
}

// Verifies f392ecd71cd1 (test_tui scenario 23, edge): long names and values
// are never cut, coloured or not.
func TestHookEventsAreNeverCut(t *testing.T) {
	store, release := seedStore(t)
	defer release()
	sha := strings.Repeat("f5b958a5b14b98a0c82e", 2)
	long := strings.Repeat("0123456789", 12)
	events := filepath.Join(pipeline.ResultDir(store.RunDir("20260902-170408-d0feb66b"), "task/review-cycle@2/review", 1), "hooks", "events.jsonl")
	if err := os.WriteFile(events, []byte(`{"ts":"2026-09-02T19:16:05Z","hook":"finish-implement","event":"thread_resolve_verify","resolved":"4","result":"ok"}`+"\n"+
		`{"ts":"2026-09-02T19:16:06Z","hook":"finish-implement","event":"push_verify","ref":"work/x","sha":"`+sha+`","note":"`+long+`"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, color := range []bool{false, true} {
		for _, w := range []int{60, 30, 20} {
			m := testModel(t, store)
			m.st = style{color: color}
			m.openRun("20260902-170408-d0feb66b")
			m.sel = 0
			m.handle(context.Background(), key{r: 'n'})
			m.hopen["task/review-cycle@2/review|a1|e2"] = true
			var text []string
			for _, l := range hooksBlock(m.st, m, "task/review-cycle@2/review", 1<<20, w) {
				plainText := stripSGR(l.text)
				if len(plainText) > w {
					t.Errorf("color %v width %d: line wider than the pane: %q", color, w, plainText)
				}
				text = append(text, plainText)
			}
			got := strings.Join(text, "\n")
			if w == 60 && !strings.Contains(got, "  > thread_resolve_verify   from finish-implement   ok\n") {
				t.Errorf("color %v: the aligned head line:\n%s", color, got)
			}
			if w == 20 && !strings.Contains(got, "\n        note\n          0123") {
				t.Errorf("color %v: with no room for a key column the key is not on its own line:\n%s", color, got)
			}
			flat := strings.ReplaceAll(strings.ReplaceAll(got, "\n", ""), " ", "")
			for _, whole := range []string{"thread_resolve_verify", "from finish-implement", "push_verify"} {
				// a name longer than the line itself can only be split, never dropped
				if (w >= 30 && !strings.Contains(got, whole)) || !strings.Contains(flat, strings.ReplaceAll(whole, " ", "")) {
					t.Errorf("color %v width %d: %q cut:\n%s", color, w, whole, got)
				}
			}
			for _, whole := range []string{sha, long} {
				if !strings.Contains(flat, whole) {
					t.Errorf("color %v width %d: a value was cut:\n%s", color, w, got)
				}
			}
		}
	}
}

// errProbe answers every tag with one error.
type errProbe struct{ err error }

func (p errProbe) Tag(*config.ResolvedTemplate) (string, error) { return "", p.err }
func (errProbe) Exists(context.Context, string) (bool, error)   { return false, nil }

// Verifies f392ecd71cd1: a missing baked hook is one problem on Home — the
// templates row names the slot and the image row reads not checked — while
// a tag failure of another kind is FAIL with its reason, the template
// prefix dropped.
func TestImageRowWhenTheTagCannotBeComputed(t *testing.T) {
	store, release := seedStore(t)
	defer release()
	abs, _ := filepath.Abs(refConfig)
	m := newApp(Options{Store: store, Now: func() time.Time { return fixed }, Images: errProbe{err: fmt.Errorf("%w: hooks.prelude not found", ErrImageInputs)}}, config.UIOptions{ConfigPath: abs})
	m.refresh(context.Background())
	frame := m.render(221, 51).plain()
	if !strings.Contains(frame, "images       not checked  5 of 5, a hook is missing") || strings.Contains(frame, "images       FAIL") {
		t.Errorf("a hook problem must read not checked with its reason, not FAIL:\n%s", frame)
	}
	if !strings.Contains(frame, "hooks        MISSING      7 slots in 4 templates") || !strings.Contains(frame, "implement/context   ./hooks/gather-context") {
		t.Errorf("the hooks class must still name the slot:\n%s", frame)
	}

	m2 := newApp(Options{Store: store, Now: func() time.Time { return fixed }, Images: errProbe{err: fmt.Errorf("templates.implement: infra: no faber-box binary to bake")}}, config.UIOptions{ConfigPath: abs})
	m2.refresh(context.Background())
	frame = m2.render(221, 51).plain()
	if !strings.Contains(frame, "images       FAIL         5 of 5") || !strings.Contains(frame, "implement           infra: no faber-box binary") {
		t.Errorf("tag failures must be counted as FAIL on the class line:\n%s", frame)
	}
	for _, ti := range m2.project.Templates {
		if ti.Name == "implement" && ti.Err != "infra: no faber-box binary to bake" {
			t.Errorf("implement's reason = %q, want the template prefix dropped", ti.Err)
		}
	}
}

// Verifies 1d5d7c4db2fe: the checklist drills down — enter on a class line
// shows the crumb and every problem with its fix, j moves, esc comes back
// with the cursor on the class.
func TestPreflightDrillDown(t *testing.T) {
	store, release := seedStore(t)
	defer release()
	m := testModel(t, store)
	m.focus = "workflows"
	m.wfSel = len(m.project.Workflows) + 2 // config, images, keys
	frame := m.render(221, 51).plain()
	if !strings.Contains(frame, "keys         MISSING") {
		t.Fatalf("keys line missing:\n%s", frame)
	}
	m.handle(context.Background(), key{name: "enter"})
	if m.pfDrill != "keys" {
		t.Fatalf("enter on the keys line did not drill in: %q", m.pfDrill)
	}
	frame = m.render(221, 51).plain()
	for _, want := range []string{"PREFLIGHT > keys   MISSING   3 of 3 roles", "who", "implementer", "j/k move   esc/<- back   q quit"} {
		if !strings.Contains(frame, want) {
			t.Errorf("drill-down lacks %q:\n%s", want, frame)
		}
	}
	if !regexp.MustCompile(`reviewer\s+key file not found`).MatchString(frame) {
		t.Errorf("drill-down lacks the reviewer row:\n%s", frame)
	}
	m.handle(context.Background(), key{r: 'j'})
	m.handle(context.Background(), key{r: 'j'})
	if m.pfSel != 2 {
		t.Errorf("j twice: cursor %d", m.pfSel)
	}
	m.handle(context.Background(), key{name: "esc"})
	if m.pfDrill != "" || m.wfSel != len(m.project.Workflows)+2 || m.screen != "home" {
		t.Errorf("esc did not come back to the class: drill %q wfSel %d screen %q", m.pfDrill, m.wfSel, m.screen)
	}
	m.handle(context.Background(), key{name: "right"})
	if m.pfDrill != "keys" {
		t.Errorf("right on the keys line did not drill in: %q", m.pfDrill)
	}
	// a narrow pane folds the fix into the what column; the reason stays
	narrow := m.render(80, 24).plain()
	if !regexp.MustCompile(`PREFLIGHT > keys.*\n(.*\n)*.*implementer\s+key file not found`).MatchString(narrow) {
		t.Errorf("80-column drill-down lost the reason:\n%s", narrow)
	}
	m.handle(context.Background(), key{name: "left"})
	if m.pfDrill != "" {
		t.Errorf("left did not come back: %q", m.pfDrill)
	}
	if !regexp.MustCompile(`\n\s{4}implementer\s+key file not found`).MatchString(m.render(80, 24).plain()) {
		t.Errorf("80-column checklist row lost the reason:\n%s", m.render(80, 24).plain())
	}
	// a project that does not load has nothing to drill into
	m.project.Err = fmt.Errorf("no such config")
	m.handle(context.Background(), key{name: "enter"})
	if m.pfDrill != "" {
		t.Errorf("enter on a failed project drilled into %q", m.pfDrill)
	}
}

// daemonProbe computes tags but cannot ask the daemon.
type daemonProbe struct{}

func (daemonProbe) Tag(*config.ResolvedTemplate) (string, error) {
	return "sha256:" + strings.Repeat("ab", 32), nil
}
func (daemonProbe) Exists(context.Context, string) (bool, error) {
	return false, fmt.Errorf("docker unreachable: connect: no such file")
}

// Verifies f392ecd71cd1: an unreachable daemon leaves the images not
// checked with the probe's reason on the row, never FAIL or MISSING.
func TestImageRowWhenTheDaemonIsUnreachable(t *testing.T) {
	store, release := seedStore(t)
	defer release()
	abs, _ := filepath.Abs(refConfig)
	m := newApp(Options{Store: store, Now: func() time.Time { return fixed }, Images: daemonProbe{}}, config.UIOptions{ConfigPath: abs})
	m.refresh(context.Background())
	frame := m.render(221, 51).plain()
	if !strings.Contains(frame, "images       not checked  5 of 5, docker unreachable") || !regexp.MustCompile(`implement\s+docker unreachable: connect`).MatchString(frame) {
		t.Errorf("an unreachable daemon must read not checked with its reason:\n%s", frame)
	}
	if strings.Contains(frame, "images       FAIL") || strings.Contains(frame, "images       MISSING") {
		t.Errorf("an unreachable daemon is neither FAIL nor MISSING:\n%s", frame)
	}
}

// Verifies 1d5d7c4db2fe (test_tui scenario 25).
func TestStepAndOutputScroll(t *testing.T) {
	store, release := seedStore(t)
	defer release()
	m := testModel(t, store)
	m.openRun("20260902-170408-d0feb66b")
	m.sel = 0
	m.handle(context.Background(), key{r: 'n'}) // the failed review: error, handoff, events
	// a long output for the window to scroll in
	dir := pipeline.AttemptDir(store.RunDir("20260902-170408-d0feb66b"), "task/review-cycle@2/review", 1)
	var sb strings.Builder
	for i := 1; i <= 60; i++ {
		fmt.Fprintf(&sb, "line %d\n", i)
	}
	if err := os.WriteFile(filepath.Join(dir, pipeline.OutputLogName), []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	m.handle(context.Background(), key{r: '\t'})
	if m.rfocus != "step" {
		t.Fatalf("tab did not focus STEP: %q", m.rfocus)
	}
	m.render(221, 51)
	first := 0
	for m.slines[first].blank() {
		first++
	}
	if m.scur != first || m.soff != 0 {
		t.Fatalf("focused STEP starts at cursor %d offset %d, want %d 0 (its first line with text)", m.scur, m.soff, first)
	}
	for i := 0; i < 60; i++ { // a screen short enough that STEP must scroll
		m.handle(context.Background(), key{r: 'j'})
		m.render(221, 30)
		if m.slines[m.scur].blank() {
			t.Fatalf("the cursor rests on a blank line %d", m.scur)
		}
	}
	for i := 0; i < 60; i++ {
		m.handle(context.Background(), key{r: 'k'})
		m.render(221, 30)
		if m.slines[m.scur].blank() {
			t.Fatalf("the cursor rests on a blank line %d going up", m.scur)
		}
	}
	if m.scur != first {
		t.Errorf("k back up stops at %d, want %d", m.scur, first)
	}
	for i := 0; i < 60; i++ {
		m.handle(context.Background(), key{r: 'j'})
		m.render(221, 30)
	}
	frame := m.render(221, 30).plain()
	if m.soff == 0 || m.scur != len(m.slines)-1 || !strings.Contains(frame, fmt.Sprintf("> STEP   %d above", m.soff)) {
		t.Errorf("STEP did not scroll with its cursor: cursor %d of %d, soff %d\n%s", m.scur, len(m.slines), m.soff, frame)
	}
	m.handle(context.Background(), key{r: '\t'})
	if m.rfocus != "output" {
		t.Fatalf("tab did not focus OUTPUT: %q", m.rfocus)
	}
	m.handle(context.Background(), key{r: 'k'})
	m.handle(context.Background(), key{r: 'k'})
	frame = m.render(221, 51).plain()
	if m.ooff != 2 || !strings.Contains(frame, "> OUTPUT   attempt 1   output.log") || !strings.Contains(frame, "above") || !strings.Contains(frame, "line 58") || strings.Contains(frame, "line 60") {
		t.Errorf("OUTPUT did not scroll back two lines: ooff %d\n%s", m.ooff, frame)
	}
	m.handle(context.Background(), key{name: "esc"})
	if m.rfocus != "" {
		t.Errorf("esc did not return the focus to the list: %q", m.rfocus)
	}
	m.handle(context.Background(), key{r: 'k'})
	m.render(221, 51)
	if m.soff != 0 || m.ooff != 0 || m.scur != 0 {
		t.Errorf("moving the list did not reset the offsets: %d %d %d", m.soff, m.ooff, m.scur)
	}
	m.handle(context.Background(), key{r: '\t'})
	if frame := m.render(80, 24).plain(); !strings.HasSuffix(strings.TrimRight(frame, "\n "), "q back") {
		t.Errorf("narrow footer with a focused pane does not end in q back:\n%s", frame)
	}
	// q from a focused pane leaves the run as the list's q does: with the
	// re-enter command for a failed run
	m.handle(context.Background(), key{r: 'q'})
	if m.screen != "home" || m.rfocus != "" || !strings.HasPrefix(m.quitCmd, "faber resume "+m.run.ID) {
		t.Errorf("q from a pane: screen %q focus %q quitCmd %q", m.screen, m.rfocus, m.quitCmd)
	}
}

// Verifies 1d5d7c4db2fe: a head gives up its alignment padding before it
// gives up its one line.
func TestFitHeadDropsPaddingFirst(t *testing.T) {
	id := func(s string) string { return s }
	got := fitHead("  > ", "    ", []seg{{pad("ab", 10), id}, {"from " + pad("h", 6), id}, {"ok", id}}, 20)
	if len(got) != 1 || got[0] != "  > ab   from h   ok" {
		t.Errorf("fitHead = %q, want the one unpadded line", got)
	}
	if got := fitHead("  > ", "    ", []seg{{"ab", id}, {"from h", id}, {"ok", id}}, 15); len(got) != 2 || got[0] != "  > ab   from h" || got[1] != "    ok" {
		t.Errorf("fitHead = %q, want the pieces that fit, then a continuation line", got)
	}
}
