package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dmitriyb/faber/config"
	"github.com/dmitriyb/faber/failure"
	"github.com/dmitriyb/faber/pipeline"
)

// pullLoopConfig is a pull-loop epic: each cycle's implement reports done
// once nothing is left, and review retries twice before its cycle fails.
const pullLoopConfig = `
version: 1
templates:
  impl:
    build: {packages: [git]}
    run: {env: {FABER_AGENT_CLI: agent-cli}}
    skill: act
    model: agent-model
    effort: high
    inputs: {input: {type: string, required: true}}
    output: {done: {type: bool, required: true}}
  rev:
    build: {packages: [git]}
    run: {env: {FABER_AGENT_CLI: agent-cli}}
    skill: act
    model: agent-model
    effort: high
    inputs: {input: {type: string, required: true}}
    output: {verdict: {type: string, required: true}}
workflows:
  epic:
    params: {subject: {type: string, required: true}}
    steps:
      - id: cycles
        loop:
          max: 45
          until: steps.implement.done == true
          steps:
            - id: implement
              use: impl
              with: {input: "${params.subject}"}
            - id: review-cycle
              loop:
                max: 5
                until: steps.review.verdict == "approved"
                steps:
                  - id: review
                    use: rev
                    retry: 2
                    when: steps.implement.done == false
                    with: {input: "${params.subject}"}
                  - id: fix
                    use: rev
                    when: steps.review.verdict == "changes"
                    with: {input: "${params.subject}"}
`

type tagsFake struct{}

func (tagsFake) Tag(t *config.ResolvedTemplate) (string, error) {
	return "img/" + t.Name + ":test", nil
}

// epicBoxes: eight cycles, the eighth finds nothing left; cycle 3 takes two
// review rounds; cycle 5's first review fails twice, each attempt with events.
type epicBoxes struct {
	mu sync.Mutex
	at time.Time
}

func (b *epicBoxes) RunAttempt(ctx context.Context, box pipeline.BoxAttempt) (pipeline.BoxResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var cycle int
	fmt.Sscanf(box.NodeID, "epic/cycles@%d/", &cycle)
	start := b.at
	b.at = b.at.Add(time.Minute)
	ok := func(fields map[string]any) (pipeline.BoxResult, error) {
		raw, _ := json.Marshal(fields)
		return pipeline.BoxResult{Result: failure.Result{Status: failure.StatusOK, Payload: raw, Timing: failure.Timing{Started: start, Finished: b.at}}}, nil
	}
	switch leaf(box.NodeID) {
	case "implement":
		return ok(map[string]any{"done": cycle == 8})
	case "fix":
		return ok(map[string]any{"verdict": "pushed"})
	}
	if box.NodeID == "epic/cycles@5/review-cycle@1/review" {
		lines := fmt.Sprintf(`{"ts":"2026-09-02T17:00:00Z","hook":"fetch-pr","event":"checks_read","pr":"17","result":"ok","try":"%d"}`+"\n", box.Attempt)
		if box.Attempt < 3 {
			lines += `{"ts":"2026-09-02T17:00:01Z","hook":"post-review","event":"push_verify","ref":"work/x","result":"failed"}` + "\n"
		} else {
			lines += `{"ts":"2026-09-02T17:00:01Z","hook":"post-review","event":"thread_resolve","call":"ok","thread":"T-1"}` + "\n" +
				`{"ts":"2026-09-02T17:00:02Z","hook":"post-review","event":"thread_resolve_verify","resolved":"1","result":"ok"}` + "\n"
		}
		writeEvents(box.RunDir, box.NodeID, box.Attempt, lines)
		if box.Attempt < 3 {
			return pipeline.BoxResult{Result: failure.Result{Status: failure.StatusFailed, Error: &failure.ErrorRecord{Reason: "agent_exit", Detail: "exit 1"},
				Timing: failure.Timing{Started: start, Finished: b.at}}}, nil
		}
	}
	verdict := "approved"
	if box.NodeID == "epic/cycles@3/review-cycle@1/review" {
		verdict = "changes"
	}
	return ok(map[string]any{"verdict": verdict})
}

func writeEvents(runDir, nodeID string, attempt int, lines string) {
	p := filepath.Join(pipeline.ResultDir(runDir, nodeID, attempt), "hooks", "events.jsonl")
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte(lines), 0o644)
}

// The real executor, so the journal holds what the scheduler writes:
// condition skips, loop gates, a retried step's attempt history.
func executedEpic(t *testing.T) func() *model {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "orchestrator.yaml")
	if err := os.WriteFile(cfgPath, []byte(pullLoopConfig), 0o644); err != nil {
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
	// box timings far behind the executor's clock: the journal's order, not
	// a box's clock, tells a settled attempt from a running one
	ex := &pipeline.Executor{Store: store, Boxes: &epicBoxes{at: t0}, Images: tagsFake{},
		Meta: pipeline.RunMeta{ConfigPath: cfgPath, Supplied: map[string]string{}}}
	const id = "20260902-170000-0000e9c0"
	if err := ex.Execute(context.Background(), ir, config.Params{"subject": {Type: "string", Value: "s"}}, config.RunOptions{RunID: id}, nil); err != nil {
		t.Fatalf("execute: %v", err)
	}
	return func() *model {
		m := nestedModel(t, store, cfgPath)
		m.follow = false
		m.openRun(id)
		return m
	}
}

// TestExecutedEpic runs the three scenarios that read an executed journal
// over one execution: the executor is real, and a run of it is slow.
func TestExecutedEpic(t *testing.T) {
	model := executedEpic(t)
	t.Run("flow picks an iteration", func(t *testing.T) { flowPicksAnIteration(t, model()) })
	t.Run("preview flow skips edges", func(t *testing.T) { previewFlowSkipsEdges(t, model()) })
	t.Run("hook events by attempt", func(t *testing.T) { hookEventsByAttempt(t, model()) })
}

func flowRow(t *testing.T, m *model, kind, id string) int {
	t.Helper()
	for i, f := range m.frows {
		if f.kind == kind && f.id == id {
			return i
		}
	}
	t.Fatalf("no %s row %s in the flow:\n%s", kind, id, flowText(m.frows))
	return -1
}

func flowText(rows []frow) string {
	var lines []string
	for _, f := range rows {
		lines = append(lines, fmt.Sprintf("%d|%s|%s|%s|%s", f.depth, f.kind, f.id, f.cap, f.status))
	}
	return strings.Join(lines, "\n")
}

// Verifies 1d5d7c4db2fe (test_tui scenario 33).
func flowPicksAnIteration(t *testing.T, m *model) {
	m.view = "flow"
	m.rebuildRows()
	edge := flowRow(t, m, "open", "epic/cycles")
	if f := m.frows[edge]; f.cap != "@8 of 8, up to 45" {
		t.Fatalf("cycles edge %q, want the latest of eight:\n%s", f.cap, flowText(m.frows))
	}
	if f := m.frows[flowRow(t, m, "step", "epic/cycles@8/implement")]; f.status != "ok" {
		t.Errorf("cycle 8 implement %q, want ok", f.status)
	}
	if f := m.frows[flowRow(t, m, "step", "epic/cycles@8/review-cycle@1/review")]; f.status != "not needed" {
		t.Errorf("cycle 8 review %q, want not needed", f.status)
	}
	if f := m.frows[flowRow(t, m, "open", "epic/cycles@8/review-cycle")]; f.cap != "not run" {
		t.Errorf("cycle 8 review-cycle %q, want not run", f.cap)
	}

	m.fsel = flowRow(t, m, "step", "epic/cycles@8/implement")
	m.handle(context.Background(), key{r: 'k'})
	if m.fsel != edge {
		t.Fatalf("k from implement landed on %+v, want the cycles edge", m.frows[m.fsel])
	}
	m.follow = true
	m.handle(context.Background(), key{name: "left"})
	if m.follow {
		t.Errorf("picking an iteration left follow on")
	}
	if f := m.frows[edge]; f.cap != "@7 of 8, up to 45" {
		t.Errorf("left: cycles edge %q, want @7", f.cap)
	}
	if f := m.frows[flowRow(t, m, "step", "epic/cycles@7/review-cycle@1/review")]; f.status != "ok" {
		t.Errorf("cycle 7 review %q, want ok", f.status)
	}
	if f := m.frows[flowRow(t, m, "open", "epic/cycles@7/review-cycle")]; f.cap != "@1 of 1, up to 5" {
		t.Errorf("cycle 7 review-cycle %q, want @1 of 1", f.cap)
	}
	m.handle(context.Background(), key{r: 'j'})
	m.handle(context.Background(), key{r: 'j'})
	m.handle(context.Background(), key{r: 'j'})
	if r := m.selectedRow(); r == nil || r.id != "epic/cycles@7/review-cycle@1/review" {
		t.Fatalf("STEP does not follow the shown iteration: %+v", r)
	}
	if frame := m.render(221, 51).plain(); !strings.Contains(frame, "cycles 7/45 > review-cycle 1/5 > review") {
		t.Errorf("STEP crumb for cycle 7's review:\n%s", frame)
	}

	m.fsel = edge
	for i := 0; i < 10; i++ {
		m.handle(context.Background(), key{name: "left"})
	}
	if f := m.frows[edge]; f.cap != "@1 of 8, up to 45" {
		t.Errorf("left past the first: %q", f.cap)
	}
	for i := 0; i < 10; i++ {
		m.handle(context.Background(), key{name: "right"})
	}
	if f := m.frows[edge]; f.cap != "@8 of 8, up to 45" {
		t.Errorf("right past the latest: %q", f.cap)
	}

	for m.frows[edge].iter != 3 {
		m.handle(context.Background(), key{name: "left"})
	}
	inner := flowRow(t, m, "open", "epic/cycles@3/review-cycle")
	if f := m.frows[inner]; f.cap != "@2 of 2, up to 5" {
		t.Errorf("cycle 3 review-cycle %q, want @2 of 2", f.cap)
	}
	m.fsel = inner
	m.handle(context.Background(), key{name: "left"})
	if f := m.frows[inner]; f.cap != "@1 of 2, up to 5" {
		t.Errorf("left on the nested edge: %q", f.cap)
	}
	if f := m.frows[flowRow(t, m, "step", "epic/cycles@3/review-cycle@1/fix")]; f.status != "ok" {
		t.Errorf("round 1's fix %q, want ok", f.status)
	}
	m.fsel = edge
	m.handle(context.Background(), key{name: "right"})
	m.handle(context.Background(), key{name: "left"})
	if f := m.frows[flowRow(t, m, "open", "epic/cycles@3/review-cycle")]; f.cap != "@2 of 2, up to 5" {
		t.Errorf("back on cycle 3 the nested edge reads %q, want its latest", f.cap)
	}

	m.handle(context.Background(), key{r: 'f'})
	if f := m.frows[edge]; !m.follow || f.cap != "@8 of 8, up to 45" {
		t.Errorf("f: follow %v, edge %q, want follow on at @8", m.follow, f.cap)
	}
}

// Verifies 1d5d7c4db2fe (test_tui scenario 33, the preview).
func previewFlowSkipsEdges(t *testing.T, m *model) {
	m.openWorkflow("epic")
	if f := m.frows[flowRow(t, m, "open", "epic/cycles")]; f.cap != "x45" {
		t.Errorf("preview edge %q, want x45", f.cap)
	}
	for i := 0; i < 12; i++ {
		if k := m.frows[m.fsel].kind; k != "step" && k != "gen" {
			t.Fatalf("preview cursor on %+v", m.frows[m.fsel])
		}
		m.handle(context.Background(), key{r: 'j'})
	}
}

// Verifies 1d5d7c4db2fe (test_tui scenario 32).
func hookEventsByAttempt(t *testing.T, m *model) {
	const review = "epic/cycles@5/review-cycle@1/review"
	m.view = "tree"
	m.open["epic/cycles@5/"] = true
	m.open["epic/cycles@5/review-cycle@1/"] = true
	m.rebuildRows()
	for i, r := range m.rows {
		if r.id == review {
			m.sel = i
		}
	}
	if r := m.selectedRow(); r == nil || r.id != review {
		t.Fatalf("no row for %s:\n%s", review, treeText(m.rows))
	}
	frame := m.render(221, 51).plain()
	for _, want := range []string{
		"hook events   7 in 3 attempts",
		"v attempt 3   3 events   ok",
		"> checks_read             from fetch-pr      ok",
		"> thread_resolve_verify   from post-review   ok",
		"> attempt 2   2 events   FAIL   agent_exit",
		"> attempt 1   2 events   FAIL   agent_exit",
	} {
		if !strings.Contains(frame, want) {
			t.Errorf("STEP lacks %q:\n%s", want, frame)
		}
	}
	if strings.Contains(frame, "push_verify") {
		t.Errorf("an earlier attempt's events show while it is folded:\n%s", frame)
	}
	m.handle(context.Background(), key{r: '\t'})
	m.render(221, 51)
	for i := 0; i < len(m.slines) && m.slines[m.scur].key != review+"|a1"; i++ {
		m.handle(context.Background(), key{r: 'j'})
		m.render(221, 51)
	}
	m.handle(context.Background(), key{name: "enter"})
	frame = m.render(221, 51).plain()
	if !strings.Contains(frame, "v attempt 1   2 events   FAIL   agent_exit") || !strings.Contains(frame, "> push_verify             from post-review   FAIL") {
		t.Errorf("enter on attempt 1 did not list its events:\n%s", frame)
	}

	// every attempt and event open: no line wider than the pane, no value lost
	for _, l := range m.slines {
		if l.key != "" {
			m.hopen[l.key] = true
		}
	}
	for _, w := range []int{60, 30, 20, 12, 10} {
		var text []string
		for _, l := range hooksBlock(m.st, m, review, 1<<20, w) {
			if len(stripSGR(l.text)) > w {
				t.Errorf("width %d: line wider than the pane: %q", w, stripSGR(l.text))
			}
			text = append(text, stripSGR(l.text))
		}
		flat := strings.ReplaceAll(strings.Join(text, ""), " ", "")
		for _, whole := range []string{"hookevents7in3attempts", "agent_exit", "workx", "T-1", "thread_resolve_verify", "frompost-review"} {
			if !strings.Contains(strings.ReplaceAll(flat, "/", ""), whole) {
				t.Errorf("width %d: %q lost:\n%s", w, whole, strings.Join(text, "\n"))
			}
		}
	}
}

// Verifies 1d5d7c4db2fe (test_tui scenario 32, live and cached).
func TestHookAttemptsBeforeTheRecord(t *testing.T) {
	store := failure.NewStore(t.TempDir(), nil)
	abs, _ := filepath.Abs(refConfig)
	ir, err := config.Desugar(mustLoadRef(t), "task")
	if err != nil {
		t.Fatal(err)
	}
	irHash, _ := config.HashIR(ir)
	begin := func(id string) *failure.Journal {
		j, err := store.Begin(failure.Header{RunID: id, ConfigPath: abs, Workflow: "task", Params: map[string]string{"repo": "sandbox", "item": "I-1"},
			IRHash: irHash, IRVersion: ir.IRVersion, Started: t0})
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	const step = "task/implement"
	live := "20260902-170000-00001ive"
	j := begin(live)
	for a := 1; a <= 3; a++ {
		j.AppendStart(failure.StartRecord{StepID: step, Attempt: a, Started: t0.Add(time.Duration(a) * time.Minute)})
		writeEvents(store.RunDir(live), step, a, `{"ts":"2026-09-02T17:00:00Z","hook":"claim-item","event":"claimed","item":"I-1"}`+"\n")
	}
	j.Close()
	lock, err := failure.AcquireRunLock(store.RunDir(live))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()

	done := "20260902-170000-0000done"
	j = begin(done)
	j.AppendStart(failure.StartRecord{StepID: step, Attempt: 1, Started: t0})
	j.AppendStart(failure.StartRecord{StepID: step, Attempt: 2, Started: t0.Add(time.Minute)})
	res := okRes(t0.Add(time.Minute), t0.Add(2*time.Minute), `{"branch":"work/x","pr":17}`)
	res.Attempt = 2
	res.Attempts = []failure.AttemptInfo{
		{Attempt: 1, Timing: failure.Timing{Started: t0, Finished: t0.Add(time.Minute)}, Error: &failure.ErrorRecord{Reason: "agent_exit"}},
		{Timing: failure.Timing{Started: t0, Finished: t0}, Error: &failure.ErrorRecord{Reason: "cached"}},
	}
	j.AppendResult(failure.ResultRecord{StepID: step, InputHash: "h", Result: res})
	j.Close()
	writeEvents(store.RunDir(done), step, 2, `{"ts":"2026-09-02T17:00:00Z","hook":"claim-item","event":"claimed","item":"I-1"}`+"\n")

	m := testModel(t, store)
	m.follow = false
	m.openRun(live)
	m.sel = 0
	frame := m.render(221, 51).plain()
	for _, want := range []string{"hook events   3 in 3 attempts", "attempt 3   1 event   running", "attempt 2   1 event   no result yet", "attempt 1   1 event   no result yet"} {
		if !strings.Contains(frame, want) {
			t.Errorf("live STEP lacks %q:\n%s", want, frame)
		}
	}
	m.openRun(done)
	m.sel = 0
	frame = m.render(221, 51).plain()
	for _, want := range []string{"hook events   1 in 2 attempts", "attempt 2   1 event   ok", "attempt 1   0 events   FAIL   agent_exit"} {
		if !strings.Contains(frame, want) {
			t.Errorf("settled STEP lacks %q:\n%s", want, frame)
		}
	}
	if strings.Contains(frame, "attempt 0") || strings.Contains(frame, "attempt 3") {
		t.Errorf("a cached adoption reads as an attempt:\n%s", frame)
	}
}

// Verifies 1d5d7c4db2fe (test_tui scenario 32, resume): a resume numbers
// attempts from 1 again, so only its own starts are attempts of the step.
func TestHookAttemptsAfterAResume(t *testing.T) {
	store := failure.NewStore(t.TempDir(), nil)
	abs, _ := filepath.Abs(refConfig)
	ir, err := config.Desugar(mustLoadRef(t), "task")
	if err != nil {
		t.Fatal(err)
	}
	irHash, _ := config.HashIR(ir)
	const id, step = "20260902-170000-0resumed", "task/implement"
	j, err := store.Begin(failure.Header{RunID: id, ConfigPath: abs, Workflow: "task", Params: map[string]string{"repo": "sandbox", "item": "I-1"},
		IRHash: irHash, IRVersion: ir.IRVersion, Started: t0})
	if err != nil {
		t.Fatal(err)
	}
	at := func(min int) time.Time { return t0.Add(time.Duration(min) * time.Minute) }
	for a := 1; a <= 3; a++ {
		j.AppendStart(failure.StartRecord{StepID: step, Attempt: a, Started: at(a)})
	}
	res := failRes(at(3), at(4))
	res.Attempt = 3
	res.Attempts = []failure.AttemptInfo{{Attempt: 1, Error: &failure.ErrorRecord{Reason: "agent_exit"}}, {Attempt: 2, Error: &failure.ErrorRecord{Reason: "agent_exit"}}}
	j.AppendResult(failure.ResultRecord{StepID: step, InputHash: "h", Result: res})
	// the resume: attempt 1 again, failed, and attempt 2 in its box
	j.AppendStart(failure.StartRecord{StepID: step, Attempt: 1, Started: at(10)})
	j.AppendStart(failure.StartRecord{StepID: step, Attempt: 2, Started: at(11)})
	j.Close()
	for a := 1; a <= 2; a++ {
		writeEvents(store.RunDir(id), step, a, `{"ts":"2026-09-02T17:00:00Z","hook":"claim-item","event":"claimed","item":"I-1"}`+"\n")
	}
	lock, err := failure.AcquireRunLock(store.RunDir(id))
	if err != nil {
		t.Fatal(err)
	}
	m := testModel(t, store)
	m.follow = false
	m.openRun(id)
	m.sel = 0
	frame := m.render(221, 51).plain()
	for _, want := range []string{"hook events   2 in 2 attempts", "v attempt 2   1 event   running", "> attempt 1   1 event   no result yet", "OUTPUT   attempt 2"} {
		if !strings.Contains(frame, want) {
			t.Errorf("resumed STEP lacks %q:\n%s", want, frame)
		}
	}
	if strings.Contains(frame, "attempt 3") || strings.Contains(frame, "agent_exit") {
		t.Errorf("the earlier execution's attempts show:\n%s", frame)
	}

	// the operator closes attempt 2; when attempt 3 starts it stays closed
	m.handle(context.Background(), key{r: '\t'})
	m.render(221, 51)
	for i := 0; i < len(m.slines) && m.slines[m.scur].key != step+"|a2"; i++ {
		m.handle(context.Background(), key{r: 'j'})
		m.render(221, 51)
	}
	m.handle(context.Background(), key{name: "enter"})
	if frame := m.render(221, 51).plain(); !strings.Contains(frame, "> attempt 2") {
		t.Fatalf("enter did not close attempt 2:\n%s", frame)
	}
	lock.Release()
	j, err = store.Reopen(id)
	if err != nil {
		t.Fatal(err)
	}
	j.AppendStart(failure.StartRecord{StepID: step, Attempt: 3, Started: at(12)})
	j.Close()
	m.refresh(context.Background())
	if frame := m.render(221, 51).plain(); !strings.Contains(frame, "v attempt 3") || !strings.Contains(frame, "> attempt 2") {
		t.Errorf("a new attempt reopened the one the operator closed:\n%s", frame)
	}
	if m.slines[m.scur].key != step+"|a2" {
		t.Errorf("the cursor left attempt 2 when attempt 3 appeared above it: on %q", m.slines[m.scur].key)
	}
	// the cursor on an event's field; its attempt folds while attempt 3 gains
	// events above: the cursor comes to the attempt's head
	for _, k := range []key{{name: "enter"}, {r: 'j'}, {name: "enter"}, {r: 'j'}} {
		m.handle(context.Background(), k)
		m.render(221, 51)
	}
	if !strings.Contains(m.slines[m.scur].text, "I-1") {
		t.Fatalf("the cursor is not on attempt 2's event field: %q", stripSGR(m.slines[m.scur].text))
	}
	writeEvents(store.RunDir(id), step, 3, `{"ts":"2026-09-02T17:00:00Z","hook":"claim-item","event":"claimed","item":"I-2"}`+"\n"+`{"ts":"2026-09-02T17:00:01Z","hook":"claim-item","event":"pushed","ref":"work/x"}`+"\n")
	m.hopen[step+"|a3|e1"], m.hopen[step+"|a2"] = true, false
	m.render(221, 51)
	if m.slines[m.scur].key != step+"|a2" {
		t.Errorf("the cursor's event folded away: on %q, want attempt 2's head", stripSGR(m.slines[m.scur].text))
	}
	// one frame reads a step's event files once, for its share of the screen and its block
	m.hmemo = map[string][]hookAttempt{}
	m.hookAttempts(step)
	m.run.RunDir = filepath.Join(t.TempDir(), "gone")
	events := 0
	for _, a := range m.hookAttempts(step) {
		events += len(a.ev.Events)
	}
	if events == 0 {
		t.Error("a second reading in one frame went back to the files")
	}
}
