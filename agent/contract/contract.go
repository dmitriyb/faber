// Package contract defines the box contract shared by the host half of the
// agent module and the in-container phase sequencer: the FABER_* environment
// names the host emits and the box consumes, the well-known in-container
// paths and file names, the attempt-record and handoff-record shapes, and the
// output-schema validation both sides apply.
//
// The package deliberately imports only the config module (for the shared
// I/O typing vocabulary) so the faber-box binary links nothing host-only.
// The remote/identity/credential names (FABER_REMOTE_URL, SSH_AUTH_SOCK,
// /run/secrets, ...) are owned by the security module and are not restated
// here.
package contract

import "github.com/dmitriyb/faber/config"

// ContractVersion is the faber↔faber-box result-contract schema version:
// the shape of the env contract in and the result/handoff records out.
// Independent of the application version — bumped only when that shape
// changes incompatibly; a purely additive env variable whose absence the
// box tolerates (e.g. FABER_MODEL) does not bump it. faber-box ships from
// the host as the same build, so a version mismatch at either end is a
// box-binary-misconfiguration detector (a stale or foreign sequencer
// binary), not a migration path. Version 2 is the frame channel: the box
// ships its result directory over its stdout instead of writing into a
// mounted one. Version 3 is the agent relay: the box's agent socket is its
// own, served through `faber-box relay`, and no socket is mounted.
const ContractVersion = 3

// Environment variable names of the box env contract. The host side
// (BuildContainerSpec in the agent package) emits them; the sequencer's env phase
// validates them. Absence of an optional name means the feature is off — no
// value is ever defaulted to a vendor-specific string.
const (
	// EnvSkill is the skill the agent phase activates (the leading
	// slash-command line of the prompt). Required.
	EnvSkill = "FABER_SKILL"

	// EnvAgentCLI is the agent CLI binary the agent phase executes. It must
	// resolve inside the box (the template's package set). Required — faber
	// hardcodes no agent vendor.
	EnvAgentCLI = "FABER_AGENT_CLI"

	// EnvIdentity is the step's identity role name, used for committer
	// defaults (faber-<identity>). Optional.
	EnvIdentity = "FABER_IDENTITY"

	// EnvResultDir is the box's result directory (a tmpfs in the container):
	// the box writes result.json (and on failure handoff.json) there, the
	// agent skill writes output.json there, and the box ships the whole
	// directory to the host over its stdout at the end. Required.
	EnvResultDir = "FABER_RESULT_DIR"

	// EnvBundleDir is the context-bundle directory the hooks fill. Required.
	EnvBundleDir = "FABER_BUNDLE_DIR"

	// EnvOutputSchema carries the template's declared output fields as JSON
	// (the OutputSchema type). Empty or absent means no declared outputs.
	EnvOutputSchema = "FABER_OUTPUT_SCHEMA"

	// EnvRequiredInputs is the comma-separated list of required input slot
	// names; the env phase checks each has a non-empty FABER_INPUT_* value.
	EnvRequiredInputs = "FABER_REQUIRED_INPUTS"

	// EnvAttempt is the 1-based attempt ordinal echoed into the record.
	EnvAttempt = "FABER_ATTEMPT"

	// EnvModel, EnvEffort, EnvExtraInstruction and EnvMaxBudget are
	// pass-throughs to the agent invocation; unset means the flag / trailer
	// is omitted. Model and effort are mandatory template config, so in
	// engine-launched boxes both are always set — the omission path serves
	// direct sequencer invocations.
	EnvModel            = "FABER_MODEL"
	EnvEffort           = "FABER_EFFORT"
	EnvExtraInstruction = "FABER_EXTRA_INSTRUCTION"
	EnvMaxBudget        = "FABER_MAX_BUDGET"

	// EnvInvokeProfile carries the template's concrete invocation dialect as
	// JSON (the config.ResolvedInvoke shape, fully defaulted at desugar — the
	// box never re-derives a field default). Absent or empty means the
	// anonymous built-in default (config.DefaultInvoke), so direct sequencer
	// invocations keep working; per the additive rule above, that tolerated
	// absence is exactly why this variable does not bump ContractVersion.
	EnvInvokeProfile = "FABER_INVOKE_PROFILE"

	// EnvSessionsDir is the container path (under ContainerHome) where the
	// harness keeps its native session transcripts. The host sets it exactly
	// when session capture is on and the profile names a session_dir; the
	// box ships everything under it as sessions/<rel> frames when the step
	// ends, and faber-box receive writes a re-entry's transcript there.
	// Absent means capture is off and nothing is shipped.
	EnvSessionsDir = "FABER_SESSIONS_DIR"

	// EnvGitName and EnvGitEmail carry the role's committer identity into
	// the signing phase (injected per container from the role registry; the
	// name falls back to faber-<identity>, the email never falls back).
	EnvGitName  = "FABER_GIT_NAME"
	EnvGitEmail = "FABER_GIT_EMAIL"

	// EnvHooksDir, EnvSecretsDir, EnvWorkspaceDir and EnvHandoffDir relocate
	// the fixed container paths when the sequencer runs as a plain process
	// (the box lifecycle tests). The host never sets them; inside a container
	// the defaults below apply.
	EnvHooksDir     = "FABER_HOOKS_DIR"
	EnvSecretsDir   = "FABER_SECRETS_DIR"
	EnvWorkspaceDir = "FABER_WORKSPACE_DIR"
	EnvHandoffDir   = "FABER_HANDOFF_DIR"

	// EnvRunUID and EnvRunGID are the host user's uid:gid the box's privileged
	// preamble chowns the writable mounts to and drops privileges into. Unset
	// or 0 means no drop (a gateless local invocation already running non-root).
	EnvRunUID = "FABER_RUN_UID"
	EnvRunGID = "FABER_RUN_GID"

	// EnvGitCache points at a read-only git object cache (a pre-warmed volume);
	// when set, the clone borrows objects via --reference-if-able. Empty = none.
	EnvGitCache = "FABER_GIT_CACHE"

	// EnvVolumes lists the container mount points of the template's named
	// volumes, colon-separated: docker creates a volume root-owned on first
	// use, so the preamble chowns each mount point to the run user. Empty =
	// none.
	EnvVolumes = "FABER_VOLUMES"

	// EnvRemoteDir overrides the check remote's directory for faber-box
	// seed-remote (the default is ContainerCheckRemote); plain-process tests
	// point it at a scratch directory, as the other directory overrides do.
	EnvRemoteDir = "FABER_REMOTE_DIR"

	// ContainerCheckRemote is where a check run's remote volume is mounted:
	// the bare repository the box's one remote names lives under it. The
	// security module owns the mount; the seed verb writes there.
	ContainerCheckRemote = "/faber/remote"

	// EnvSkillsLink is the $HOME-relative path the skills phase symlinks to the
	// baked skills tree (ContainerSkillsDir). Opaque agent-specific config;
	// absent means the template declares no skills leg and the phase is a no-op.
	EnvSkillsLink = "FABER_SKILLS_LINK"

	// EnvAgentOptional carries the template's agent-skippable opt-in
	// (agent_optional: true) into the box: set to "1" by the host exactly
	// when the resolved template declares it. Only with this opt-in does the
	// prelude's skip request (SkipAgentKey in bundle.env) take effect;
	// without it the request is ignored with a warning. Absent or any other
	// value means the agent always runs.
	EnvAgentOptional = "FABER_AGENT_OPTIONAL"

	// EnvCheck marks a check run (faber check): set to "1" by the host for
	// every box of one. The agent phase is a logged no-op whatever the
	// template declares, and the result phase fills outputs no hook wrote
	// with placeholders (PlaceholderPayload) so the step settles and its
	// dependents run their hooks too; the record says so (Result.Check).
	// Hooks may read it to skip what they know cannot work in a sandbox.
	// Absent means a real run; per the additive rule, no ContractVersion
	// bump.
	EnvCheck = "FABER_CHECK"

	// EnvSecretsStdin signals that file-mode credential tokens ride the
	// container's stdin: set to "1" by the host-side ContainerSpec assembler exactly
	// when a SecretsStdin payload is attached, and the secrets phase gates its
	// stdin read on it. The signal and the payload are set together, never one
	// without the other (see the pipeline scheduler's ContainerSpec assembly seam).
	EnvSecretsStdin = "FABER_SECRETS_STDIN"

	// EnvContractVersion carries the host's ContractVersion. The box refuses
	// a mismatching value (a stale box binary cannot half-speak the
	// contract); absence is tolerated for direct sequencer invocations.
	EnvContractVersion = "FABER_CONTRACT_VERSION"

	// EnvInputSlots is the comma-separated list of ALL declared input slot
	// names (not just the required ones), so the box can record slot-keyed
	// handoff inputs — the slot→token mapping is lossy in reverse.
	EnvInputSlots = "FABER_INPUT_SLOTS"

	// InputEnvPrefix prefixes one variable per bound input slot:
	// FABER_INPUT_<SLOT>, the typed-inputs contract for hooks and agent.
	InputEnvPrefix = "FABER_INPUT_"
)

// Fixed in-container paths of the box run contract.
const (
	// ContainerResultDir is the box's result directory: a tmpfs the preamble
	// chowns to the run user, shipped to the host over the frame channel at
	// the end of the attempt. Nothing host-owned is mounted there.
	ContainerResultDir = "/faber/result"

	// ContainerHandoffDir is where interactive re-entry lands the failed
	// attempt's handoff state: a tmpfs of the reconstructed box that
	// faber-box receive fills from the handoff/<rel> frames the host sends.
	ContainerHandoffDir = "/faber/handoff"

	// ContainerBundleDir is the context-bundle directory (container-local;
	// on fail-stop its content is snapshotted into the result dir).
	ContainerBundleDir = "/faber/bundle"

	// ContainerHooksDir is where the image builder bakes the hook executables,
	// one file per phase name (context, prelude, postlude); root-owned image
	// content, read-only like every store path.
	ContainerHooksDir = "/faber/hooks"

	// ContainerSkillsDir is the fixed neutral path the image builder bakes the
	// template's skills tree at — a sibling of the hooks dir, and like it a
	// per-template, static, read-only capability. The skills phase symlinks the
	// agent-specific EnvSkillsLink to it.
	ContainerSkillsDir = "/faber/skills"

	// ContainerEntry is where the image builder bakes the faber-box binary,
	// set as the container command.
	ContainerEntry = "/faber/bin/faber-box"

	// ContainerWorkspace is the parent directory of the gateway clone, mounted
	// as a disk-backed anonymous volume.
	ContainerWorkspace = "/workspace"

	// ContainerHome is the box's HOME: a tmpfs the preamble chowns to the run
	// user, exported as HOME before any hook or agent runs.
	ContainerHome = "/home/box"
)

// Well-known file names inside the bundle and result directories.
const (
	// ContextDoc is the mandatory prompt-body document of the context bundle.
	ContextDoc = "CONTEXT.md"

	// BundleEnvFile is the optional machine-readable bundle sidecar
	// (line-oriented KEY=VALUE, opaque values).
	BundleEnvFile = "bundle.env"

	// BranchKey is a bundle.env convention: a declared side-effect verified
	// against the gateway after extraction.
	BranchKey = "BRANCH"

	// SkipAgentKey is the bundle.env agent-skip request: a prelude on an
	// agent-skippable template (EnvAgentOptional) writes SkipAgentKey=1 and
	// the agent phase becomes a logged no-op. The key is engine-consumed —
	// popped when the bundle is read, never exported to any child
	// environment (every other FABER_* sidecar key stays a contract
	// violation) — and only the exact value "1" is a request; anything else
	// is a bundle contract error. Deliberately not an exit code: hook exit
	// status keeps meaning pass/fail.
	SkipAgentKey = "FABER_SKIP_AGENT"

	// OutputFile is the skill-written typed output in the result directory.
	OutputFile = "output.json"

	// ResultFile is the single attempt record the box guarantees on every
	// exit path.
	ResultFile = "result.json"

	// HaltFile is the operator-stop request a user phase (hook or agent
	// skill) may write into the result directory:
	// {"reason": "<machine word>", "detail": "<human text>"}. The sequencer
	// checks for it after each user phase that exits 0 and settles the step
	// halted; it is never a magic exit code — exit status keeps meaning
	// pass/fail.
	HaltFile = "halt.json"

	// HandoffFile is the structured fail-stop record beside the attempt
	// record; HandoffBundleDir is the bundle snapshot taken with it.
	HandoffFile      = "handoff.json"
	HandoffBundleDir = "handoff/bundle"

	// UsageFile is the advisory vendor usage sidecar the metering module's
	// reported tier reads; the box never interprets it.
	UsageFile = "usage.json"

	// HooksEventsFile is the hooks' own account of an attempt for the
	// operator, under the result directory: one JSON object per line with
	// ts (RFC 3339), hook (the writer's name), event (a word) and any further
	// fields as opaque strings. Hooks write it, the box never reads it, and
	// nothing fails over it. The only words the engine's readers know: an
	// event named EventHalt, whose EventNext field is the sentence an
	// operator should act on; a field named EventResult whose value is
	// ResultOK or ResultFailed; and an event named EventSubject, naming what
	// the attempt works on in its SubjectID, SubjectTitle and SubjectSummary
	// fields, the newest one counting.
	HooksEventsFile = "hooks/events.jsonl"
	EventHalt       = "halt"
	EventNext       = "next"
	EventResult     = "result"
	ResultOK        = "ok"
	ResultFailed    = "failed"
	EventSubject    = "subject"
	SubjectID       = "id"
	SubjectTitle    = "title"
	SubjectSummary  = "summary"

	// ContextCopy is the briefing's name under the host's result directory;
	// the box alone sends it, so nothing in the box's own directory replaces it.
	ContextCopy = "context/" + ContextDoc

	// HookContext, HookPrelude, and HookPostlude are the per-phase hook file
	// names under the hooks directory. Context and Prelude run before the
	// agent; Postlude runs after it, before result extraction.
	HookContext  = "context"
	HookPrelude  = "prelude"
	HookPostlude = "postlude"
)

// InputEnv returns the environment variable carrying the named input slot:
// FABER_INPUT_<SLOT> with the slot name uppercased and "-" mapped to "_"
// (the same substitution the security module's env contract defines).
func InputEnv(slot string) string {
	return InputEnvPrefix + SlotToken(slot)
}

// SlotToken uppercases a slot name for env-var embedding, mapping "-" to "_".
// It delegates to the config module's canonical mapping so validate-time
// collision checks and the run-time export can never disagree.
func SlotToken(slot string) string {
	return config.EnvToken(slot)
}

// EngineOwnedEnv reports whether an environment name belongs to the engine or
// security env contract: the whole FABER_ namespace (the box contract, input
// slots, and the security module's service/helper handle names) plus the
// agent socket variable. User-supplied environment (template env,
// bundle sidecars) may never set these — the contract is engine-owned. The
// rule lives in the config module (the validate-time gate) and is delegated
// here so both altitudes share one source.
func EngineOwnedEnv(key string) bool {
	return config.EngineOwnedEnv(key)
}
