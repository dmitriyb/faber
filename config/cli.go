package config

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

// Cross-module seams. The CLI composes module entry points; the modules behind
// build/run/resume (infra, pipeline, failure) are injected so this package
// never imports them. A nil seam yields a clear structured error (or, for the
// validate-time package proof, a logged skip) — final wiring happens at
// integration.

// PackageProver proves every template's package list resolves (infra's
// validate-time nix eval proof).
type PackageProver interface {
	ProvePackages(ctx context.Context, cfg *Config, logger *slog.Logger) error
}

// ImageBuilder builds one template's immutable image (infra module).
type ImageBuilder interface {
	BuildImage(ctx context.Context, cfg *Config, template string, logger *slog.Logger) error
}

// RunOptions carries run policy from the CLI to the executor. Measurement is
// run policy, so metering config lives beside the run, not in orchestrator.yaml.
type RunOptions struct {
	RunID string
	// Name is the optional operator-given run name (faber run --name),
	// stored in the journal header for humans and name-form run references.
	Name            string
	Mode            string // "" (fresh run) | "resume" | "fresh" | "interactive"
	InteractiveStep string
	// InteractiveShell forces the bare-shell interactive re-entry even when a
	// saved session and a profile resume_argv would land the operator inside
	// the harness's resumed session. Meaningful only with InteractiveStep.
	InteractiveShell bool
	// Sessions turns on per-attempt harness session-transcript capture. Per-run
	// policy, never orchestrator.yaml: recorded in the journal header on fresh
	// runs; on resume it is ORed with the journaled flag for this invocation.
	Sessions     bool
	MaxParallel  int
	Budgets      map[string]float64
	MeteringPath string
	// ReportJSON is where the machine-readable run report goes: a file path,
	// "-" for stdout, or empty for none.
	ReportJSON string
	// Progress selects the run's progress stream sink, already resolved by
	// the CLI against the terminal: "text", "json", or "none". Color is the
	// resolved --color decision for the text sink.
	Progress string
	Color    bool

	// Check marks a check run (faber check): the hooks run for real in a
	// sandbox the wiring composes — a throwaway remote, no network, a key
	// generated for the check, no credentials, no agent — with the journal
	// under a temporary directory. Keep keeps that directory and prints
	// its path.
	Check bool
	Keep  bool

	// Wiring context: the CLI fills these so the integration-level Executor
	// can assemble per-run capabilities (journal header identity, security
	// bindings, generate targets) without re-reading or re-validating the
	// YAML. The executor core never reads Config — only the cmd wiring does.
	ConfigPath string
	Workflow   string
	Supplied   map[string]string // the --param k=v bindings as given
	Targets    map[string]*IR    // desugared, wiring-checked IRs of every reachable workflow
	Config     *Config           // the loaded, validated config
}

// Executor executes a validated IR (pipeline module).
type Executor interface {
	Execute(ctx context.Context, ir *IR, params Params, opts RunOptions, logger *slog.Logger) error
}

// JournalHeader is what resume needs from a run journal: enough to re-derive
// the config, workflow, and params, plus the IR hash that defines resume
// compatibility ("same bytes out of the desugaring pipeline"). Format and
// IRVersion are the schema stamps the guards branch on: they distinguish an
// engine upgrade from operator config drift.
type JournalHeader struct {
	RunID      string
	Name       string // optional operator-given run name ("" when unnamed)
	Sessions   bool   // the run captures harness session transcripts (--sessions)
	ConfigPath string
	Workflow   string
	Params     map[string]string
	IRHash     string
	// IRHashCapFree is the cap-tolerant resume key (HashIRCapFree); "" in
	// journals written before it existed, which then keep the full-hash rule.
	IRHashCapFree string
	Format        int // journal schema stamp (0 = pre-versioning journal)
	IRVersion     int // IR schema the journaled hash was computed under
}

// JournalStore opens journaled runs (failure module). SupportedFormat is the
// journal schema this binary reads and writes — the failure module owns the
// constant; the CLI only compares stamps against it for its early guards.
type JournalStore interface {
	LoadHeader(runID string) (JournalHeader, error)
	SupportedFormat() int
}

// RunAudit is one journaled run's upgrade-relevant state, as the pre-upgrade
// guard reports it — enriched with the header identity fields the `faber
// runs` listing renders (all best-effort: empty/zero when unprobeable).
type RunAudit struct {
	RunID     string
	Live      bool      // another process currently holds the run's lock
	Complete  bool      // the journal records a run-end marker
	Format    int       // journal schema stamp (0 = pre-versioning journal)
	Name      string    // header's optional operator-given run name
	Workflow  string    // header's workflow
	Started   time.Time // header's start timestamp (zero when unprobeable)
	EndStatus string    // last run-end record's status ("" when incomplete)
}

// RunAuditor enumerates journaled runs for the active-runs guard `faber
// upgrade` runs (and reports via `faber upgrade --check`; failure module). The
// scan is read-only and tolerant: it must read journals of any format, because
// the guard's whole job is to look before an upgrade leaps.
type RunAuditor interface {
	AuditRuns() ([]RunAudit, error)
}

// RunController administers the run store (failure module): run-reference
// resolution (a run id or a header name; an id wins over an equal name), the
// durable pause request (live runs only), and prune. The listing itself
// rides RunAuditor — the same tolerant scan the upgrade guard uses.
type RunController interface {
	ResolveRunRef(ref string) (string, error)
	RequestPause(runID string) error
	PruneRuns(all bool) ([]string, error)
}

// RegistryController manages the global role→fingerprint registry (security
// module). The CLI dispatches add-key/list-keys through this seam so the config
// package never imports security. AddKey returns a *RegistryUsageError for a
// bad flag value (exit 2); any other non-nil error is operational (exit 1).
type RegistryController interface {
	AddKey(role, fingerprint, comment, gitName, gitEmail string, force bool) error
	ListKeys(stdout, stderr io.Writer) error
}

// RegistryUsageError wraps an add-key failure that is a usage error (a
// malformed --fingerprint or --role), mapping it to exit 2. Every other
// registry error is operational and maps to exit 1.
type RegistryUsageError struct{ Err error }

func (e *RegistryUsageError) Error() string { return e.Err.Error() }
func (e *RegistryUsageError) Unwrap() error { return e.Err }

// ExitCode marks a RegistryUsageError as a usage error for the dispatcher's
// generic error→exit-code mapping (see cliError below).
func (e *RegistryUsageError) ExitCode() int { return 2 }

// VolumeController carries the docker volume verbs into the CLI (cmd wiring
// over infra): `faber volumes` lists a project's named volumes by their
// prefix and `faber volumes prune` removes them. The prefix is config's
// (VolumePrefix); the controller knows nothing of projects.
type VolumeController interface {
	ListVolumes(ctx context.Context, prefix string) ([]string, error)
	RemoveVolume(ctx context.Context, name string) error
}

// UIOptions is what the TUI needs from the CLI: the config to show, an
// optional run to open on, the colour decision, and the terminal streams.
type UIOptions struct {
	ConfigPath string
	Run        string // run id or name to open on; "" opens Home
	Color      bool
	Glyphs     string // auto | unicode | ascii: the view's own glyphs
	Stdin      io.Reader
	Stdout     io.Writer
	Stderr     io.Writer
}

// UIRunner is the TUI seam (tui module): the root command opens it on a bare
// `faber` at a terminal, `faber watch` explicitly. nil = no TUI wired.
type UIRunner interface {
	Run(ctx context.Context, opts UIOptions) error
}

// Deps injects the future modules' capabilities into the CLI.
type Deps struct {
	// UI opens the live view (tui module); nil leaves bare `faber` a usage
	// error and `faber watch` a structured refusal.
	UI       UIRunner
	Prover   PackageProver
	Builder  ImageBuilder
	Executor Executor
	Journal  JournalStore
	Audit    RunAuditor
	Runs     RunController
	Registry RegistryController
	// Volumes lists and removes a project's named docker volumes (infra
	// through the cmd wiring); nil leaves `faber volumes` a structured error.
	Volumes   VolumeController
	BuildInfo BuildInfo
	// Installer runs the embedded install.sh in upgrade mode (faber upgrade).
	Installer Installer
	// BoxBinary is the installed faber-box path, resolved by the integration
	// layer with the same host-config-box_bin-or-next-to-faber convention the
	// image builder bakes it with (cmd/faber/wire.go). Empty in the in-process test deps.
	BoxBinary string
}

// cliError carries an explicit process exit code alongside the wrapped error,
// the same convention spexmachina's per-command exit errors use. An error
// without this interface defaults to exit 1 (an operational or validation
// failure, already reported); usageErr marks the exit-2 (malformed
// invocation) cases the flag/argument layer detects before any module work
// starts.
type cliError struct {
	code int
	err  error
}

func (e *cliError) Error() string { return e.err.Error() }
func (e *cliError) Unwrap() error { return e.err }
func (e *cliError) ExitCode() int { return e.code }

func usageErr(err error) error { return &cliError{code: 2, err: err} }

// rootUsageText is printed (as the error text, to stderr) when faber is
// invoked with no command at all, or an unrecognized one — the exit-2 usage
// path. `faber --help` / `-h` / `help` take the separate, cobra-generated
// help path (stdout, exit 0) via NewRootCmd's default help machinery.
const rootUsageText = `usage: faber <command> [flags]

commands:
  version    print version, commit, and build date (also: --version, -v)
  validate   load, desugar, and check every workflow; --emit-ir prints the IR
  build      build template images
  run        execute a workflow: faber run <workflow> --param k=v ...
  resume     re-enter a journaled run: faber resume <run-id|name>
  check      run a workflow's hooks in a sandbox: faber check <workflow> --param k=v ...
  watch      open the live view on this config's runs: faber watch [<run-id|name>]
             (a bare faber at a terminal opens it too)
  runs       list journaled runs (id, name, workflow, state, started; --json);
             runs pause <run-id|name> asks a live run to pause (drain in-flight
             steps, then stop, exit 4); runs prune deletes finished non-live
             run directories (--all also removes paused and incomplete ones)
  volumes    list this project's named docker volumes (run.volumes entries as
             faber-<project>-<name>; --json); volumes prune removes them,
             refused while a run is live
  upgrade    forward-only update of faber and faber-box to the latest signed
             release via the embedded install.sh; refuses a latest older than
             installed (non-overridable), and refuses while live/unfinished runs
             exist: --check (report only, warns on active runs), --version vX.Y.Z
             (exact release, any direction), --rollback, --force (proceed despite
             active runs)
  add-key    register a role→fingerprint in the global registry:
             faber add-key --role <name> --fingerprint SHA256:… [--comment c] [--force]
  list-keys  print the global role→fingerprint registry

common flags: --config path (default orchestrator.yaml), --log-level level, --log-format auto|json|text
add-key/list-keys touch no orchestrator.yaml and take only --log-level/--log-format`

// NewRootCmd constructs the top-level faber command with every subcommand
// attached, the cross-module seams (deps) closed over each subcommand's
// RunE. Mirrors spexmachina's cli.NewRootCmd + cmd/spex newXxxCmd() split,
// kept inside the config package (rather than a separate cli package) so the
// whole CLI stays testable in-process via SetArgs/SetOut/SetErr, per this
// package's existing design.
func NewRootCmd(deps Deps) *cobra.Command {
	var showVersion bool
	cmd := &cobra.Command{
		Use:           "faber",
		Short:         "Generic containerized-agent workflow engine",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if showVersion {
				return printVersion(cmd.OutOrStdout(), deps.BuildInfo)
			}
			if len(args) == 0 {
				// A bare faber at a terminal is the live view; off a terminal
				// (a script, a pipe) it stays the usage error, so nothing that
				// scrapes faber's output ever meets a screen.
				if deps.UI != nil && isTerminal(cmd.OutOrStdout()) && isTerminal(os.Stdin) {
					color, _ := ColorEnabled("auto", cmd.ErrOrStderr())
					configPath, _ := filepath.Abs("orchestrator.yaml")
					return deps.UI.Run(cmd.Context(), UIOptions{
						ConfigPath: configPath, Color: color, Glyphs: "auto",
						Stdin: os.Stdin, Stdout: cmd.OutOrStdout(), Stderr: cmd.ErrOrStderr(),
					})
				}
				return usageErr(errors.New(rootUsageText))
			}
			return usageErr(fmt.Errorf("faber: unknown command %q\n%s", args[0], rootUsageText))
		},
	}
	cmd.Flags().BoolVarP(&showVersion, "version", "v", false, "print version, commit, and build date")
	cmd.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return usageErr(err)
	})
	// The command set is a preserved surface (see task constraints): cobra's
	// autogenerated shell-completion subcommand is not part of it.
	cmd.CompletionOptions.DisableDefaultCmd = true

	cmd.AddCommand(
		newVersionCmd(deps),
		newValidateCmd(deps),
		newBuildCmd(deps),
		newRunCmd(deps),
		newResumeCmd(deps),
		newCheckCmd(deps),
		newRunsCmd(deps),
		newVolumesCmd(deps),
		newWatchCmd(deps),
		newUpgradeCmd(deps),
		newAddKeyCmd(deps),
		newListKeysCmd(deps),
	)
	return cmd
}

// Run is the faber CLI: subcommand dispatch, exit-code contract, and logging
// initialization, testable in-process. Exit codes: 0 success; 1 validation or
// run failure (details already reported on stderr); 2 usage error; 3 halted
// (run/resume only: no step failed but at least one settled halted); 4 paused
// (run/resume only: the run ended in a cooperative pause with nothing failed
// or halted — failure outranks halt outranks pause). The run-outcome codes
// ride the executor's typed errors through the generic ExitCode() mapping
// below.
func Run(args []string, stdout, stderr io.Writer) int {
	return RunWithDeps(args, stdout, stderr, Deps{})
}

// RunWithDeps is Run with cross-module seams injected.
func RunWithDeps(args []string, stdout, stderr io.Writer, deps Deps) int {
	root := NewRootCmd(deps)
	root.SetOut(stdout)
	root.SetErr(stderr)
	// A nil args is not the same as "no args" to cobra: SetArgs(nil) makes
	// Execute() fall back to reading os.Args[1:] (a workaround for cobra's
	// own test binary), which would leak the calling test binary's own flags
	// into faber's dispatch. Normalize so "no args" is always explicit.
	if args == nil {
		args = []string{}
	}
	root.SetArgs(args)

	err := root.Execute()
	if err == nil {
		return 0
	}
	fmt.Fprintln(stderr, err)
	var ec interface{ ExitCode() int }
	if errors.As(err, &ec) {
		return ec.ExitCode()
	}
	return 1
}

// commonFlags carries the three flags shared by most subcommands.
type commonFlags struct {
	config    string
	logLevel  string
	logFormat string
}

// addCommonFlags registers --config/--log-level/--log-format on cmd.
func addCommonFlags(cmd *cobra.Command) {
	cmd.Flags().String("config", "orchestrator.yaml", "path to orchestrator.yaml")
	cmd.Flags().String("log-level", "", "debug|info|warn|error (default: warn on a terminal, info otherwise)")
	cmd.Flags().String("log-format", "auto", "auto|json|text")
}

// addProgressFlags registers --progress/--color on the run-executing
// commands (run, resume).
func addProgressFlags(cmd *cobra.Command) {
	cmd.Flags().String("progress", "auto", "progress stream on stderr: auto|text|json|none (auto: text on a terminal, json otherwise)")
	cmd.Flags().String("color", "auto", "colour the progress stream's status words: auto|always|never (auto: a terminal that is not dumb, NO_COLOR unset)")
}

// readProgressFlags resolves --progress/--color against stderr; a bad value
// is a usage error.
func readProgressFlags(cmd *cobra.Command, stderr io.Writer) (progress string, color bool, err error) {
	pm, _ := cmd.Flags().GetString("progress")
	cm, _ := cmd.Flags().GetString("color")
	progress, err = ProgressMode(pm, stderr)
	if err != nil {
		return "", false, usageErr(err)
	}
	color, err = ColorEnabled(cm, stderr)
	if err != nil {
		return "", false, usageErr(err)
	}
	return progress, color, nil
}

// addLogFlags registers only --log-level/--log-format, for the registry
// subcommands that touch no orchestrator.yaml and take no --config. These
// thin-dispatch commands build no logger and do no logging, so the parsed
// values are inert — the flags are accepted for CLI symmetry with the other
// subcommands (a `faber add-key --log-level debug` is not rejected), not
// because they take effect.
func addLogFlags(cmd *cobra.Command) {
	cmd.Flags().String("log-level", "", "debug|info|warn|error (default: warn on a terminal, info otherwise)")
	cmd.Flags().String("log-format", "auto", "auto|json|text")
}

// readCommonFlags reads --config/--log-level/--log-format back off cmd.
func readCommonFlags(cmd *cobra.Command) commonFlags {
	config, _ := cmd.Flags().GetString("config")
	logLevel, _ := cmd.Flags().GetString("log-level")
	logFormat, _ := cmd.Flags().GetString("log-format")
	return commonFlags{config: config, logLevel: logLevel, logFormat: logFormat}
}

func (c commonFlags) logger(stderr io.Writer) (*slog.Logger, error) {
	return InitLogging(c.logLevel, c.logFormat, stderr)
}

// runEntry is the shared run/resume entry pipeline: the full validate flow for
// the entry workflow and everything reachable from it, then run-entry param
// checking. There is no code path that executes an IR that did not just pass
// full validation in the same process.
func runEntry(configPath, workflow string, supplied map[string]string) (*Config, *IR, map[string]*IR, Params, error) {
	cfg, viols, err := Load(configPath)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if err := Validate(cfg, viols); err != nil {
		return nil, nil, nil, nil, err
	}
	wf, ok := cfg.Workflows[workflow]
	if !ok {
		return nil, nil, nil, nil, fmt.Errorf("faber run: unknown workflow %q", workflow)
	}
	var errs []error
	var entryIR *IR
	targets := map[string]*IR{}
	for _, name := range reachableWorkflows(cfg, workflow) {
		ir, derr := Desugar(cfg, name)
		if derr != nil {
			errs = append(errs, derr)
			continue
		}
		if werr := CheckWiring(ir, cfg); werr != nil {
			errs = append(errs, werr)
			continue
		}
		targets[name] = ir
		if name == workflow {
			entryIR = ir
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, nil, nil, nil, err
	}
	params, err := CheckRunParams(wf, supplied)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	return cfg, entryIR, targets, params, nil
}

func workflowNames(cfg *Config, only string) ([]string, error) {
	if only == "" {
		return sortedKeys(cfg.Workflows), nil
	}
	if _, ok := cfg.Workflows[only]; !ok {
		return nil, fmt.Errorf("faber validate: unknown workflow %q", only)
	}
	return []string{only}, nil
}

// reachableWorkflows returns the entry workflow plus every workflow reachable
// from it via use: reuse and generate: fan-out, sorted, entry first.
func reachableWorkflows(cfg *Config, entry string) []string {
	seen := map[string]bool{entry: true}
	queue := []string{entry}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		var walk func(steps []StepDef)
		walk = func(steps []StepDef) {
			for _, s := range steps {
				var target string
				switch {
				case s.Loop != nil:
					walk(s.Loop.Steps)
					continue
				case s.Generate != nil:
					target = s.Generate.Workflow
				case s.Use != "":
					if _, ok := cfg.Workflows[s.Use]; ok {
						target = s.Use
					}
				}
				if target != "" && !seen[target] {
					seen[target] = true
					queue = append(queue, target)
				}
			}
		}
		walk(cfg.Workflows[name].Steps)
	}
	others := make([]string, 0, len(seen)-1)
	for name := range seen {
		if name != entry {
			others = append(others, name)
		}
	}
	sort.Strings(others)
	return append([]string{entry}, others...)
}

func parsePairs(pairs []string, flagName string) (map[string]string, error) {
	out := map[string]string{}
	for _, p := range pairs {
		k, v, ok := strings.Cut(p, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("faber: %s %q: expected k=v", flagName, p)
		}
		if _, dup := out[k]; dup {
			return nil, fmt.Errorf("faber: %s %q: duplicate key %q", flagName, p, k)
		}
		out[k] = v
	}
	return out, nil
}

func parseBudgets(pairs []string) (map[string]float64, error) {
	raw, err := parsePairs(pairs, "--budget")
	if err != nil {
		return nil, err
	}
	out := make(map[string]float64, len(raw))
	for k, v := range raw {
		n, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return nil, fmt.Errorf("faber: --budget %s=%s: value is not a number", k, v)
		}
		out[k] = n
	}
	return out, nil
}
