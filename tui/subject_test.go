package tui

import (
	"context"
	"os"
	"path/filepath"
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
