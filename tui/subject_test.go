package tui

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/dmitriyb/faber/config"
	"github.com/dmitriyb/faber/failure"
	"github.com/dmitriyb/faber/pipeline"
)

// seedEpic journals a live epic run as the scheduler would: the members
// step listed three titled items and the generate expanded. I-1 settled its
// first review cycle and its second review is in its first box; I-2's first
// review settled and its fix is in its box; I-3 has not started. The two
// running steps carry subject events, one with an escape in its id.
func seedEpic(t *testing.T) (*failure.Store, string, func()) {
	t.Helper()
	store := failure.NewStore(t.TempDir(), nil)
	abs, _ := filepath.Abs(refConfig)
	ir, err := config.Desugar(mustLoadRef(t), "epic")
	if err != nil {
		t.Fatal(err)
	}
	irHash, _ := config.HashIR(ir)
	id := "20260916-090000-0e1c0e1c"
	start := fixed.Add(-30 * time.Minute)
	j, err := store.Begin(failure.Header{RunID: id, ConfigPath: abs, Workflow: "epic",
		Params: map[string]string{"group": "G-7", "repo": "sandbox"}, IRHash: irHash, IRVersion: ir.IRVersion, Started: start})
	if err != nil {
		t.Fatal(err)
	}
	at := start
	begin := func(step string) {
		t.Helper()
		if err := j.AppendStart(failure.StartRecord{StepID: step, Attempt: 1, Started: at}); err != nil {
			t.Fatal(err)
		}
	}
	settle := func(step, payload string) {
		t.Helper()
		if err := j.AppendResult(failure.ResultRecord{StepID: step, InputHash: "h-" + step, Result: okRes(at, at.Add(time.Minute), payload)}); err != nil {
			t.Fatal(err)
		}
		at = at.Add(time.Minute)
	}
	ok := func(step, payload string) { begin(step); settle(step, payload) }
	ok("epic/members", `{"items":{"items":[{"id":"I-1","title":"graph: node editing"},{"id":"I-2","title":"cli: flags"},{"id":"I-3","deps":["I-1"]}]}}`)
	settle("epic/tasks", `{"count":3,"ids":["I-1","I-2","I-3"]}`)
	ok("epic/tasks[I-1]/implement", `{"branch":"work/i1","pr":21}`)
	ok("epic/tasks[I-1]/review-cycle@1/review", `{"verdict":"changes"}`)
	ok("epic/tasks[I-1]/review-cycle@1/fix", `{"status":"pushed"}`)
	begin("epic/tasks[I-1]/review-cycle@2/review")
	ok("epic/tasks[I-2]/implement", `{"branch":"work/i2","pr":22}`)
	ok("epic/tasks[I-2]/review-cycle@1/review", `{"verdict":"changes"}`)
	begin("epic/tasks[I-2]/review-cycle@1/fix")
	j.Close()
	subject := func(step, sid, title string) {
		t.Helper()
		p := filepath.Join(pipeline.ResultDir(store.RunDir(id), step, 1), "hooks", "events.jsonl")
		os.MkdirAll(filepath.Dir(p), 0o755)
		line := `{"ts":"2026-09-16T09:00:00Z","hook":"gather-context","event":"subject","id":"` + sid + `","title":"` + title + `","summary":"s"}` + "\n"
		if err := os.WriteFile(p, []byte(line), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	subject("epic/tasks[I-1]/review-cycle@2/review", "T-1", "t")
	subject("epic/tasks[I-2]/review-cycle@1/fix", `T-\u001b[31m2`, `cli \u001b[2J flags`)
	lock, err := failure.AcquireRunLock(store.RunDir(id))
	if err != nil {
		t.Fatal(err)
	}
	return store, id, func() { lock.Release() }
}

// Verifies 1d5d7c4db2fe and f392ecd71cd1: a generate's items are listed
// from its source's output with their titles — the one not started as
// absent, the ones with a box in flight as running — every node drawn once,
// whether settled in a folded iteration, settled in an open one, or still in
// its first box; an iteration is named by the subject its running step's
// hook gave, terminal-sanitized there and in STEP.
func TestGenerateItemsInTheTree(t *testing.T) {
	store, id, release := seedEpic(t)
	defer release()
	m := testModel(t, store)
	m.openRun(id)
	var lines []string
	for _, r := range m.rows {
		lines = append(lines, strings.Repeat("  ", r.indent)+r.name+" | "+r.status+" | "+r.note)
	}
	got := strings.Join(lines, "\n")
	for _, want := range []string{
		"  [I-1] | running | graph: node editing",
		"  [I-2] | running | cli: flags",
		"  [I-3] | absent | ",
		"      @1 | ok | review . fix",
		"      @2 T-1 | running |",
		"      @1 T-?[31m2 | running |",
		"        fix | running |",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("rows lack %q:\n%s", want, got)
		}
	}
	m.follow = false
	for i, r := range m.rows {
		if r.kind != "step" || !strings.HasPrefix(r.id, "epic/tasks[") {
			continue
		}
		for j, o := range m.rows {
			if j != i && o.id == r.id {
				t.Errorf("%s drawn twice:\n%s", r.id, got)
			}
		}
		if r.id == "epic/tasks[I-2]/review-cycle@1/fix" {
			m.sel = i
		}
	}
	for _, folded := range []string{"epic/tasks[I-1]/review-cycle@1/review", "epic/tasks[I-1]/review-cycle@1/fix"} {
		for _, r := range m.rows {
			if r.id == folded {
				t.Errorf("%s drawn beside its folded iteration:\n%s", folded, got)
			}
		}
	}
	frame := m.render(221, 51).plain()
	if strings.Contains(frame, "\x1b") || !strings.Contains(frame, "subject   T-?[31m2") || !strings.Contains(frame, "title     cli ?[2J flags") {
		t.Errorf("STEP does not show the running fix's subject sanitized:\n%s", frame)
	}
}

// Verifies f392ecd71cd1: a subject a hook writes after the view first read
// the attempt's events file shows on the next read.
func TestSubjectFollowsTheEventsFile(t *testing.T) {
	store, id, release := seedEpic(t)
	defer release()
	m := testModel(t, store)
	m.openRun(id)
	step := "epic/tasks[I-1]/implement"
	if _, ok := m.run.subject(step); ok {
		t.Fatal("a subject before any hook wrote one")
	}
	p := filepath.Join(pipeline.ResultDir(store.RunDir(id), step, 1), "hooks", "events.jsonl")
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte(`{"ts":"2026-09-16T09:00:00Z","hook":"h","event":"subject","id":"T-9"}`+"\n"), 0o644)
	if s, ok := m.run.subject(step); !ok || s.ID != "T-9" {
		t.Fatalf("subject after the hook wrote one = %+v, %v", s, ok)
	}
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"ts":"2026-09-16T09:00:01Z","hook":"h","event":"subject","id":"T-10"}` + "\n")
	f.Close()
	if s, _ := m.run.subject(step); s.ID != "T-10" {
		t.Fatalf("subject after a newer one = %+v, want T-10", s)
	}
}

// Verifies 1d5d7c4db2fe: c switches OUTPUT to the attempt's briefing and
// back, from the list and from the focused pane, and the briefing scrolls
// from its top.
func TestOutputShowsTheBriefing(t *testing.T) {
	store, release := seedStore(t)
	defer release()
	m := testModel(t, store)
	m.openRun("20260902-170408-d0feb66b")
	m.sel = 0
	m.handle(context.Background(), key{r: 'n'}) // the failed review
	m.handle(context.Background(), key{r: 'c'})
	frame := m.render(221, 51).plain()
	if !strings.Contains(frame, "OUTPUT   attempt 1   CONTEXT.md   c for output.log") || !strings.Contains(frame, "# Review PR #17") {
		t.Fatalf("c did not show the briefing:\n%s", frame)
	}
	if strings.Contains(frame, "agent: exit 1") {
		t.Fatalf("the log is still shown beside the briefing:\n%s", frame)
	}
	m.handle(context.Background(), key{r: '\t'})
	m.handle(context.Background(), key{r: '\t'}) // OUTPUT focused
	m.handle(context.Background(), key{r: 'j'})
	if m.ooff != 1 {
		t.Fatalf("j over the briefing: offset %d, want 1 (read from the top)", m.ooff)
	}
	m.handle(context.Background(), key{r: 'c'})
	frame = m.render(221, 51).plain()
	if m.brief || m.ooff != 0 || !strings.Contains(frame, "agent: exit 1") {
		t.Fatalf("c in the pane did not return to the log (brief %v, offset %d):\n%s", m.brief, m.ooff, frame)
	}
	// a step without a briefing says so
	m.rfocus = ""
	m.sel = 0
	m.handle(context.Background(), key{r: 'c'})
	if frame := m.render(221, 51).plain(); !strings.Contains(frame, "no briefing captured") {
		t.Fatalf("a step without a briefing:\n%s", frame)
	}
}

// Verifies 1d5d7c4db2fe (test_tui scenario 35): on a run, enter opens a
// generate to its instances and an instance to its flow, under a path.
func TestFlowOpensAGenerateOnARun(t *testing.T) {
	store, id, release := seedEpic(t)
	defer release()
	m := testModel(t, store)
	m.openRun(id)
	m.view = "flow"
	m.rebuildRows()
	gen := flowRow(t, m, "gen", "epic/tasks")
	m.fsel = gen
	frame0 := m.render(221, 51).plain()
	if !strings.Contains(frame0, "enter open") {
		t.Errorf("the footer on a generate with items lacks enter:\n%s", frame0)
	}
	cells := ""
	for _, l := range strings.Split(frame0, "\n") {
		if strings.Contains(l, "[I-1 ") && cells == "" {
			cells = l
		}
	}
	before, after, _ := strings.Cut(cells, "[I-1 running]  [I-2 running]  [I-3 absent]")
	if after == "" || strings.TrimSpace(before) != "" || strings.HasPrefix(strings.TrimSpace(after), "| |") {
		t.Errorf("the cells read the instances as the tree does, with no frame bar beside a generate in no frame: %q", cells)
	}
	m.handle(context.Background(), key{name: "enter"})
	var got []string
	for _, f := range m.frows {
		got = append(got, f.kind+":"+f.name+":"+f.guard+":"+f.status)
	}
	if want := "inst:I-1:graph: node editing:running inst:I-2:cli: flags:running inst:I-3::absent"; strings.Join(got, " ") != want {
		t.Errorf("instances %q, want %q", strings.Join(got, " "), want)
	}
	if d := m.frows[0].dur; d != "3m00s" {
		t.Errorf("I-1's duration %q, want 3m00s", d)
	}
	frame := m.render(221, 51).plain()
	if !regexp.MustCompile(`(?m)\| tasks *$`).MatchString(frame) {
		t.Errorf("the instance's STEP lacks its generate under it:\n%s", frame)
	}
	for _, want := range []string{"| I-1   running   3m00s", "title     graph: node editing", "workflow  task", "enter opens its flow", "> I-1     graph: node editing  running", "  I-2     cli: flags           running"} {
		if !strings.Contains(frame, want) {
			t.Errorf("the selected instance's STEP or its row lacks %q:\n%s", want, frame)
		}
	}
	if frame := m.render(221, 51).plain(); !strings.Contains(frame, "FLOW   epic > tasks   ") || !strings.Contains(frame, "esc up") || m.follow {
		t.Errorf("the instance list's path, footer or follow (%v):\n%s", m.follow, frame)
	}

	m.handle(context.Background(), key{name: "enter"})
	review := flowRow(t, m, "step", "epic/tasks[I-1]/review-cycle@2/review")
	if f := m.frows[flowRow(t, m, "step", "epic/tasks[I-1]/implement")]; f.status != "ok" {
		t.Errorf("I-1 implement %q, want ok", f.status)
	}
	if f := m.frows[flowRow(t, m, "open", "epic/tasks[I-1]/review-cycle")]; !strings.HasPrefix(f.cap, "@2 of 2,") {
		t.Errorf("I-1 review-cycle %q, want @2 of 2", f.cap)
	}
	m.fsel = review
	frame = m.render(221, 51).plain()
	for _, want := range []string{"FLOW   epic > tasks > I-1 (task)", "<-/-> review-cycle", "subject   T-1"} {
		if !strings.Contains(frame, want) {
			t.Errorf("I-1's flow lacks %q:\n%s", want, frame)
		}
	}
	m.view = "tree"
	if frame := m.render(221, 51).plain(); strings.Contains(frame, "STEPS   epic >") {
		t.Errorf("the run's tree names the flow's level:\n%s", frame)
	}
	m.view = "flow"
	m.handle(context.Background(), key{name: "left"})
	if f := m.frows[m.fsel]; f.id != "epic/tasks[I-1]/review-cycle@1/review" || f.status != "ok" {
		t.Errorf("left on I-1's review: on %s %s, want round 1's review ok", f.id, f.status)
	}
	m.refresh(context.Background())
	if len(m.rdrill) != 2 || m.frows[m.fsel].id != "epic/tasks[I-1]/review-cycle@1/review" {
		t.Errorf("a tick left the level: %d levels, on %s", len(m.rdrill), m.frows[m.fsel].id)
	}

	m.handle(context.Background(), key{name: "esc"})
	m.handle(context.Background(), key{r: 'j'})
	m.handle(context.Background(), key{name: "enter"})
	m.handle(context.Background(), key{name: "esc"})
	if f := m.frows[m.fsel]; f.kind != "inst" || f.name != "I-2" {
		t.Errorf("esc from I-2's flow: on %+v, want I-2 in the list", f)
	}
	m.rdrill[0].fsel = 0 // rows above the generate came or went while the list was open
	m.handle(context.Background(), key{r: 0x7f})
	if len(m.rdrill) != 0 || m.fsel != gen {
		t.Errorf("backspace from the list: %d levels, cursor %d, want the epic on the generate", len(m.rdrill), m.fsel)
	}
	m.handle(context.Background(), key{name: "enter"})
	m.handle(context.Background(), key{name: "enter"})
	m.handle(context.Background(), key{r: 'f'})
	if len(m.rdrill) != 0 || !m.follow {
		t.Errorf("f from an instance: %d levels, follow %v, want the top following", len(m.rdrill), m.follow)
	}
	m.handle(context.Background(), key{name: "esc"})
	if m.screen != "home" {
		t.Errorf("esc at the top stays on %s", m.screen)
	}

	// a level belongs to the run it was opened on
	m.openRun(id)
	m.view = "flow"
	m.fsel = gen
	m.handle(context.Background(), key{name: "enter"})
	m.filter = "I-1"
	m.handle(context.Background(), key{name: "esc"})
	if len(m.rdrill) != 0 || m.filter != "I-1" {
		t.Errorf("esc on an open level: %d levels, filter %q, want the level closed first", len(m.rdrill), m.filter)
	}
	m.filter = ""
	m.handle(context.Background(), key{name: "enter"})
	m.openRun(id)
	if len(m.rdrill) != 0 || m.flowPath() != "" {
		t.Errorf("opening a run kept the levels of the last: %v", m.rdrill)
	}

	// a dead run's instance with a leftover start is not running
	release()
	m.refresh(context.Background())
	m.openRun(id)
	m.view = "flow"
	m.fsel = gen
	m.handle(context.Background(), key{name: "enter"})
	for _, f := range m.frows {
		if f.status == "running" {
			t.Errorf("%s reads running on a run that is not live", f.name)
		}
	}
}
