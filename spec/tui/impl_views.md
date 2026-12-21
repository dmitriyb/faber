# Implementation: Views and actions

## Entry (tui.go, app.go)

```go
type Options struct { Store *failure.Store; Images ImageProbe; Keys KeyProbe; LogDir, Executable string; Now func() time.Time }
type KeyProbe interface { Resolve(ctx, role string, def config.IdentityDef) (source string, err error) }   // the run's registry+locator hop, read-only
type ImageProbe interface { Tag(*config.ResolvedTemplate) (string, error); Exists(ctx, tag string) (bool, error) }
func New(Options) *UI                     // config.UIRunner
func (u *UI) Run(ctx, config.UIOptions) error   // signal.NotifyContext(SIGINT, SIGTERM, SIGHUP) around the loop

type model struct {            // re-derived from the store at every tick/key
    screen string              // "home" | "run"
    project *Project; runs []RunRow; runSel, wfSel int; focus string   // wfSel runs over the workflows, then the preflight classes
    pfDrill string; pfSel int                                           // the preflight class drilled into ("" = none) and its cursor
    rfocus string; soff, ooff int                                       // Run: "list" | "step" | "output", and the STEP / OUTPUT scroll offsets
    scur int; hopen map[string]bool; slines []sline                     // STEP's line cursor, the hook-event folds by step|attempt|event key, the lines as last drawn
    cache *replayCache; irs *irCache; stats History; hscope string; statsVer int; loadErr string
    run *RunView; preview bool
    pfocus bool; psel int; popen, pauto map[string]bool; plines []pline   // the preview pane: focus, cursor over block heads, folds, one-time auto-open
    rows []row; sel int                   // tree
    frows []frow; fsel int                // flow
    fpick map[string]int                  // flow: the iteration picked per loop instance path (absent = the latest)
    wstack []wlevel; wroot string         // the Workflow screen: the generates opened, each {run, fsel, sel, path}, and the workflow it was opened on (the header, r)
    rdrill []drill                        // the Run flow: the levels opened, each {gen, name, target, item ("" for the instance list), fsel, sid}; ids only, so every tick re-derives the rows
    trows []trow; tsel, tzoom int; tpath []string; tback []int   // timeline: the current level's rows, the prefixes drilled into, the cursors to restore
    view string; follow bool; filter string; open map[string]bool; selLines []string
    prompt *prompt; quitCmd, status string; bellNext bool
}
func (m *model) loop(ctx) error            // openTerminal → readKeys goroutine → refresh → draw; tick 1s | key → handle → draw
func (m *model) refresh(ctx)               // project on config mtime (images every 30 ticks); runs by stat; stats when the cache version moved; the open run
func (m *model) handle(ctx, key) bool      // false = exit; 0x03/0x04 (Ctrl-C/D in raw mode) exit anywhere; prompt first, then per screen
```

The cmd wiring fills `Options` with the store, an image probe over the
image tagger and the docker client, and `<state>/logs` as the log dir.

## Model (model.go, tree.go, flow.go, timeline.go)

```go
loadProject(ctx, path, images, keys) *Project     // Load → Validate → Desugar each workflow → probe per template → preflight; mtime kept
preflight(ctx, cfg, irs, dir, keys) Preflight     // roles (used? resolves?), templates' hook slots (script exists?), resolver (exists?), services (named); Check{Name, State, Detail, Fix, Used}
needsOf(project, ir) Preflight                    // the preflight narrowed to one workflow's templates
classesOf(pf, templates, templateCount, withConfig) []PreflightClass   // the checklist: {Name, State, Detail, Items []PreflightItem{Who, What, Fix}} for config, images, keys, hooks, credentials
preflightClasses(project) / needsClasses(project, ir)   // Home's five classes / the preview's four
previewPane(st, m, w) []string                    // the preview's right pane as foldable blocks; sets m.plines for the pane cursor
configMTime(path) time.Time
irCache.get(path) (map[string]*config.IR, error)  // a run's IR by its header's config path, re-derived when the file moved
replayCache.get(id) (*failure.Replay, error)      // Store.Load keyed on the journal's size+mtime; version bumps per replay
loadRuns(cache, now) ([]RunRow, error)            // AuditRuns + each replay: config.RunState, wall, live step, failed
runState(audit, rp) string                        // the faber runs vocabulary, FAILED/ok by the failed count when settled
runningOf(rp) []Running                           // failure.Replay.Running: last start per step with no result written after it in the journal
stats(cache) History                              // by workflow, then leaf step name: p50/p90/p99 and N over every ok executed attempt in the store
runStats(rp) map[string]Stats                     // the same over one replay: the "this run" scope
loadRun(cache, irs, id, history, scope, now) (*RunView, error) // replay, IR via the header's config (Err when it no longer loads), RunReporter{Targets}, bounds, Stats in the scope
previewWorkflow(project, name) (*RunView, error)  // an empty replay over the IR: the preview
outputTail(runDir, nodeID, attempt, n) []string   // pipeline.AttemptDir + OutputLogName; n <= 0 reads nothing (the container's stderr, live; the box's stdout is the frame stream the pipeline demultiplexes into the same attempt dir, so every path the view reads is unchanged)
hooksBlock(st, m, id, avail, w) []sline           // pipeline.AttemptEvents per attempt (the starts' attempts and the record's), each attempt's outcome from the record; nil without events or room
haltNext(id) string                               // the newest halt event's next field, for the now strip
crumb(id, workflow, bounds) string                // the stream's breadcrumb
treeRows(v, open, now) []row                      // ReadingOrder folded; row{indent,status,name,dur,note,id,kind,since}
flowRows(v, preview, now, pick) []frow            // structure from iteration 1, state from the picked iteration (the latest by default)
flowRowsAt(v, ir, prefix, preview, now, pick)     // the same over ir with the state read under prefix: an instance's flow (target IR, <gen>[<item>]/)
instanceRows(v, gen) []frow                       // a generate's instances, one `inst` row per item
timelineRows(v, prefix, now) []trow               // one level: attempts under prefix grouped by their next id segment (group = enterable, else a step)
levelSpan(v, prefix, now) (t0, t1, ok)            // the axis of a level
```

`row.kind` is `step | loop | iter | range | gen | item`; only step rows
have a STEP pane and an output tail. An iteration expands when
`open[prefix]`, its status is not ok, or a start with no result sits under
it; an iteration the rollup does not count yet but the starts hold is always
expanded. An iteration or loop row reads `running` only while the run is
live and a running node sits under it (a dead run's unfinished start is
absent).

`frow.kind` is `open | close | step | gen | sub | items | inst`: a loop's frame
edges, a step (its guard and `depends_on` are not on the row; STEP reads
them from the IR — `when` of the node, the ordering edges into it, an edge
out of a selector being the loop's plumbing and never shown), a generate with its
instances (an `items` row at the generate's depth, one `[id state]` cell
per item, the state by `instanceRunning` as the tree's), a sub-workflow as a group row with its body one level in, and
a generate's instance on the instance list. Every row carries `sid`, its
id in the structure (iteration 1's, so it is the same in every
iteration), and `frame`, the index of the nearest `open` row around it
(-1 for none; a sub-workflow row is not a frame), and `stop`, whether the
cursor rests there, both set once when the rows are built. An `open` row
carries the loop's instance path, the shown iteration and how many iterations
have an executed or started node; a `gen` row its target workflow. The
flow cursor rests on `step`, `gen` and `inst` rows, and on a run's `open`
row that no `step` or `gen` row names as its `frame` (its own `frame` is
itself); never on a closing edge. Left and right page the cursor's frame:
they set `fpick[path]` within 1..executed (the latest drops it, so the
frame keeps tracking the latest), drop every pick under `path@`, turn
follow off, and put the cursor back on the row with the same `sid`; `f`
clears `fpick` and `rdrill`, and opening a run clears `rdrill`. `enter`
on a run's `gen` row with items pushes a list level named by the
generate's crumb (`rounds 1/2 > tasks` inside a loop), on an `inst` row
an instance level; `esc` and backspace pop, before an `esc` clears a
filter the flow does not show, with the cursor back on the row of the
same `sid`. On the Workflow screen
enter on a `gen` row pushes `wlevel` and shows `previewWorkflow` of the
target; left, esc and backspace pop it.

STEP's lines are `sline{text, key, open}`: a line with a key is a fold
head (an attempt, `<id>|a<N>`, or an event, `<id>|a<N>|e<line>`) and
`open` its fold as drawn. With STEP
focused `j`/`k` move `scur` over every line but blank ones, `enter` on a
head flips its fold, and the window keeps `scur` in view; when lines come
or go above it (a live attempt's events) `scur` stays under the head it
was under. One frame reads a step's event files once (`hmemo`). The newest attempt starts
open, the rest closed; `hopen` holds the folds the user set, by key, and
is cleared when another run opens. A step's attempts are its newest
series of starts (a resume numbers from 1 again); while that series has
an unfinished start the result record is an earlier execution's and is
not read. A head too wide for the pane continues on the next line, a
name longer than the line split, never cut.

## Screens (home.go, run.go, flow.go, timeline.go)

```go
renderHome(f, st, m); renderRun(f, st, m); renderWorkflow(f, st, m)
projectPane / runsPane / footer                 // Home panes; runs fold to id/state/now under 100 columns, the id its tail under the header's id width
checklistLines(st, classes, w, budget)          // the header, a line per class, up to budget problem rows each, "+k more"; budget 2, or 1 under 30 rows
drillPane(st, m, w, h)                          // PREFLIGHT > <class>: every item with its fix, cursor pfSel, window
nowStrip / treePane / stepPane / outputPane     // Run; STEP's share from the layout file; STEP and OUTPUT drop soff / ooff rows from their top (the tail keeps ooff lines back) and say how many lie above
flowPane / timelinePane                         // the other two views; each owns its cursor
onePane / selectedStrip                         // under the two-pane width: the focused pane the whole width, the list with its selected row's line; guides and the floor are the flow's and render's
decisive(ir) map[sid][]field                    // the outputs a when or a selector's exhaustion reads: steps["<id>"].<field>, ids at iteration 1
untilOutcome(m, open)                           // a shown iteration's end: a later one ran (did not hold), the rollup's Exhausted, ok (held), else not evaluated yet
whyBlock / outputsBlock / stepSide              // STEP's tables, and STEP for a loop edge, a generate, an instance
renderWorkflow under two_panes                  // one pane: the list (tab  DETAILS) or the blocks under DETAILS, pfocus choosing; fitVerdict keeps a head's last part
nodeOf(id) (*Node, *IR)                         // the run's IR, or for <gen>[<item>]/<rest> the generate's Gen.Workflow target, the rest resolved there again (a generate inside an instance)
orderedAfter(ir, id)                            // depends_on as written: an ordering edge's source folded to its segment at id's level, an iteration's chain to the next dropped
fit(s, n) / fitParts(parts, n, sep) / fitLead   // whole or nothing; fitParts counts what it leaves "+k", fitLead drops the tail; names alone go through trunc's ~
wordWrap(s, n) / wrapRow / indentWrap           // a long value wraps in its column, a word longer than a line split, never cut
nowLineParts / nowParts                         // the now line's parts, fitted at draw time: Home computes them on refresh, draws them at its width
footerLines / putKeys                           // the legend; past layout.FooterRows rows it is "? keys   q <word>", ? drawing every key over the body, in columns, until ? or esc
```

The cursor's plate is `style.plate(text)`: the bright black background
under the row's own text, `sgrReset` inside re-opening it, tertiary text
lifted to white, the glyph set's ends around it (none in ASCII); without
colour it is the text unchanged, the pointer marking the row.

Box-derived text (output tails) passes `sanitize`: printable ASCII only,
tab as four spaces, anything else `?` — so a box can never write a glyph of
uncertain width; the view's own glyphs come from the glyph set, one cell
each, and the renderer counts one cell per rune.

## Actions (app.go)

`spawn(sub, args…)`: `os.Executable()` (or `Options.Executable`), args plus
`--config` for run and `--progress json`, `Setsid`, stdout+stderr to
`<LogDir>/<sub>-<timestamp.ns>-<pid>.log`, `Start` then a reaping
goroutine; the status line names the command and the log. `p`:
`Store.RequestPause` only when the row is LIVE. `R`: refused with a
message on a LIVE row (the run holds its own lock). `q` on a run:
`quitCmd` = the selected failed step's `faber resume <id> --interactive
<step>` or, for a paused/failed run, `faber resume <id>`, printed after
the terminal bracket closes; opening another run clears it.

## Renderer (render.go, term.go)

```go
type frame struct{ w, h int; rows []string }; put(y, s); bytes(); plain()
fitRow(s, w)                                    // cut by visible width, codes balanced
type style struct{ color bool; g *glyphSet }   // chrome/ident/dim/accent/plate/status/rule; g nil reads as ascii
type glyphSet struct{ H, V, TL, TR, BL, BR, Loop, Ptr, Closed, Open, PlateL, PlateR, Bar, Axis, Window string }
layout                                          // layout.json, go:embed: glyph sets, tiers, shares, header parts by width
glyphsFor(mode, getenv) (*glyphSet, probe bool)  // --glyphs: ascii | unicode | auto (unicode on a UTF-8 locale, probe set)
startProbe(w) / probeGlyph                      // written once the terminal opens when probing: "\r─\x1b[6n"; the report arrives as key{name: "cpr", col}, col > 2 taking ascii, any other key ending the probe
cols(cells, widths); panes(st, columns, widths, h)
openTerminal(in, out, fallback) *terminal       // raw + alt screen + hidden cursor; size(); close()
readKeys(r, out chan<- key)                     // runes, CSI arrows/page keys, cursor position reports, enter; a lone esc followed by a key yields both
```
