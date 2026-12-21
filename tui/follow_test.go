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
)

// From cycle 2 on, the inner loop's instance path differs from the IR path
// of its body, which the flow reads from iteration 1.
const nestedConfig = `
version: 1
templates:
  box:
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
          max: 4
          until: steps.merge.verdict == "done"
          steps:
            - id: implement
              use: box
              with: {input: "${params.subject}"}
            - id: review_cycle
              loop:
                max: 3
                until: steps.review.verdict == "approved"
                steps:
                  - id: review
                    use: box
                    with: {input: "${steps.implement.verdict}"}
                  - id: fix
                    use: box
                    when: steps.review.verdict == "changes"
                    with: {input: "${steps.review.verdict}"}
            - id: merge
              use: box
              with: {input: "${steps.review.verdict}"}
`

type nestedRun struct {
	id      string
	ok      [][2]string
	failed  string
	skipped [][2]string
	starts  []string
	ended   bool
	live    bool
}

func nestedStore(t *testing.T, runs ...nestedRun) (*failure.Store, string, func()) {
	t.Helper()
	return journalStore(t, nestedConfig, runs...)
}

func journalStore(t *testing.T, yaml string, runs ...nestedRun) (*failure.Store, string, func()) {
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
	irHash, _ := config.HashIR(ir)
	store := failure.NewStore(t.TempDir(), nil)
	var locks []*failure.RunLock
	for _, r := range runs {
		j, err := store.Begin(failure.Header{RunID: r.id, ConfigPath: cfgPath, Workflow: "epic", Params: map[string]string{"subject": "s"},
			IRHash: irHash, IRVersion: ir.IRVersion, Started: t0})
		if err != nil {
			t.Fatal(err)
		}
		at := t0
		settle := func(step string, res failure.Result) {
			id := "epic/" + step
			if err := j.AppendStart(failure.StartRecord{StepID: id, Attempt: 1, Started: at}); err != nil {
				t.Fatal(err)
			}
			if err := j.AppendResult(failure.ResultRecord{StepID: id, InputHash: "h-" + id, Result: res}); err != nil {
				t.Fatal(err)
			}
			at = at.Add(2 * time.Minute)
		}
		for _, s := range r.ok {
			settle(s[0], okRes(at, at.Add(time.Minute), `{"verdict":"`+s[1]+`"}`))
		}
		if r.failed != "" {
			settle(r.failed, failRes(at, at.Add(time.Minute)))
		}
		for _, s := range r.skipped {
			id := "epic/" + s[0]
			if err := j.AppendResult(failure.ResultRecord{StepID: id, Result: skipRes("skipped-dependency", "epic/"+s[1], at)}); err != nil {
				t.Fatal(err)
			}
		}
		for _, s := range r.starts {
			if err := j.AppendStart(failure.StartRecord{StepID: "epic/" + s, Attempt: 1, Started: at}); err != nil {
				t.Fatal(err)
			}
			at = at.Add(time.Minute)
		}
		if r.ended {
			if err := j.AppendRunEnd(failure.RunEndRecord{Status: failure.RunEndSettled, Finished: at}); err != nil {
				t.Fatal(err)
			}
		}
		j.Close()
		if r.live {
			lock, err := failure.AcquireRunLock(store.RunDir(r.id))
			if err != nil {
				t.Fatal(err)
			}
			locks = append(locks, lock)
		}
	}
	return store, cfgPath, func() {
		for _, l := range locks {
			l.Release()
		}
	}
}

func nestedModel(t *testing.T, store *failure.Store, cfgPath string) *model {
	t.Helper()
	m := newApp(Options{Store: store, Now: func() time.Time { return fixed }}, config.UIOptions{ConfigPath: cfgPath, Color: false})
	m.refresh(context.Background())
	return m
}

func cycle(n, merge string) [][2]string {
	return [][2]string{{"cycles@" + n + "/implement", "x"}, {"cycles@" + n + "/review_cycle@1/review", "approved"}, {"cycles@" + n + "/merge", merge}}
}

func treeText(rows []row) string {
	var lines []string
	for _, r := range rows {
		lines = append(lines, strings.Repeat("  ", r.indent)+r.name+" | "+r.status+" | "+r.note)
	}
	return strings.Join(lines, "\n")
}

// Verifies 1d5d7c4db2fe (test_tui scenario 26).
func TestHomeSelectionLinesNeverRepeat(t *testing.T) {
	done := nestedRun{id: "20260902-170000-0000000a", ok: cycle("1", "done"), ended: true}
	failed := nestedRun{id: "20260902-170000-0000000b", ok: [][2]string{{"cycles@1/implement", "x"}}, failed: "cycles@1/review_cycle@1/review", ended: true}
	live := nestedRun{id: "20260902-170000-0000000c", ok: [][2]string{{"cycles@1/implement", "x"}}, starts: []string{"cycles@1/review_cycle@1/review"}, live: true}
	store, cfgPath, release := nestedStore(t, done, failed, live)
	defer release()
	m := nestedModel(t, store, cfgPath)
	home := func(id string) []string {
		t.Helper()
		for i, r := range m.shown {
			if r.ID == id {
				m.runSel = i
			}
		}
		if sel := m.selectedRun(); sel == nil || sel.ID != id {
			t.Fatalf("run %s not on Home: %+v", id, m.shown)
		}
		m.computeSelectedLines()
		frame := m.render(160, 40).plain()
		_, after, ok := strings.Cut(frame, "SELECTED")
		if !ok {
			t.Fatalf("no SELECTED block:\n%s", frame)
		}
		var lines []string
		for _, l := range strings.Split(after, "\n")[1:4] {
			if l = strings.TrimSpace(l); l != "" && (strings.HasPrefix(l, "now") || strings.HasPrefix(l, "last")) {
				lines = append(lines, l)
			}
		}
		return lines
	}
	if got := home(done.id); len(got) != 1 || !strings.HasPrefix(got[0], "last  cycles 1/4 > merge") {
		t.Errorf("finished ok run: %q, want one last line", got)
	}
	if got := home(live.id); len(got) != 2 || !strings.Contains(got[0], "review_cycle 1/3 > review   running") || !strings.HasPrefix(got[1], "last  cycles 1/4 > implement") {
		t.Errorf("live run: %q, want now then last", got)
	}
	if got := home(failed.id); len(got) != 2 || !strings.Contains(got[0], "failed at cycles 1/4 > review_cycle 1/3 > review") || !strings.HasPrefix(got[1], "last  cycles 1/4 > review_cycle 1/3 > review") {
		t.Errorf("failed run: %q, want now … failed at then last", got)
	}
}

// Verifies 1d5d7c4db2fe (test_tui scenario 27).
func TestTreeShowsStartedIterations(t *testing.T) {
	two := append(cycle("1", "again"), cycle("2", "again")...)
	runs := []nestedRun{
		{id: "20260902-170000-0000000a", ok: two, starts: []string{"cycles@3/implement"}, live: true},
		{id: "20260902-170000-0000000b", ok: two, starts: []string{"cycles@3/implement"}},
		{id: "20260902-170000-0000000c", ok: append(two, [2]string{"cycles@3/implement", "x"}), starts: []string{"cycles@3/review_cycle@1/review"}, live: true},
		{id: "20260902-170000-0000000d", ok: two, starts: []string{"cycles@3/review_cycle@1/review"}, live: true},
		{id: "20260902-170000-0000000e", ok: append(two, [2]string{"cycles@3/implement", "x"}), starts: []string{"cycles@3/merge"}, live: true},
		{id: "20260902-170000-0000000f", ok: append(two, [2]string{"cycles@3/implement", "x"}), starts: []string{"cycles@3/merge"}},
	}
	store, cfgPath, release := nestedStore(t, runs...)
	defer release()
	m := nestedModel(t, store, cfgPath)
	check := func(id string, want []string, followed string) {
		t.Helper()
		m.follow = true
		m.openRun(id)
		got := treeText(m.rows)
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: rows lack %q:\n%s", id, w, got)
			}
		}
		for _, r := range m.rows {
			if r.kind == "range" && strings.Contains(r.name, "@3") && r.indent == 1 {
				t.Errorf("%s: iteration 3 inside a range %q:\n%s", id, r.name, got)
			}
		}
		if followed == "" {
			return
		}
		if r := m.selectedRow(); r == nil || r.id != followed {
			t.Errorf("%s: follow selected %+v, want %s", id, r, followed)
		}
	}
	check(runs[0].id, []string{
		"cycles | running | 2 of up to 4",
		"  @3 | running |",
		"    implement | running |",
		"  @4 | absent |",
	}, "epic/cycles@3/implement")
	check(runs[1].id, []string{
		"  @3 | absent |",
		"    implement | absent | started, no result (the run died mid-box?)",
	}, "")
	nested := []string{
		"  @3 | running |",
		"    review_cycle | running | 0 of up to 3",
		"      @1 | running |",
		"        review | running |",
		"      @2..@3 | absent |",
	}
	check(runs[2].id, append(nested, "    implement | ok |"), "epic/cycles@3/review_cycle@1/review")
	check(runs[3].id, nested, "epic/cycles@3/review_cycle@1/review")
	check(runs[4].id, []string{
		"cycles | running | 3 of up to 4",
		"  @3 | running |",
		"    merge | running |",
	}, "epic/cycles@3/merge")
	check(runs[5].id, []string{
		"cycles | ok | 3 of up to 4",
		"  @3 | ok |",
		"    merge | absent | started, no result (the run died mid-box?)",
	}, "")
	if got := treeText(m.rows); strings.Contains(got, "running") {
		t.Errorf("a dead run reads running:\n%s", got)
	}

	sub := nestedRun{id: "20260902-170000-0000000a", ok: [][2]string{{"cycles@1/sub/a", "x"}, {"cycles@1/merge", "again"}}, starts: []string{"cycles@2/sub/a"}, live: true}
	store2, cfgPath2, release2 := journalStore(t, subConfig, sub)
	defer release2()
	m = nestedModel(t, store2, cfgPath2)
	m.follow = true
	m.openRun(sub.id)
	got := treeText(m.rows)
	for _, w := range []string{"  @2 | running |", "    sub/a | running |"} {
		if !strings.Contains(got, w) {
			t.Errorf("sub-workflow start: rows lack %q:\n%s", w, got)
		}
	}
	if r := m.selectedRow(); r == nil || r.id != "epic/cycles@2/sub/a" {
		t.Errorf("sub-workflow start: follow selected %+v", r)
	}
}

const subConfig = `
version: 1
templates:
  box:
    build: {packages: [git]}
    run: {env: {FABER_AGENT_CLI: agent-cli}}
    skill: act
    model: agent-model
    effort: high
    inputs: {input: {type: string, required: true}}
    output: {verdict: {type: string, required: true}}
workflows:
  inner:
    steps:
      - id: a
        use: box
        with: {input: "x"}
  epic:
    params: {subject: {type: string, required: true}}
    steps:
      - id: cycles
        loop:
          max: 3
          until: steps.merge.verdict == "done"
          steps:
            - id: sub
              use: inner
            - id: merge
              use: box
              with: {input: "${params.subject}"}
`

// Verifies 1d5d7c4db2fe (test_tui scenario 29).
func TestFollowNewestRunningElseProblem(t *testing.T) {
	ok := append(cycle("1", "again"), [2]string{"cycles@2/implement", "x"})
	two := nestedRun{id: "20260902-170000-0000000a", ok: ok, starts: []string{"cycles@2/merge", "cycles@2/review_cycle@1/review"}, live: true}
	dead := nestedRun{id: "20260902-170000-0000000b", ok: [][2]string{{"cycles@1/implement", "x"}}, failed: "cycles@1/review_cycle@1/review", starts: []string{"cycles@1/merge"}}
	store, cfgPath, release := nestedStore(t, two, dead)
	defer release()
	m := nestedModel(t, store, cfgPath)
	follows := func(want, strip string) {
		t.Helper()
		for _, view := range []string{"tree", "flow", "timeline"} {
			m.view = view
			if r := m.selectedRow(); r == nil || r.id != want {
				t.Errorf("%s selects %+v, want %s", view, r, want)
			}
		}
		if got := stripSGR(m.nowStrip(m.st)); !strings.Contains(got, strip) {
			t.Errorf("now line %q lacks %q", got, strip)
		}
	}
	m.follow = true
	m.openRun(two.id)
	follows("epic/cycles@2/review_cycle@1/review", "cycles 2/4 > review_cycle 1/3 > review   running")
	m.follow = true
	m.openRun(dead.id)
	follows("epic/cycles@1/review_cycle@1/review", "failed at cycles 1/4 > review_cycle 1/3 > review")
	m.view = "tree"
	m.filter = "implement"
	m.rebuildRows()
	if got := stripSGR(m.nowStrip(m.st)); !strings.Contains(got, "failed at cycles 1/4 > review_cycle 1/3 > review") {
		t.Errorf("under a filter the now line %q names another step", got)
	}
	m.filter = "absent"
	m.rebuildRows()
	if len(m.rows) < 2 {
		t.Fatalf("filter left %d rows", len(m.rows))
	}
	m.sel = 1
	m.rebuildRows()
	if m.sel != 1 {
		t.Errorf("a tree with no row for the target moved its cursor to %d", m.sel)
	}
}

// Verifies 1d5d7c4db2fe (test_tui scenario 28).
func TestFollowOneTargetInNestedLoop(t *testing.T) {
	ok := append(cycle("1", "again"),
		[2]string{"cycles@2/implement", "x"}, [2]string{"cycles@2/review_cycle@1/review", "changes"}, [2]string{"cycles@2/review_cycle@1/fix", "x"})
	run := nestedRun{id: "20260902-170000-0000000a", ok: ok, starts: []string{"cycles@2/review_cycle@2/review"}, live: true}
	store, cfgPath, release := nestedStore(t, run)
	defer release()
	m := nestedModel(t, store, cfgPath)
	m.follow = true
	m.openRun(run.id)
	const target = "epic/cycles@2/review_cycle@2/review"

	var frame frow
	for _, f := range m.frows {
		if f.kind == "open" && f.name == "review_cycle" {
			frame = f
		}
	}
	if frame.cap != "@2 of 2, up to 3" || frame.id != "epic/cycles@2/review_cycle" {
		t.Errorf("nested frame %+v, want cycle 2's round 2 of up to 3", frame)
	}
	if f := m.frows[m.fsel]; f.id != target || f.status != "running" {
		t.Errorf("flow follows %+v, want the running review of round 2", f)
	}
	if want := []string{"epic/cycles@2/", "epic/cycles@2/review_cycle@2/"}; strings.Join(m.tpath, " ") != strings.Join(want, " ") {
		t.Errorf("timeline level %v, want %v", m.tpath, want)
	}
	for _, view := range []string{"tree", "flow", "timeline"} {
		m.view = view
		if r := m.selectedRow(); r == nil || r.id != target || r.kind != "step" {
			t.Errorf("%s selects %+v, want %s", view, r, target)
		}
	}
	if strip := stripSGR(m.nowStrip(m.st)); !strings.Contains(strip, "cycles 2/4 > review_cycle 2/3 > review   running") {
		t.Errorf("now line %q names another step", strip)
	}

	m.view = "timeline"
	m.timelineUp()
	if m.follow {
		t.Fatal("leaving a followed level kept follow on")
	}
	for i, r := range m.trows {
		if r.id == "epic/cycles@2/review_cycle@1/" {
			m.tsel = i
		}
	}
	m.handle(context.Background(), key{name: "enter"})
	m.refresh(context.Background())
	if want := "epic/cycles@2/review_cycle@1/"; len(m.tpath) != 2 || m.tpath[1] != want {
		t.Errorf("with follow off the level moved: %v, want it at %s", m.tpath, want)
	}
	m.handle(context.Background(), key{r: 'f'})
	if r := m.selectedRow(); !m.follow || r == nil || r.id != target {
		t.Errorf("f: follow %v, selection %+v, want %s", m.follow, r, target)
	}
}

const gateConfig = `
version: 1
templates:
  box:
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
      - id: x
        use: box
        with: {input: "${params.subject}"}
      - id: cycles
        loop:
          max: 3
          until: steps.b.verdict == "done"
          steps:
            - id: a
              use: box
              with: {input: "${params.subject}"}
            - id: b
              use: box
              with: {input: "${steps.x.verdict}"}
`

// Verifies 1d5d7c4db2fe (test_tui scenario 27, a dead run's loop header).
func TestTreeStartedLoopHeaderInDeadRun(t *testing.T) {
	run := nestedRun{id: "20260902-170000-0000000a", failed: "x", skipped: [][2]string{{"cycles@1/b", "x"}}, starts: []string{"cycles@1/a"}}
	store, cfgPath, release := journalStore(t, gateConfig, run)
	defer release()
	m := nestedModel(t, store, cfgPath)
	m.openRun(run.id)
	got := treeText(m.rows)
	for _, w := range []string{"cycles | absent | 0 of up to 3", "  @1 | absent |", "    a | absent | started, no result"} {
		if !strings.Contains(got, w) {
			t.Errorf("rows lack %q:\n%s", w, got)
		}
	}
}
