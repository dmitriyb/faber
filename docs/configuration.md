# Configuration

One `orchestrator.yaml` (plus any files it `include:`s) is the single config identity `faber validate`/`build`/`run` all read.
This document is the practical reference — the schema by example.
For the formal rules (desugaring, `$ref` resolution, wiring/type validation, the `include:` merge semantics), see `spec/config/arch_schema_types.md`, `arch_desugarer.md`, and `arch_wiring_checker.md`.

## Schema

```yaml
version: 1
include: [./shared/images.yaml]   # partial-config files, declarer-relative, union-merged

# --- substrate: root-only, never library-merged ---
network:     {name: agents-internal, proxy: http://egress:8888, no_proxy: [gateway]}  # egress lock; proxy XOR nftables required
remote:      {url: ssh://git@gateway/srv/git, host_key_file: ./keys/gw.pub}           # host_key_file XOR tofu required
credentials:
  resolver: ./hooks/get-token             # opaque: get_token(service) -> stdout
  services: {agent-api: {mode: proxy, endpoint: http://token-proxy:8402}}  # mode: proxy|file|helper
identities: {implementer: {key: ./keys/implementer}}   # one ssh-agent key per box
lanes: {landing: 1}                      # named concurrency bounds; a template's lane: takes one slot per box

# --- component libraries: named, union-merged across include: files ---
images:
  base: {packages: [git, openssh, go, claude-code]}   # pinned nixpkgs set -> immutable image
skills:
  implement: {dir: ./skills/implement}                # one skill's tree, SKILL.md at its root
hooks:
  release: {path: ./hooks/release}                     # named hook, referenceable by bare name
invoke_profiles:                    # named agent-CLI invocation dialects (all fields optional; absent inherits the built-in default)
  goose:
    subcommand: [run]               # argv tokens between the CLI and the prompt
    prompt_flag: -t                 # flag carrying the prompt; "" makes the prompt positional
    skill_mode: flag                # prefix (skill injected into the prompt via {skill}) | flag (its own argument pair)
    skill_flag: --recipe            # the skill's argument name in flag mode
    prompt_template: "{body}{extra}"  # over {skill} {body} {extra}; default "/{skill}\n\n{body}{extra}"
    fixed_flags: []                 # literal argv tail; default ["--permission-mode", "bypassPermissions"]
    model_flag: ""                  # "" drops the pair (harness without the knob); defaults --model/--effort/--max-budget-usd
    effort_flag: ""
    budget_flag: ""
    session_dir: .local/share/goose/sessions  # $HOME-relative transcript dir; captured per attempt under the run dir with `faber run --sessions`
    resume_argv: [goose, session, resume, --last]  # entry for `resume --interactive`: lands the operator inside the failed attempt's session

templates:
  implement:
    image: base                       # named ref into images: (xor an inline build: {packages, overlay, pin})
    run:
      identity: implementer
      resources: {memory: 8g, cpus: 4}
      runtime: runsc                  # optional: switch container runtime (e.g. gVisor)
      env: {FABER_AGENT_CLI: claude}  # which agent binary the box invokes (required; no vendor default)
      volumes: {cache: /cache}        # optional: docker named volumes, faber-<project>-<name> on the daemon, kept across runs; host paths are refused
    skill: implement                  # the /<skill> prompt token
    model: claude-sonnet-5            # agent model, passed through via the profile's model flag (required; no vendor default)
    effort: high                      # agent effort level, passed through via the profile's effort flag (required)
    invoke: {profile: goose}          # invocation dialect: a named profile ref, inline fields, or both (inline overrides field-by-field); absent = the built-in default dialect
    agent_optional: true              # optional: the prelude may skip the agent by writing FABER_SKIP_AGENT=1 into bundle.env (default false — the agent always runs)
    lane: landing                     # optional: every box of this template holds one slot of the named lane while it runs
    hooks: {context: ./hooks/gather-context, on_failure: release}  # a bare name (library ref) or a path; also prelude (pre-agent) and postlude (post-agent, pre-result)
    inputs:  {repo: {type: string, required: true}, item: {type: string, required: true}}
    output:  {branch: {type: string, required: true}, pr: {type: int, required: true}}

workflows:
  task:
    params: {repo: {type: string, required: true}, item: {type: string, required: true}}
    steps:
      - id: implement
        use: implement
        with: {repo: "${params.repo}", item: "${params.item}"}
      - id: review-cycle
        loop: {max: 3, until: "steps.review.verdict == \"approved\"", steps: [ ... ]}
      - id: plan
        use: list-items                 # its template's output declares items: {type: object}
        with: {repo: "${params.repo}"}
      - id: fan-out
        generate: {source: "${steps.plan.items}", workflow: per-item, with: {item: "${item.id}"}, max_parallel: 4}  # source: one step output {"items": [...]}; max_parallel: at most 4 instances at once
      - id: merge
        use: merge
        when: "steps.review.verdict == \"approved\""
        depends_on: [fan-out]
        retry: 1
        on_failure: release
        with: {repo: "${params.repo}", pr: "${steps.implement.pr}"}
```

## Field-binding sources

A step's `with:` values and a `when`/`until` condition bind from a closed set: a workflow `params.*`, a `generate` item's `source.*` field, a literal, or `steps.<id>.<field>` from a completed step's typed output.
`${...}` references are resolved to graph edges at desugar time — an unresolvable, wrongly-typed, or cyclic reference is a `validate`-time error, never a run-time one.
`when`/`until` are CEL expressions over the same binding set, compiled once at validate time.

## Dual-mode aspects

`image`, `hooks.*`, and `skills` each support two forms: a named reference into the matching library (`images:`, `hooks:`, `skills:`) or an inline value (`build:`, a bare hook path, an inline `skills: {dir, link}`).
A template picks exactly one form per aspect — the loader rejects setting both.
Named references exist so one toolset/hook/skill tree can be shared across templates and `include:` files without repeating it.

The in-box hook scripts (`context`, `prelude`, `postlude`) and the skills tree are baked into the template's image by `faber build`, and their bytes are part of the image tag: edit one and run `faber build` again; a run that failed before the edit needs `--fresh` to resume. `on_failure` runs on the host and is not baked. Every file under a skills directory is baked, dotfiles included, so keep a skills tree to what the agent should see; a symlinked skills directory is followed, and a symlinked file is baked as the file it points to. `faber build` refuses a link that dangles or points to a directory (install with `stow --no-folding`, so only files are links), and a skills source with no `SKILL.md` (a named skill at its root, an inline root under at least one `<name>/`), naming the template and the path; `faber run` and the live view's image check refuse the same tree. An editor's lock file is a dangling link too (emacs writes `.#<name>` beside a file once its buffer is modified and removes it on save), so a skills tree refuses while one of its files has unsaved changes in such an editor.

## Hook events

A hook talks to the operator through one file: `$FABER_RESULT_DIR/hooks/events.jsonl`, one JSON object per line — `ts` (RFC 3339), `hook` (your script's name), `event` (a word), and any further fields as strings. The live view shows them under STEP as they arrive, one line per event — `decision   from post-review   landable` — that opens to its fields, one per line, never cut; a step that ran more than once groups them by attempt, with each attempt's outcome. `faber` itself never acts on one. Two words are reserved: an event named `halt` carries `next`, the one sentence the operator should act on (shown on the run's now strip); a field named `result` is the event's status on its line, `ok` and `failed` (`FAIL`) in their colours; an event named `subject` names what the attempt works on in its `id`, `title` and `summary` fields — STEP shows them, the tree names a loop iteration `@3 <id>` after the first subject among its steps, and `faber` reads nothing into them. A context hook, which knows the work item before the agent starts, is the natural writer. The on_failure hook, which runs on the host, gets the same `FABER_RESULT_DIR`, so all four slots write one file per attempt. A line that is not a JSON object, or lacks one of the three names, is shown as malformed with its line number rather than dropped. A copy-paste helper for POSIX `sh` with `jq`:

```sh
_hook="post-review"                                  # your script's name
_hooks_dir="${FABER_RESULT_DIR:-}/hooks"
if [ -n "${FABER_RESULT_DIR:-}" ] && mkdir -p "$_hooks_dir" 2>/dev/null; then :; else _hooks_dir=""; fi
_emit() {                                            # _emit <event> [key=value…]
	[ -n "$_hooks_dir" ] || return 0
	_e="$1"; shift
	jq -cn --arg ts "$(date -u +%Y-%m-%dT%H:%M:%SZ)" --arg hook "$_hook" --arg event "$_e" --args \
		'{ts:$ts,hook:$hook,event:$event} + ($ARGS.positional|map(split("=")|{(.[0]):(.[1:]|join("="))})|add // {})' \
		"$@" >> "$_hooks_dir/events.jsonl" 2>/dev/null || true
}
_emit push_verify ref="$branch" result=ok
_emit halt reason=approval-not-boolean pr="$pr" next="clear the reservation on PR #$pr, then resume"
_emit subject id="$item" title="$item_title" summary="modified, +5 -5 in 2 files"
```

Once the prelude has finished and the bundle checks out, the box sends `CONTEXT.md` to the host, where it is kept with the attempt as `result/context/CONTEXT.md` and shown under `c` in the live view's OUTPUT, before the agent starts. It is stored like every other result file, so a hook never writes a secret into it.

Before a run starts, every hook path a reachable template declares is checked on this machine — present, a regular file, executable, starting with `#!` — and a run is refused naming the template, the slot and the path. `faber validate` does not do this: a config may be authored where it does not run.

To run the hooks themselves without a real run, `faber check <workflow> --param …` executes them in a sandbox: the same images and phase order, a bare repository cloned from the working directory as the only remote (pushes land there and nowhere else), `--network none`, one key generated for the check that every role signs with, no credentials, and no agent — outputs no hook wrote are placeholders (a type's zero value, an enum's first value) so the steps after it run their hooks too. Every box carries `FABER_CHECK=1`; a hook may read it to skip a call it knows cannot work, or leave it and let the call fail, which the `check:` block of the report names by step and phase. What a check cannot tell you: anything that needs the gate, a service or a token.

## Invocation profiles

An `invoke_profiles:` entry describes one agent CLI's headless dialect; a template opts in with `invoke: {profile: <name>, …}`, inline fields overriding the named profile's field-by-field (they compose — this aspect is deliberately not either/or).
Because a template is a role's box, this is the harness↔role seam: one template's package set + `FABER_AGENT_CLI` pick the binary, its `invoke:` picks the dialect, and its opaque `run.env` carries provider/endpoint knobs — so different roles in one workflow can run different harnesses against different endpoints.
A template with no `invoke:` gets the anonymous built-in default, byte-identical to the invocation faber always emitted; faber ships no vendor profile.
Explicit emptiness is meaningful: `prompt_flag: ""` makes the prompt positional, `model_flag`/`effort_flag`/`budget_flag: ""` drop the pair, `fixed_flags: []` drops the tail; an *absent* field inherits instead.
The resolved profile lands in the IR and reaches the box as `FABER_INVOKE_PROFILE`; `faber validate` checks profile rules (a `{body}`-carrying prompt template, skill injected exactly once, a `$HOME`-contained `session_dir`) at compile time, never mid-run.
The optional session dialect — `session_dir` (where the harness writes session transcripts) and `resume_argv` (how it resumes the latest one) — powers per-attempt transcript capture (`faber run --sessions`) and session-resuming interactive re-entry (`faber resume --interactive`); see `docs/commands.md`.

## Typed params

`ParamDef` is one vocabulary used for workflow params, template inputs, and template outputs alike: `type`, `required`, `default`, `enum`.
An output field a step declares is exactly what `steps.<id>.<field>` downstream may reference — there is no separate output-typing system to keep in sync.

## `generate` and loop caps

A `generate` step fans a named workflow out over items computed by an ordinary step: `source: "${steps.<id>.<field>}"` names one output field, declared `{type: object}` in that step's template, whose value is `{"items": [{"id": "I-1", "deps": ["I-0"], ...}]}`. faber derives one instance per item and inter-instance edges from each item's own `deps` field; other item fields bind through `${item.<field>}`. The source step runs in a box like any other — pinned image, the gate as its only remote, its role key, hooks and the output contract — so a typical one sets `agent_optional: true`, computes the items in its prelude, requests the agent skip, and writes `output.json` in its postlude. It must sit in the generate's own scope (a step inside a loop body is refused unless the generate is in the same body). On `faber resume` the source step always runs again, never a journal hit, so the fan-out is over the items as they are now: an item it no longer emits gets no instance.
See `spec/pipeline/arch_generate_expander.md` for the expansion algorithm and node-count bound.

`sources:` and a loop's `expect:` were removed in 0.9.0; a config that still declares either fails `faber validate` saying so.

A loop whose cap runs out fails at its post-loop selector. Raise `max` in the config and `faber resume`: a raised cap is the one config change resume accepts without `--fresh` (the journal header carries a cap-free IR key), the landed iterations stay journal hits, and the run re-enters where it stopped. Lowering a cap below executed iterations is refused.

Three bounds gate a box launch, granted together in id order: the run-wide `--max-parallel`, a generate's own `max_parallel` (its instances only), and the lane a template names. `lanes:` is a root-only substrate section of `name: max` pairs; `lanes: {landing: 1}` with `lane: landing` on the merge template makes landings strictly sequential while everything else fans out. A node held by a full pool or lane shows up on the progress stream as `ready  <step>  waiting for lane landing 1 of 1`.
