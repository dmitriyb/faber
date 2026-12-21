package config

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeExecutor struct {
	called bool
	ir     *IR
	params Params
	opts   RunOptions
	err    error
}

func (f *fakeExecutor) Execute(ctx context.Context, ir *IR, params Params, opts RunOptions, logger *slog.Logger) error {
	f.called = true
	f.ir, f.params, f.opts = ir, params, opts
	return f.err
}

type fakeBuilder struct{ built []string }

func (f *fakeBuilder) BuildImage(ctx context.Context, cfg *Config, template string, logger *slog.Logger) error {
	f.built = append(f.built, template)
	return nil
}

type fakeProver struct {
	called bool
	err    error
}

func (f *fakeProver) ProvePackages(ctx context.Context, cfg *Config, logger *slog.Logger) error {
	f.called = true
	return f.err
}

type fakeJournal struct{ header JournalHeader }

func (f fakeJournal) LoadHeader(runID string) (JournalHeader, error) { return f.header, nil }

func (f fakeJournal) SupportedFormat() int { return 1 }

// runCLI invokes the in-process CLI harness and captures exit code, stdout,
// and stderr.
func runCLI(t *testing.T, deps Deps, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := RunWithDeps(args, &stdout, &stderr, deps)
	return code, stdout.String(), stderr.String()
}

// brokenReferencePath writes a one-defect mutation of the reference config
// (undeclared output field) to a temp file and returns its path.
func brokenReferencePath(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("testdata/reference.yaml")
	if err != nil {
		t.Fatal(err)
	}
	mutated := strings.Replace(string(data), `"${steps.implement.pr}"`, `"${steps.implement.prs}"`, 1)
	path := filepath.Join(t.TempDir(), "orchestrator.yaml")
	if err := os.WriteFile(path, []byte(mutated), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// Verifies 67c77533453d: the CLI exit-code and output contract — no args is a
// usage error (exit 2), a pristine validate exits 0 silently, --emit-ir writes
// exactly the canonical IR bytes to stdout, a broken config exits 1 with the
// violations on stderr, and output is stable across runs.
func TestCLIContract(t *testing.T) {
	t.Run("no args", func(t *testing.T) {
		code, _, stderr := runCLI(t, Deps{})
		if code != 2 || !strings.Contains(stderr, "usage: faber") {
			t.Fatalf("want exit 2 with usage, got %d, stderr: %s", code, stderr)
		}
	})

	t.Run("unknown command", func(t *testing.T) {
		code, _, stderr := runCLI(t, Deps{}, "conjure")
		if code != 2 || !strings.Contains(stderr, `unknown command "conjure"`) {
			t.Fatalf("want exit 2, got %d, stderr: %s", code, stderr)
		}
	})

	// Verifies the gap this migration fixes: `faber --help` used to fail with
	// "unknown command \"--help\"" (exit 2, on stderr). All three help
	// spellings must now print usage to stdout and exit 0.
	t.Run("top-level help prints usage to stdout and exits 0", func(t *testing.T) {
		for _, args := range [][]string{{"--help"}, {"-h"}, {"help"}} {
			code, stdout, stderr := runCLI(t, Deps{}, args...)
			if code != 0 {
				t.Errorf("%v: want exit 0, got %d, stderr: %s", args, code, stderr)
			}
			if !strings.Contains(stdout, "Usage:") || !strings.Contains(stdout, "Available Commands:") {
				t.Errorf("%v: want usage listing on stdout, got: %s", args, stdout)
			}
			if stderr != "" {
				t.Errorf("%v: help must not write to stderr, got: %s", args, stderr)
			}
		}
	})

	t.Run("pristine validate exits 0 silently", func(t *testing.T) {
		code, stdout, stderr := runCLI(t, Deps{}, "validate", "--config", "testdata/reference.yaml")
		if code != 0 {
			t.Fatalf("want exit 0, got %d, stderr: %s", code, stderr)
		}
		if stdout != "" {
			t.Fatalf("validate without --emit-ir writes nothing to stdout, got: %s", stdout)
		}
	})

	t.Run("emit-ir writes canonical bytes and nothing else to stdout", func(t *testing.T) {
		code, stdout, stderr := runCLI(t, Deps{}, "validate",
			"--config", "testdata/reference.yaml", "--workflow", "task", "--emit-ir")
		if code != 0 {
			t.Fatalf("want exit 0, got %d, stderr: %s", code, stderr)
		}
		golden, err := os.ReadFile("testdata/reference_task.ir.json")
		if err != nil {
			t.Fatal(err)
		}
		if stdout != string(golden) {
			t.Fatal("--emit-ir stdout must match the golden IR byte-for-byte")
		}
		_, again, _ := runCLI(t, Deps{}, "validate",
			"--config", "testdata/reference.yaml", "--workflow", "task", "--emit-ir")
		if stdout != again {
			t.Fatal("--emit-ir output must be stable across runs")
		}
	})

	t.Run("broken config exits 1 with field-path violations", func(t *testing.T) {
		path := brokenReferencePath(t)
		code, stdout, stderr := runCLI(t, Deps{}, "validate", "--config", path, "--emit-ir")
		if code != 1 {
			t.Fatalf("want exit 1, got %d", code)
		}
		if !strings.Contains(stderr, "output field does not exist (did you mean pr?)") {
			t.Fatalf("violation missing from stderr: %s", stderr)
		}
		if stdout != "" {
			t.Fatal("no IR is emitted for an invalid config")
		}
	})

	t.Run("unknown workflow", func(t *testing.T) {
		code, _, stderr := runCLI(t, Deps{}, "validate", "--config", "testdata/reference.yaml", "--workflow", "ghost")
		if code != 1 || !strings.Contains(stderr, `unknown workflow "ghost"`) {
			t.Fatalf("want exit 1, got %d, stderr: %s", code, stderr)
		}
	})

	t.Run("package proof seam is called when wired", func(t *testing.T) {
		prover := &fakeProver{}
		code, _, _ := runCLI(t, Deps{Prover: prover}, "validate", "--config", "testdata/reference.yaml")
		if code != 0 || !prover.called {
			t.Fatalf("prover must be invoked by validate when wired (code %d, called %v)", code, prover.called)
		}
	})
}

// Verifies 67c77533453d and 255893ae16eb: run-entry param checking through the
// CLI — a missing required param is a hard error before anything is built or
// launched; unknown params list the declared interface; an empty string is a
// present value.
func TestCLIRunEntry(t *testing.T) {
	t.Run("missing required param launches nothing", func(t *testing.T) {
		exec := &fakeExecutor{}
		code, _, stderr := runCLI(t, Deps{Executor: exec}, "run", "task",
			"--config", "testdata/reference.yaml", "--param", "repo=sandbox")
		if code != 1 || !strings.Contains(stderr, "params.item: required param missing") {
			t.Fatalf("want exit 1 with missing-param error, got %d: %s", code, stderr)
		}
		if exec.called {
			t.Fatal("nothing may be launched when a required param is missing")
		}
	})

	t.Run("unknown param lists the declared interface", func(t *testing.T) {
		exec := &fakeExecutor{}
		code, _, stderr := runCLI(t, Deps{Executor: exec}, "run", "task",
			"--config", "testdata/reference.yaml",
			"--param", "repo=sandbox", "--param", "item=I-1", "--param", "surprise=x")
		if code != 1 || !strings.Contains(stderr, "unknown param (declared params: item, repo)") {
			t.Fatalf("got %d: %s", code, stderr)
		}
		if exec.called {
			t.Fatal("executor must not run on a param violation")
		}
	})

	t.Run("halted run exits 3 through the generic ExitCode mapping", func(t *testing.T) {
		// The executor's typed halt error carries ExitCode() 3; the CLI's
		// error→exit mapping must surface it as the process exit code,
		// distinct from success (0) and failure (1).
		exec := &fakeExecutor{err: &cliError{code: 3, err: errors.New("pipeline: run r-1 halted: task/merge (needs-triage)")}}
		code, _, stderr := runCLI(t, Deps{Executor: exec}, "run", "task",
			"--config", "testdata/reference.yaml", "--param", "repo=sandbox", "--param", "item=I-1")
		if code != 3 {
			t.Fatalf("halted run must exit 3, got %d: %s", code, stderr)
		}
		if !strings.Contains(stderr, "halted") {
			t.Fatalf("halt error must reach stderr: %s", stderr)
		}
	})

	t.Run("--sessions threads into the run options", func(t *testing.T) {
		exec := &fakeExecutor{}
		code, _, stderr := runCLI(t, Deps{Executor: exec}, "run", "task",
			"--config", "testdata/reference.yaml", "--param", "repo=sandbox", "--param", "item=I-1", "--sessions")
		if code != 0 || !exec.opts.Sessions {
			t.Fatalf("got %d (%+v): %s", code, exec.opts, stderr)
		}
		exec = &fakeExecutor{}
		code, _, _ = runCLI(t, Deps{Executor: exec}, "run", "task",
			"--config", "testdata/reference.yaml", "--param", "repo=sandbox", "--param", "item=I-1")
		if code != 0 || exec.opts.Sessions {
			t.Fatalf("sessions must default off, got %+v", exec.opts)
		}
	})

	t.Run("empty string is presence, not truthiness", func(t *testing.T) {
		exec := &fakeExecutor{}
		code, _, stderr := runCLI(t, Deps{Executor: exec}, "run", "task",
			"--config", "testdata/reference.yaml", "--param", "repo=sandbox", "--param", "item=")
		if code != 0 || !exec.called {
			t.Fatalf("empty param value is accepted, got %d: %s", code, stderr)
		}
		if exec.params["item"].Value != "" {
			t.Fatalf("item must carry the empty string, got %+v", exec.params["item"])
		}
	})

	t.Run("executor seam not wired yields a structured error", func(t *testing.T) {
		code, _, stderr := runCLI(t, Deps{}, "run", "task",
			"--config", "testdata/reference.yaml", "--param", "repo=sandbox", "--param", "item=I-1")
		if code != 1 || !strings.Contains(stderr, "requires the pipeline module") {
			t.Fatalf("got %d: %s", code, stderr)
		}
	})

	t.Run("run options reach the executor", func(t *testing.T) {
		exec := &fakeExecutor{}
		code, _, stderr := runCLI(t, Deps{Executor: exec}, "run", "task",
			"--config", "testdata/reference.yaml", "--param", "repo=sandbox", "--param", "item=I-1",
			"--max-parallel", "3", "--budget", "tokens=100", "--metering", "./meter.yaml")
		if code != 0 {
			t.Fatalf("got %d: %s", code, stderr)
		}
		if exec.opts.MaxParallel != 3 || exec.opts.Budgets["tokens"] != 100 || exec.opts.MeteringPath != "./meter.yaml" {
			t.Fatalf("run options lost: %+v", exec.opts)
		}
		if exec.ir == nil || exec.ir.Workflow != "task" {
			t.Fatalf("executor must receive the entry IR, got %+v", exec.ir)
		}
	})

	t.Run("workflows reachable via generate are validated for a run", func(t *testing.T) {
		// Break task's wiring; running epic (which only reaches task through
		// generate) must still fail validation.
		path := brokenReferencePath(t)
		exec := &fakeExecutor{}
		code, _, stderr := runCLI(t, Deps{Executor: exec}, "run", "epic",
			"--config", path, "--param", "repo=sandbox", "--param", "group=G-1")
		if code != 1 || !strings.Contains(stderr, "output field does not exist") {
			t.Fatalf("got %d: %s", code, stderr)
		}
		if exec.called {
			t.Fatal("executor must not run when a reachable workflow is broken")
		}
	})

	t.Run("malformed param is a usage error", func(t *testing.T) {
		code, _, stderr := runCLI(t, Deps{}, "run", "task",
			"--config", "testdata/reference.yaml", "--param", "noequals")
		if code != 2 || !strings.Contains(stderr, "expected k=v") {
			t.Fatalf("got %d: %s", code, stderr)
		}
	})
}

// Verifies 67c77533453d: the resume guard — resuming after the config changed
// (different IR hash) refuses with a mismatch message; --fresh proceeds; a
// matching hash resumes.
func TestCLIResumeGuard(t *testing.T) {
	goodHash, err := HashIR(desugarRef(t, "task"))
	if err != nil {
		t.Fatal(err)
	}
	header := JournalHeader{
		RunID:      "r-1",
		ConfigPath: "testdata/reference.yaml",
		Workflow:   "task",
		Params:     map[string]string{"repo": "sandbox", "item": "I-1"},
		Format:     1,
		IRVersion:  IRVersion,
	}

	t.Run("journal seam not wired yields a structured error", func(t *testing.T) {
		code, _, stderr := runCLI(t, Deps{}, "resume", "r-1")
		if code != 1 || !strings.Contains(stderr, "require the failure module") {
			t.Fatalf("got %d: %s", code, stderr)
		}
	})

	t.Run("hash mismatch refuses", func(t *testing.T) {
		h := header
		h.IRHash = "0000000000000000"
		exec := &fakeExecutor{}
		code, _, stderr := runCLI(t, Deps{Journal: fakeJournal{h}, Executor: exec}, "resume", "r-1")
		if code != 1 || !strings.Contains(stderr, "config has changed since the run") {
			t.Fatalf("got %d: %s", code, stderr)
		}
		if exec.called {
			t.Fatal("a mismatched journal must not execute")
		}
	})

	t.Run("fresh proceeds past the mismatch", func(t *testing.T) {
		h := header
		h.IRHash = "0000000000000000"
		exec := &fakeExecutor{}
		code, _, stderr := runCLI(t, Deps{Journal: fakeJournal{h}, Executor: exec}, "resume", "r-1", "--fresh")
		if code != 0 || !exec.called || exec.opts.Mode != "fresh" {
			t.Fatalf("--fresh must proceed with mode fresh, got %d (%+v): %s", code, exec.opts, stderr)
		}
	})

	t.Run("cap-free key tolerates a raised cap", func(t *testing.T) {
		capFree, err := HashIRCapFree(loadRef(t), "task")
		if err != nil {
			t.Fatal(err)
		}
		h := header
		h.IRHash = "0000000000000000" // the full hash moved (a raised cap)…
		h.IRHashCapFree = capFree     // …but the cap-free key did not
		exec := &fakeExecutor{}
		code, _, stderr := runCLI(t, Deps{Journal: fakeJournal{h}, Executor: exec}, "resume", "r-1")
		if code != 0 || !exec.called || exec.opts.Mode != "resume" {
			t.Fatalf("a matching cap-free key must resume, got %d (%+v): %s", code, exec.opts, stderr)
		}
	})

	t.Run("matching hash resumes", func(t *testing.T) {
		h := header
		h.IRHash = goodHash
		exec := &fakeExecutor{}
		code, _, stderr := runCLI(t, Deps{Journal: fakeJournal{h}, Executor: exec}, "resume", "r-1")
		if code != 0 || !exec.called || exec.opts.Mode != "resume" || exec.opts.RunID != "r-1" {
			t.Fatalf("got %d (%+v): %s", code, exec.opts, stderr)
		}
	})

	t.Run("interactive mode dispatches", func(t *testing.T) {
		h := header
		h.IRHash = goodHash
		exec := &fakeExecutor{}
		code, _, _ := runCLI(t, Deps{Journal: fakeJournal{h}, Executor: exec}, "resume", "r-1", "--interactive", "task/merge")
		if code != 0 || exec.opts.Mode != "interactive" || exec.opts.InteractiveStep != "task/merge" {
			t.Fatalf("got %d (%+v)", code, exec.opts)
		}
		if exec.opts.InteractiveShell {
			t.Fatal("--shell must default off")
		}
	})

	t.Run("sessions and shell flags thread into the options", func(t *testing.T) {
		h := header
		h.IRHash = goodHash
		exec := &fakeExecutor{}
		code, _, _ := runCLI(t, Deps{Journal: fakeJournal{h}, Executor: exec},
			"resume", "r-1", "--sessions", "--interactive", "task/merge", "--shell")
		if code != 0 || !exec.opts.Sessions || !exec.opts.InteractiveShell {
			t.Fatalf("got %d (%+v)", code, exec.opts)
		}
	})

	t.Run("a capturing run keeps capturing across resume and --fresh", func(t *testing.T) {
		h := header
		h.IRHash, h.Sessions = goodHash, true
		exec := &fakeExecutor{}
		code, _, _ := runCLI(t, Deps{Journal: fakeJournal{h}, Executor: exec}, "resume", "r-1")
		if code != 0 || !exec.opts.Sessions {
			t.Fatalf("plain resume of a --sessions run must keep capture, got %+v", exec.opts)
		}
		exec = &fakeExecutor{}
		code, _, _ = runCLI(t, Deps{Journal: fakeJournal{h}, Executor: exec}, "resume", "r-1", "--fresh")
		if code != 0 || !exec.opts.Sessions {
			t.Fatalf("--fresh restart of a --sessions run must keep capture (like the name), got %+v", exec.opts)
		}
	})

	t.Run("--shell without --interactive is a usage error", func(t *testing.T) {
		exec := &fakeExecutor{}
		code, _, stderr := runCLI(t, Deps{Journal: fakeJournal{header}, Executor: exec}, "resume", "r-1", "--shell")
		if code != 2 || !strings.Contains(stderr, "--shell is meaningful only with --interactive") {
			t.Fatalf("got %d: %s", code, stderr)
		}
		if exec.called {
			t.Fatal("a usage error must not execute")
		}
	})
}

// Verifies 67c77533453d: faber build dispatch — a structured error without the
// infra seam, and per-template builds with it.
func TestCLIBuildDispatch(t *testing.T) {
	t.Run("builder seam not wired yields a structured error", func(t *testing.T) {
		code, _, stderr := runCLI(t, Deps{}, "build", "--config", "testdata/reference.yaml")
		if code != 1 || !strings.Contains(stderr, "require the infra module") {
			t.Fatalf("got %d: %s", code, stderr)
		}
	})

	t.Run("builds every template, or one with --template", func(t *testing.T) {
		b := &fakeBuilder{}
		code, _, stderr := runCLI(t, Deps{Builder: b}, "build", "--config", "testdata/reference.yaml")
		if code != 0 || len(b.built) != 5 {
			t.Fatalf("want 5 templates built, got %v (%d): %s", b.built, code, stderr)
		}
		b = &fakeBuilder{}
		code, _, _ = runCLI(t, Deps{Builder: b}, "build", "--config", "testdata/reference.yaml", "--template", "review")
		if code != 0 || len(b.built) != 1 || b.built[0] != "review" {
			t.Fatalf("want [review], got %v", b.built)
		}
	})
}

// Verifies 67c77533453d: slog initialization — JSON for non-TTY, explicit
// --log-format beats auto-detection, child loggers carry component context,
// and unknown levels/formats are usage errors.
func TestCLILogging(t *testing.T) {
	t.Run("non-TTY auto is JSON", func(t *testing.T) {
		var buf bytes.Buffer
		logger, err := InitLogging("info", "auto", &buf)
		if err != nil {
			t.Fatal(err)
		}
		logger.With("component", "cli").Info("hello")
		if !strings.HasPrefix(buf.String(), "{") || !strings.Contains(buf.String(), `"component":"cli"`) {
			t.Fatalf("want JSON with component attr, got: %s", buf.String())
		}
	})

	t.Run("explicit format beats auto-detection", func(t *testing.T) {
		var buf bytes.Buffer
		logger, err := InitLogging("info", "text", &buf)
		if err != nil {
			t.Fatal(err)
		}
		logger.Info("hello")
		if !strings.Contains(buf.String(), "level=INFO") {
			t.Fatalf("want text handler output, got: %s", buf.String())
		}
		buf.Reset()
		logger, err = InitLogging("info", "json", &buf)
		if err != nil {
			t.Fatal(err)
		}
		logger.Info("hello")
		if !strings.HasPrefix(buf.String(), "{") {
			t.Fatalf("want JSON handler output, got: %s", buf.String())
		}
	})

	t.Run("level filtering", func(t *testing.T) {
		var buf bytes.Buffer
		logger, err := InitLogging("warn", "json", &buf)
		if err != nil {
			t.Fatal(err)
		}
		logger.Info("quiet")
		logger.Warn("loud")
		if strings.Contains(buf.String(), "quiet") || !strings.Contains(buf.String(), "loud") {
			t.Fatalf("level filtering broken: %s", buf.String())
		}
	})

	t.Run("unknown level is a usage error", func(t *testing.T) {
		code, _, stderr := runCLI(t, Deps{}, "validate", "--config", "testdata/reference.yaml", "--log-level", "chatty")
		if code != 2 || !strings.Contains(stderr, `unknown --log-level "chatty"`) {
			t.Fatalf("got %d: %s", code, stderr)
		}
	})
}

type fakeAudit struct {
	runs []RunAudit
	err  error
}

func (f fakeAudit) AuditRuns() ([]RunAudit, error) { return f.runs, f.err }

// Verifies 67c77533453d (§1 upgrade guard): the active-runs audit — once the
// standalone `faber upgrade-check` command, now `auditGate` behind `faber
// upgrade` (which refuses, listing the blocking runs) and `faber upgrade
// --check` (which only warns) — distinguishes live/unfinished runs from
// complete ones and never updates faber. The command-surface behavior is
// exercised in TestCLIUpgradeGate; this pins the underlying classification.
func TestCLIUpgradeAuditGate(t *testing.T) {
	t.Run("audit seam not wired yields a structured error", func(t *testing.T) {
		_, _, err := auditGate(Deps{})
		if err == nil || !strings.Contains(err.Error(), "requires the failure module") {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("all complete passes with no blockers", func(t *testing.T) {
		audit := fakeAudit{runs: []RunAudit{{RunID: "r1", Complete: true, Format: 1}}}
		total, blocking, err := auditGate(Deps{Audit: audit})
		if err != nil || total != 1 || len(blocking) != 0 {
			t.Fatalf("total=%d blocking=%v err=%v", total, blocking, err)
		}
	})

	t.Run("live and unfinished runs are listed as blockers, complete ones are not", func(t *testing.T) {
		audit := fakeAudit{runs: []RunAudit{
			{RunID: "r-live", Live: true, Format: 1},
			{RunID: "r-cut", Format: 1},
			{RunID: "r-done", Complete: true, Format: 1},
			{RunID: "r-old"},
		}}
		total, blocking, err := auditGate(Deps{Audit: audit})
		if err != nil {
			t.Fatal(err)
		}
		if total != 4 {
			t.Errorf("total = %d, want 4", total)
		}
		joined := strings.Join(blocking, "\n")
		for _, want := range []string{"r-live", "r-cut", "r-old"} {
			if !strings.Contains(joined, want) {
				t.Errorf("blockers missing %q:\n%s", want, joined)
			}
		}
		if strings.Contains(joined, "r-done") {
			t.Errorf("a complete run must not be listed as blocking:\n%s", joined)
		}
	})
}

// Verifies 67c77533453d (§1 destructive guard): resume fails closed on a
// journal-format or IR-schema mismatch with a message that names the engine
// (not the operator's config); --fresh remains the escape hatch.
func TestCLIResumeVersionGuards(t *testing.T) {
	goodHash, err := HashIR(desugarRef(t, "task"))
	if err != nil {
		t.Fatal(err)
	}
	base := JournalHeader{
		RunID:      "r-1",
		ConfigPath: "testdata/reference.yaml",
		Workflow:   "task",
		Params:     map[string]string{"repo": "sandbox", "item": "I-1"},
		IRHash:     goodHash,
		Format:     1,
		IRVersion:  IRVersion,
	}

	t.Run("pre-versioning journal refuses resume", func(t *testing.T) {
		h := base
		h.Format = 0
		exec := &fakeExecutor{}
		code, _, stderr := runCLI(t, Deps{Journal: fakeJournal{h}, Executor: exec}, "resume", "r-1")
		if code != 1 || !strings.Contains(stderr, "does not auto-migrate") || exec.called {
			t.Fatalf("got %d (called=%v): %s", code, exec.called, stderr)
		}
	})

	t.Run("IR schema drift names the engine, not the config", func(t *testing.T) {
		h := base
		h.IRVersion = IRVersion + 1
		exec := &fakeExecutor{}
		code, _, stderr := runCLI(t, Deps{Journal: fakeJournal{h}, Executor: exec}, "resume", "r-1")
		if code != 1 || !strings.Contains(stderr, "IR schema") || exec.called {
			t.Fatalf("got %d (called=%v): %s", code, exec.called, stderr)
		}
		if strings.Contains(stderr, "config has changed") {
			t.Fatalf("an engine-side schema change must not be blamed on the config: %s", stderr)
		}
	})

	t.Run("fresh escapes both guards", func(t *testing.T) {
		h := base
		h.Format = 0
		h.IRVersion = IRVersion + 1
		exec := &fakeExecutor{}
		code, _, stderr := runCLI(t, Deps{Journal: fakeJournal{h}, Executor: exec}, "resume", "r-1", "--fresh")
		if code != 0 || !exec.called || exec.opts.Mode != "fresh" {
			t.Fatalf("--fresh must proceed, got %d (%+v): %s", code, exec.opts, stderr)
		}
	})
}

// Verifies 67c77533453d (L-P3i/L-P3h), migrated to the cobra surface: -h/--help
// on run and resume prints usage to stdout and exits 0 (never the exit-2
// usage error), and --report-json reaches the executor's options.
func TestCLIHelpAndReportJSON(t *testing.T) {
	for _, args := range [][]string{
		{"run", "-h"}, {"run", "--help"},
		{"resume", "-h"}, {"resume", "--help"},
		{"run", "task", "-h"}, // trailing help must also exit 0 (not the usage error)
		{"resume", "r-1", "--help"},
	} {
		code, stdout, stderr := runCLI(t, Deps{}, args...)
		if code != 0 || !strings.Contains(stdout, "Usage:\n  faber "+args[0]) {
			t.Errorf("%v: got code %d, stdout %q, stderr %q", args, code, stdout, stderr)
		}
		if !strings.Contains(stdout, "--log-level") {
			t.Errorf("%v: help lacks flag defaults:\n%s", args, stdout)
		}
	}

	exec := &fakeExecutor{}
	code, _, stderr := runCLI(t, Deps{Executor: exec}, "run", "task",
		"--config", "testdata/reference.yaml", "--param", "repo=sandbox", "--param", "item=I-1",
		"--report-json", "-")
	if code != 0 || exec.opts.ReportJSON != "-" {
		t.Fatalf("got %d (%+v): %s", code, exec.opts, stderr)
	}
}

// Verifies the version surface: all three spellings dispatch identically, a
// zero-valued BuildInfo (an unstamped local build) falls back to
// dev/none/unknown rather than printing empty fields, and a stamped BuildInfo
// prints exactly what was injected.
func TestCLIVersion(t *testing.T) {
	for _, args := range [][]string{{"version"}, {"--version"}, {"-v"}} {
		code, stdout, stderr := runCLI(t, Deps{}, args...)
		if code != 0 || stdout != "faber dev (commit none, built unknown)\n" {
			t.Errorf("%v: got code %d, stdout %q, stderr %q", args, code, stdout, stderr)
		}
	}

	info := BuildInfo{Version: "v1.2.3", Commit: "abcdef0", Date: "2026-07-21T00:00:00Z"}
	code, stdout, stderr := runCLI(t, Deps{BuildInfo: info}, "version")
	want := "faber v1.2.3 (commit abcdef0, built 2026-07-21T00:00:00Z)\n"
	if code != 0 || stdout != want {
		t.Fatalf("got code %d, stdout %q, stderr %q; want stdout %q", code, stdout, stderr, want)
	}
}

// Verifies 67c77533453d: --progress/--color resolve against the terminal
// (a buffer is not one: auto means json and no colour), explicit values are
// honoured, and unknown values are usage errors before any config is read.
func TestCLIProgressAndColorFlags(t *testing.T) {
	var buf bytes.Buffer
	if m, err := ProgressMode("auto", &buf); err != nil || m != "json" {
		t.Errorf("auto progress off a terminal = %q, %v; want json", m, err)
	}
	for _, m := range []string{"text", "json", "none"} {
		if got, err := ProgressMode(m, &buf); err != nil || got != m {
			t.Errorf("ProgressMode(%q) = %q, %v", m, got, err)
		}
	}
	if _, err := ProgressMode("sometimes", &buf); err == nil {
		t.Error("unknown --progress accepted")
	}
	if on, err := ColorEnabled("auto", &buf); err != nil || on {
		t.Errorf("auto colour off a terminal = %v, %v; want false", on, err)
	}
	if on, _ := ColorEnabled("always", &buf); !on {
		t.Error("always must enable colour even off a terminal")
	}
	if on, _ := ColorEnabled("never", &buf); on {
		t.Error("never must disable colour")
	}
	if _, err := ColorEnabled("rainbow", &buf); err == nil {
		t.Error("unknown --color accepted")
	}
	code, _, stderr := runCLI(t, Deps{}, "run", "task", "--progress", "sometimes")
	if code != 2 || !strings.Contains(stderr, "--progress") {
		t.Fatalf("want exit 2 naming --progress, got %d: %s", code, stderr)
	}
	code, _, stderr = runCLI(t, Deps{}, "resume", "run-1", "--color", "rainbow")
	if code != 2 || !strings.Contains(stderr, "--color") {
		t.Fatalf("want exit 2 naming --color, got %d: %s", code, stderr)
	}
}

type fakeUI struct {
	called bool
	opts   UIOptions
}

func (f *fakeUI) Run(ctx context.Context, opts UIOptions) error {
	f.called = true
	f.opts = opts
	return nil
}

// Verifies 67c77533453d: off a terminal, bare faber stays the usage error
// even with a UI wired, and `faber watch` refuses with exit 2 naming the
// pipe-friendly surfaces; without a UI wired, watch is a structured error.
func TestCLIWatchNeedsTerminal(t *testing.T) {
	ui := &fakeUI{}
	code, _, stderr := runCLI(t, Deps{UI: ui})
	if code != 2 || !strings.Contains(stderr, "usage: faber") || ui.called {
		t.Fatalf("bare faber off a terminal: code %d, ui called %v: %s", code, ui.called, stderr)
	}
	code, _, stderr = runCLI(t, Deps{UI: ui}, "watch")
	if code != 2 || !strings.Contains(stderr, "needs a terminal") || ui.called {
		t.Fatalf("watch off a terminal: code %d: %s", code, stderr)
	}
	code, _, stderr = runCLI(t, Deps{}, "watch")
	if code != 1 || !strings.Contains(stderr, "tui module") {
		t.Fatalf("watch without a UI: code %d: %s", code, stderr)
	}
	// a glyph set the view does not have is refused before anything opens
	code, _, stderr = runCLI(t, Deps{UI: ui}, "watch", "--glyphs", "box")
	if code != 2 || !strings.Contains(stderr, "--glyphs must be auto, unicode or ascii") || ui.called {
		t.Fatalf("watch --glyphs box: code %d: %s", code, stderr)
	}
}

// Verifies 67c77533453d: faber check shares run's entry — a missing
// required param launches nothing — and reaches the executor with the check
// mode and --keep in the run options, the rest as run would pass them.
func TestCLICheckEntry(t *testing.T) {
	exec := &fakeExecutor{}
	code, _, stderr := runCLI(t, Deps{Executor: exec}, "check", "task",
		"--config", "testdata/reference.yaml", "--param", "repo=sandbox")
	if code != 1 || !strings.Contains(stderr, "params.item: required param missing") || exec.called {
		t.Fatalf("missing param: code %d called %v: %s", code, exec.called, stderr)
	}

	exec = &fakeExecutor{}
	code, _, stderr = runCLI(t, Deps{Executor: exec}, "check", "task",
		"--config", "testdata/reference.yaml", "--param", "repo=sandbox", "--param", "item=I-1", "--keep", "--max-parallel", "2")
	if code != 0 || !exec.called {
		t.Fatalf("check entry: code %d called %v: %s", code, exec.called, stderr)
	}
	if !exec.opts.Check || !exec.opts.Keep || exec.opts.MaxParallel != 2 || exec.opts.Workflow != "task" || exec.opts.Config == nil || exec.opts.Targets == nil || exec.opts.Sessions || exec.opts.Mode != "" {
		t.Fatalf("check options: %+v", exec.opts)
	}
	if exec.opts.Supplied["item"] != "I-1" {
		t.Fatalf("params not threaded: %+v", exec.opts.Supplied)
	}

	code, _, stderr = runCLI(t, Deps{Executor: &fakeExecutor{}}, "check")
	if code != 2 || !strings.Contains(stderr, checkUsageText) {
		t.Fatalf("no workflow must be a usage error, got %d: %s", code, stderr)
	}
}
