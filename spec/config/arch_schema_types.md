# SchemaTypes — the orchestrator.yaml struct tree

## What it is

The Go type definitions that mirror `orchestrator.yaml` 1:1. Every other module
receives its configuration through these types; nothing else in the engine parses
YAML. The schema is the whole policy surface of faber — if a behavior cannot be
expressed here, it is either mechanism (faber's job) or it does not exist.

## Top-level shape

A `Config` is composed from a **project assembly** (the substrate) plus six
**named component libraries**. The project file carries the substrate and an
`include:` list; each included file contributes library entries. All included
files are merged into one flat `Config` before anything else runs (see
`arch_loader.md` for the assembly algorithm).

```
Config
├── Version      int
├── Include      []string          NEW: partial-config files to pull in (paths relative to THIS file)
│                                       — substrate (below) is honored only in the root project file
├── Network      NetworkDef        workflow-level binding (name, proxy, no_proxy)   ┐
├── Remote       RemoteDef         gateway URL prefix + host-key policy             │ substrate
├── Credentials  CredentialsDef    resolver command + per-service handle modes      │ (project
├── Identities   map[string]IdentityDef    role name -> key material source         │  assembly)
├── Lanes        map[string]int            named concurrency bounds (name -> max)    │
├── Images       map[string]ImageDef       NEW: named pure Nix toolsets            ┐┘
├── Skills       map[string]SkillDef       NEW: named skill definitions            │ six named
├── Hooks        map[string]HookDef        NEW: named hook executables             │ libraries
├── InvokeProfiles map[string]InvokeProfileDef  named agent-CLI invocation dialects│ (union-merged
├── Templates    map[string]TemplateDef    the boxes — composition nodes           │  across
└── Workflows    map[string]WorkflowDef    the DAGs                                 ┘  includes)
```

### The libraries

```
ImageDef                      # a pure Nix toolset — exactly today's TemplateDef.Build
├── Packages []string         pinned Nix package names — the toolset IS the env
├── Overlay  string           optional path to a user overlay of derivations
└── Pin      *PinDef          NEW: optional {rev, sha256} nixpkgs snapshot; omitted ⇒ faber's compiled-in default

SkillDef                      # a skill definition (a SKILL.md tree)
└── Dir      string           host dir of ONE skill's tree — SKILL.md sits at its root

HookDef                       # a hook executable
└── Path     string           opaque host script path

PinDef                        # an optional per-toolset nixpkgs snapshot
├── Rev      string           nixpkgs revision (commit or release tag)
└── SHA256   string           fetchTarball hash

InvokeProfileDef              # an agent-CLI invocation dialect (all fields optional; absent ⇒ built-in default)
├── Subcommand     []string   argv tokens between the CLI and the prompt (default none)
├── PromptFlag     *string    flag carrying the prompt (default "-p"; explicit "" ⇒ the prompt is a bare positional argument)
├── SkillMode      string     prefix | flag (default prefix: the skill is injected into the prompt via {skill})
├── SkillFlag      *string    the argument name carrying the skill when SkillMode is flag (explicit "" clears an inherited flag when overriding a profile to prefix mode)
├── PromptTemplate string     template over {skill} {body} {extra} (default "/{skill}\n\n{body}{extra}")
├── FixedFlags     []string   literal argv tail always appended (default ["--permission-mode", "bypassPermissions"]; explicit [] ⇒ none)
├── ModelFlag      *string    flag for FABER_MODEL (default "--model"; explicit "" ⇒ the pair is never emitted)
├── EffortFlag     *string    flag for FABER_EFFORT (default "--effort"; explicit "" ⇒ never emitted)
├── BudgetFlag     *string    flag for FABER_MAX_BUDGET (default "--max-budget-usd"; explicit "" ⇒ never emitted)
├── SessionDir     *string    $HOME-relative path where the harness writes session transcripts (default none: no capture; explicit "" clears an inherited value)
└── ResumeArgv     []string   argv resuming the harness's most recent session in SessionDir (default none; explicit [] clears)
```

### Optional per-image nixpkgs pin

An `ImageDef` (and the inline `BuildDef`, below) may carry an optional
`pin: {rev, sha256}` — the nixpkgs snapshot the toolset builds against, overriding
faber's compiled-in default. Different projects need different toolchains: a box
whose `spex` needs Go 1.25 requires a newer nixpkgs than the default (24.05 → go
1.22) ships. Because the component-library model makes an image a reusable
*toolset*, the nixpkgs pin belongs on the toolset, not hardcoded in the engine.
Omitting `pin` selects faber's default pin, so an image with no pin builds
byte-identically to today.

```yaml
images:
  go-box:
    packages: [go, git, spex, br, claude-code]
    overlay: ./overlay.nix
    pin: { rev: "25.11", sha256: "…" }   # optional; omitted ⇒ faber's default pin
```

`pin` is config's **own** `PinDef{Rev, SHA256}` type. Config **must not** import the
infra package — the dependency direction is infra→config — so faber keeps a
`config.PinDef` distinct from `infra.NixpkgsPin`; the infra adapter maps
`config.PinDef → infra.NixpkgsPin` at the config→infra boundary, where the resolved
build crosses into ImageBuilder (see `spec/infra/impl_nix_build.md`). The
compiled-in default is *not* removed: ImageBuilder resolves the effective pin per
build — the build's `pin` when set, else the engine default. A fully-empty `pin: {}`
normalizes to absent (nil) — only a nil pin yields the `omitempty`-absent IR that
keeps a pin-less toolset byte-stable. If `pin` has any field set, **both** `rev` and
`sha256` are required (a partial pin is a field-pathed Loader error), and — because
the pin is now **user-supplied splice material** fed into infra's `fetchTarball`
call — each value is charset-validated at the Loader (restricted to a safe charset),
a field-pathed error on violation. See `impl_schema_structs.md`.

`Images`, `Skills`, `Hooks`, and `InvokeProfiles` are keyed by name; templates
reference them by name. A library entry is inert data — faber never reads a
`Dir`/`Path`/`Overlay` at load time; they are opaque paths resolved relative to
the file that declared them (see "Path resolution", below).

### Invocation profiles — the agent dialect as data

The one nondeterministic phase of a box is a single headless agent-CLI
invocation, and its *shape* — where the prompt rides, how the skill is
activated, which flags carry model/effort/budget — is vendor dialect: policy,
not mechanism. An `invoke_profiles:` entry makes that shape data. The engine
keeps **zero vendor names**; it keeps one *anonymous built-in default* whose
field values reproduce the previous hardcoded behavior byte-for-byte, and every
other dialect (Goose, or anything else) ships as user configuration — never as
an engine preset.

```yaml
invoke_profiles:
  goose:                       # an example the USER writes; faber knows no vendor
    subcommand: [run]
    prompt_flag: -t
    skill_mode: flag
    skill_flag: --recipe
    prompt_template: "{body}{extra}"
    fixed_flags: []
    effort_flag: ""            # this harness has no effort flag — the pair is dropped

templates:
  implementer:
    invoke: {profile: goose}   # named ref; inline fields override field-by-field
  reviewer: {}                 # no invoke: ⇒ the built-in default — IR byte-identical to before
```

A template opts in with `invoke:`: an optional `profile: <name>` reference into
the library plus any inline `InvokeProfileDef` fields, which override the named
profile's field-by-field; a template may also inline a full profile without
naming one. Field-level absence is what layers: an *absent* field inherits
(inline ← named profile ← built-in default), while an *explicitly empty* value
is meaningful for the pointer/slice fields (`prompt_flag: ""` ⇒ positional
prompt; `model_flag`/`effort_flag`/`budget_flag: ""` ⇒ the pair is never
emitted; `fixed_flags: []` ⇒ no fixed tail; `skill_flag: ""` ⇒ clears an
inherited flag, e.g. when overriding a flag-mode profile back to prefix mode). A template with no `invoke:` block
gets the built-in default and emits IR byte-identical to before the field
existed (golden-guarded).

Because a template is a role's box, this is also the harness↔role wiring seam:
one template runs one harness. The binary comes from the template's package set
and `run.env.FABER_AGENT_CLI`, the dialect from `invoke:`, and any
endpoint/provider configuration (e.g. a local or self-hosted endpoint) from the
template's opaque `run.env` — so an `implementer` template can run one harness
against a self-hosted endpoint while a `reviewer` template runs another, purely
as config.

Validation happens at `faber validate`, never mid-run, field-pathed and
collected. Over each *effective* profile (defaults ⊕ named profile ⊕ inline
overrides), both per referencing template (`templates.<t>.invoke…`) and
standalone per library entry (`invoke_profiles.<name>…`, defaults applied — a
library dialect must be valid on its own, like an image):

- `templates.<t>.invoke.profile` must name a declared profile (dangling-ref
  error with did-you-mean).
- `skill_mode` must be `prefix` or `flag`.
- the effective `prompt_template` must contain `{body}` (a prompt that cannot
  carry the context bundle is never expandable).
- `skill_mode: prefix` requires `{skill}` present in the effective
  `prompt_template` (an unreachable skill is a dead template) and forbids
  `skill_flag` (meaningful only in flag mode).
- `skill_mode: flag` requires a non-empty `skill_flag` and forbids `{skill}` in
  the effective `prompt_template` (the skill must be injected exactly once —
  this also catches switching the mode while keeping the default template).

Placeholders are the closed set `{skill}`/`{body}`/`{extra}`; any other braced
text in `prompt_template` is opaque prompt bytes passed through verbatim. The
resolved profile is compiled into the IR (`ResolvedTemplate.Invoke`) and rides
to the box as the engine-owned `FABER_INVOKE_PROFILE` JSON — engine-owned like
every `FABER_*` name, so template env may never set it (only
`FABER_AGENT_CLI` is excepted there).

Two profile fields describe the harness's *session state* rather than its
argv — where the harness keeps native session transcripts and how it resumes
one are vendor dialect too, so they are profile data, never engine code:

- `session_dir` — the `$HOME`-relative path where the harness writes session
  transcripts. When the operator enables session capture (`faber run
  --sessions`, a per-run toggle — see the pipeline module), each attempt gets
  a live host bind at exactly this path. Validation: relative to `$HOME`
  (never absolute), no `..` segment, and not `.`/empty-after-clean (the bind
  must land strictly inside the box's `$HOME` tmpfs, never over it or outside
  it). Config guidance, not enforcement: point it at the narrow transcript
  subpath, not the harness's whole state directory — wider paths can carry
  checkpoint copies of the workspace and drag repo-class I/O through the
  host bind.
- `resume_argv` — the argv that resumes the harness's most recent session in
  `session_dir`; interactive re-entry launches it instead of the fallback
  shell when a saved session exists. Validation: `resume_argv` without a
  `session_dir` in the same effective profile is an error (there is nothing
  it could resume), and its tokens must be non-empty.

Both default to none — the anonymous built-in default profile knows no
session layout, so capture and session re-entry activate only through user
profile data. Absent fields keep the resolved profile's JSON byte-identical
to before the fields existed.

### TemplateDef — a composition node

A template no longer inlines its toolset; it *references* library entries by name
and adds the per-box runtime knobs and the typed I/O contract. Every reference
resolves at desugar time into the existing `ResolvedTemplate` IR (see
`arch_desugarer.md` / `arch_ir_model.md`) — the resolved shape handed downstream
is unchanged.

```
TemplateDef  (named-reference form)
├── Image     string               ref → Images        (the box's toolset)
├── Identity  string               ref → Identities    (one key per box)
├── Lane      string               ref → Lanes         (one lane slot per box while it runs; "" = none)
├── Skill     string               ref → Skills        the PRIMARY skill the box activates (/<skill>)
├── Skills    []string             refs → Skills       every skill delivered into the box (superset incl. Skill)
├── SkillsLink string              in-box $HOME-relative discovery path (was skills.link); required when Skills is non-empty
├── Model     string               REQUIRED opaque agent pass-through (the box renders it via the profile's model flag)
├── Effort    string               REQUIRED opaque agent pass-through (the box renders it via the profile's effort flag)
├── AgentOptional bool             agent_optional: the template's prelude may skip the agent (FABER_SKIP_AGENT=1 in bundle.env); default false — the agent runs
├── Invoke    *InvokeDef           invoke: {profile: <name>, …inline overrides} — the agent-CLI dialect; absent ⇒ built-in default
├── Hooks     HookSet              {context, prelude, postlude, on_failure} — each a ref → Hooks
├── Run       RunDef               resources, runtime, env, volumes {<name>: /container/path} — docker named volumes, faber-<project>-<name> (+ Identity, back-compat)
├── Inputs    map[string]ParamDef  typed slots
└── Output    map[string]FieldDef  typed output schema (validated at the boundary)
```

`Skill` names the leading `/<skill>` of the agent prompt. Its meaning depends on
which `skills` mode the template uses, and the two modes are the *only* place the
"`skill ∈ skills`" rule applies:

- **Named-skills mode** (`skills: [<name>…]`, a library reference list): `Skill`
  is *also* a library reference. The Loader requires every list entry `∈ Skills`
  and requires the primary `Skill` to be one of the listed names (a template that
  activates a skill must also deliver it). `Skills` is then the set of skill
  *definitions* delivered into the box's `/faber/skills` tree.
- **Inline mode** (`skills: {dir, link}`) **or no `skills` at all**: `Skill` is a
  **free-form prompt token** — the literal `/<skill>` the agent reads — NOT a
  library reference. There is no `skill ∈ skills` check and no library-existence
  check on it; this is exactly today's behavior. (Every current config sets
  `skill:` with no `skills:` library, and must keep validating.)

`SkillsLink` is agent-specific and opaque to faber: a claude box sets it to
`.claude/skills`, a different agent sets whatever it reads; faber never learns
`.claude`. See "Skills assembly", below, for how N named skills become the one
`/faber/skills` tree and how the inline form maps to a single direct mount.

### Dual-mode: inline forms remain valid (back-compat)

A template may express the `image`, `hooks`, and `skills` aspects EITHER by named
reference (above) OR with the current inline forms. Desugar resolves both to the
same `ResolvedTemplate`, so the smoke config and every `examples/` config keep
working unchanged.

```
TemplateDef  (inline form — current schema, still accepted)
├── Build     *BuildDef            inline {packages, overlay, pin}  (instead of Image)
├── Hooks     HookSet              values are PATHS (instead of hook names)
├── Skills    *SkillsDef           inline {dir, link}             (instead of a name list + SkillsLink)
│                                    dir = a skills-ROOT holding <name>/SKILL.md subtrees (see below)
├── Skill     string               the primary skill token (a free-form /<skill>, not a ref, in this mode)
├── Model     string               REQUIRED opaque agent pass-through (the box renders it via the profile's model flag)
├── Effort    string               REQUIRED opaque agent pass-through (the box renders it via the profile's effort flag)
├── AgentOptional bool             agent_optional: prelude-skippable agent (shared with the named form)
├── Invoke    *InvokeDef           invoke: — shared with the named form (a full inline profile needs no profile: name)
├── Run.Identity string            identity (instead of top-level Identity)
├── Inputs / Output                unchanged
```

Exclusivity — a template may not mix inline and named for the *same aspect*
(the Loader reports a field-pathed violation):

| Aspect | Named form | Inline form | Conflict error |
|--------|-----------|-------------|----------------|
| image | `image: <name>` | `build: {packages, overlay, pin}` | both `image:` and `build:` set |
| skills | `skills: [<name>…]` (+ `skills_link`) | `skills: {dir, link}` | `skills` list *and* mapping — impossible in one node; `skills_link` set alongside inline `{dir,link}`; **`skills_link` set with an empty/absent `skills` leg** (a dangling discovery path with nothing to deliver) |
| hooks (per field) | bare name → Hooks | path (contains `/`, or begins `.`/`~`/`/`) | a bare name that resolves to no hook is a dangling-ref error, never a silent path |
| identity | top-level `identity: <name>` | `run.identity: <name>` | both set |

The `invoke:` aspect is deliberately **not** exclusivity-checked: `profile:
<name>` and inline fields compose (inline overrides the named profile
field-by-field) instead of excluding each other, because a dialect tweak
("same harness, no budget flag") is an override, not a second form. See
"Invocation profiles" above.

**Spelling asymmetry (intentional, verdict: correct).** The named form carries
the discovery path as the top-level template field `skills_link`, while the inline
form carries it as `skills.link` (a member of the `{dir, link}` mapping). This
asymmetry is deliberate — the named `skills:` value is a bare sequence with no room
for a sibling `link`, so it lives on the template; keep `skills_link` on the
template. Both spellings mean the same in-box `$HOME`-relative discovery path.

Disambiguation is by YAML node kind and lexical form, so it is deterministic:

- **image**: `image:` (a scalar) vs `build:` (a mapping) are distinct keys.
- **skills**: the `skills:` value is a *sequence* ⇒ named form; a *mapping*
  ⇒ inline `{dir, link}` form. One key, two node kinds, no ambiguity.
- **hooks**: each `hooks.{context,prelude,postlude,on_failure}` value is a **path** iff it
  contains a path separator `/` or begins with `.`, `~`, or `/`; otherwise it is a
  **hook name** resolved against the `Hooks` library. This path test is
  POSIX-oriented (it keys on `/`, `.`, `~`), which matches faber's Linux-container
  host convention. Existing configs use `./hooks/…` paths and are therefore always
  read as inline paths — unaffected.
- **identity**: top-level `identity:` is an alias for `run.identity:`; at most one
  may be set.

### Path resolution (supersedes the old CWD-relative rule)

`include:` paths AND **every declared file path** inside any config resolve
**relative to the file that declares them**, not the process CWD. The full list is:
image `overlay`, skill `dir`, hook `path` (and the inline `build.overlay`,
`skills.dir`, `hooks.*` path forms), the substrate paths `identities.*.key`
(e.g. `./keys/…`) and `credentials.resolver` and `remote.host_key_file` — so the
rule is uniform: *every* file path a config names is declarer-relative, with no
carve-outs. (Substrate lives in the root file, so the identity/credential paths are
declarer-relative to the root; the rule is stated uniformly so no reader has to
special-case them.) The Loader rewrites each to an absolute path at load time, so
the merged `Config` (and therefore every `ResolvedTemplate`) carries absolute
paths and downstream is unaffected in shape. This fixes the multi-file-composition gotcha and is the one
rule that makes `include:` sane. For a single-file config run from its own
directory the result is byte-identical to today's CWD-relative behavior, so
existing configs are unaffected. This **supersedes** the prior "CWD-relative,
resolved like the hook/overlay paths" rule stated for `skills.dir` and the hook
paths.

### Composition — the `include:` directive

`include: [<path>, …]` at the top level pulls in partial-config files. Each
included file is itself a `Config` fragment that may contribute any of the five
library maps (`images`/`skills`/`hooks`/`templates`/`workflows`). Assembly is the
**union** of the named maps across the root file and all included files.

- **Substrate is root-only** (reviewer decision iii — *kept*). `version`/`network`/
  `remote`/`credentials`/`identities` are honored only in the root project file; an
  included file that sets a substrate key is a violation, **recorded during
  Assemble with file provenance and surfaced through the collected `Validate`
  report** (an included file is a library, not a second project). *Rationale:* of
  the vocabularies, `identities` (unlike images/skills/hooks/templates/workflows)
  is locked to the root — identity definitions therefore cannot be modularized into
  a library file, so a template-library file that references an identity depends on
  the root project supplying it. Keeping the whole substrate root-only makes that
  dependency direction uniform and unambiguous.
- **Duplicate name across files is an error** — no silent last-wins. If two
  distinct files both define `templates.review` (or any same-key entry in the same
  library), it is **recorded during Assemble with both file paths and surfaced
  through the collected `Validate` report**, so assembly is deterministic and
  order-independent. (Duplicate keys need per-file provenance the merged `Config`
  no longer carries, which is why they are caught at Assemble, not Validate — see
  `arch_loader.md`.)
- **Nesting + cycles.** An included file may itself `include:`; resolution is
  transitive. Each file is identified by its resolved absolute path: a file
  re-encountered on the current include stack is a **cycle error** and one of the
  two Assemble **hard stops** (a cycle cannot yield a `Config`, so it cannot be
  collected), naming the path chain; a file reached twice by distinct paths (a
  diamond) is merged **once**, not flagged as a duplicate.
- **Paths are declarer-relative** (see "Path resolution").

### Skills assembly

This is the one genuinely-new delivery mechanism. It has two shapes that must not
be conflated, because `SkillDef.dir` and inline `skills.dir` are **different
directory levels**:

- **`SkillDef.dir`** (named-form source) is *one* skill's tree — `SKILL.md` sits
  at its root, with no `<name>/` wrapper.
- **inline `skills.dir`** is a **skills-root** — a directory whose children are the
  `<name>/SKILL.md` subtrees. It is already the exact shape `/faber/skills` expects.

Both resolve to the single read-only `/faber/skills` tree the image builder
bakes, but they get there differently:

- **Named form** (`skills: [implement, go-expert]`): each name resolves via the
  `Skills` library to a single-skill `Dir`. Desugar records the ordered,
  name-deduped source set `[(name → Dir), …]` on `ResolvedSkills.Sources`, plus the
  primary `Skill` and `SkillsLink`. The **image builder** (see
  `spec/infra/impl_nix_build.md`, "Engine inputs") then composes those N
  single-skill dirs into one tree by **copying** each source into `<stage>/<name>`
  as real files beside the rendered expression and bakes `<stage>` as
  `/faber/skills`.
- **Inline form** (`skills: {dir, link}`): Desugar records the dir **directly** on
  `ResolvedSkills.Root` (NOT a wrapped one-entry `Sources`), because `dir` already
  is a `<name>/SKILL.md` root. The builder bakes that root as `/faber/skills` with
  **no `<name>` wrapper**. Wrapping it
  as `<stage>/<name> → dir` would introduce a spurious extra level
  (`/faber/skills/summarize/summarize/SKILL.md`) and is explicitly *not* done.

In both cases the box sees one `/faber/skills` tree of `<name>/SKILL.md` entries,
read-only image content at the fixed neutral path (`contract.ContainerSkillsDir`),
and still symlinks `$HOME/<SkillsLink> → /faber/skills` from `FABER_SKILLS_LINK`.
The path, the read-only property, and the agent's symlink phase are all
**unchanged**; the staging happens at build time in the image builder, and the
tree's bytes fold into the image tag.

The only IR shape delta versus today is on the *source side* of the skills leg (a
single `{dir, link}` widens to `{sources | root, primary, link}`, exactly one of
`sources`/`root` populated). The in-box contract and the agent box are
byte-stable; the image builder, which bakes the tree, is the one consumer that
reads the two shapes. See the reviewer note in `arch_desugarer.md` and the unified
`SkillsRef{Names, Inline}` struct in `impl_schema_structs.md` — this section's
two-variant view (named `Sources` vs inline `Root`) is the *resolved* projection of
that single unmarshal-time `SkillsRef`.

```
WorkflowDef
├── Params   map[string]ParamDef   the typed params interface
└── Steps    []StepDef             ordered list; order is documentation, edges are truth
```

`StepDef` is a tagged union with exactly three mutually exclusive forms:

| Form | Fields | Desugars to |
|------|--------|-------------|
| use-step | `id`, `use` (template or workflow name), `with`, `when`, `depends_on`, `retry`, `on_failure` | one `agent` or `sub-workflow` IR node |
| loop-step | `id`, `loop {max, until, steps}` | an unrolled conditional chain (see Desugarer) |
| generate-step | `id`, `generate {source, workflow, with, max_parallel}` | one `generate` IR node, fed by a data edge from the step `source` names |

A generate's `source` is exactly one `${steps.<id>.<field>}` reference: the
items are computed by an ordinary box step, and the field, declared `type:
object` in that step's template output, carries `{"items": [{"id", "deps",
...}]}`. The step resolves in the generate's scope as a `with:` reference
does, except that a step inside a loop body the generate is outside of is
refused (it would resolve to the post-loop selector; the step a generate
reads always re-runs on resume, see Desugarer).

Two keys of 0.8 are refused by name, so a stale config says what replaced
them instead of being silently ignored by the lenient decoder: a workflow's
`sources:` ("sources were removed in 0.9.0: produce the items as a step
output and reference it as generate.source") and a loop's `expect:` ("loop
expect was removed in 0.9.0"). The schema structs keep the two keys only to
refuse them.

## The params typing vocabulary

`ParamDef = {type: string|int|bool|object, required: bool, default: any, enum: []}`.
The same vocabulary types workflow params, template inputs, and template output
fields — one type system end to end, so a `${steps.X.field}` reference can be
checked against a slot without conversion rules.

`repo` is deliberately not special: it is an ordinary optional param that templates
consume as an input slot. It is never baked into an image, and a step-level `with:`
can override it for multi-repo runs.

## The closed set of binding sources

A `with:` value is either a literal or one interpolated reference. References have
exactly three roots:

- `${params.name}` — a workflow param
- `${steps.id.field}` — a prior step's output field (**this is the DAG edge**)
- `${item.field}` — the current generate item (only inside a generate's `with:`)

A generate's `source:` uses the same `${steps.id.field}` form.

Nothing else interpolates. There is no environment access, no host filesystem
access, no arbitrary expression in a binding — conditions (`when:`, `until:`) are
CEL and live in their own fields.

## Design rationale

- **Maps keyed by name, not lists with name fields**, for every library
  (images/skills/hooks/templates/workflows) and identities: names are identity,
  duplicates within one file are impossible by construction, and `$ref`-style
  reuse (`image: base`, `use: task`) is a map lookup. Duplicates *across* included
  files are the deterministic assembly error above.
- **Libraries, not inlining.** Splitting the pure toolset (`images`), the skill
  definitions (`skills`), and the hook executables (`hooks`) out of the template
  makes each reusable across templates and composable across files, while the
  template becomes a thin composition node. Dual-mode keeps the old inline forms
  valid so the change is additive, never a migration.
- **No domain fields.** The reference workflows (see `spec/test_reference_workflows.md`)
  express claim/review/merge purely through hook paths, skill names, and param
  names. Reviewers of schema changes should reject any field whose name encodes a
  tracker, gate, or spec-tool concept (see project requirement "Mechanism, not policy").
- **yaml.v3 struct tags only**; custom `UnmarshalYAML` is reserved for the StepDef
  union, the compact `with:` forms, and the `skills:` sequence-or-mapping
  disambiguation — everything else round-trips mechanically.

Requirements implemented: Workflow schema definition, Typed params interface,
Opaque policy seams.
