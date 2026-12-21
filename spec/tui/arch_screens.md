# Screens — Home and Run over the model

## What it is

The two screens of the live view and the model they read. Three rules keep
the view honest and bound its scope: it shows nothing the store, the
reporter and the IR cannot answer (every screen is a reading of what
`validate`, the preflight, `runs` and the report read — never a guess
about what the engine is doing), it does nothing the CLI cannot do (every
action is a `faber` command, spawned or named), and it holds no state the
journal does not (every tick and keystroke re-derives the model from the
store — journals by stat, replayed only when they grew — so a crash loses
a cursor position).

## The model

- **Project**: `config.Load` → `Validate` → `Desugar` for every workflow
  (the same pipeline `faber validate` runs); on failure only the error is
  shown, since nothing else can run. Workflows with their typed params,
  and the **preflight**: what the run would find out when a box starts,
  read before anyone presses run and never by running anything. Images:
  tag resolution plus a daemon existence check through the injected
  probe, in four states — `ok` (in the daemon), `MISSING` (not in the
  daemon: `faber build`), `FAIL` (the tag cannot be computed for a reason
  of its own: no faber-box to bake, a binary of the wrong kind), and `not
  checked` (no probe wired, the daemon unreachable, or a hook the image
  bakes is missing or broken — then the hooks class names the slot and the
  image says `hook prelude missing`, never a second FAIL). Roles: every declared identity — `unused` when no template names
  it (a template without an identity needs no key, so a declared role is
  a problem only when it is used), `ok` when a key resolves (a path-form
  key by stat; a registry role through the injected key probe, the same
  registry-plus-locator hop the run makes), `MISSING` with its fix
  (`faber add-key --role …`) when nothing does, `not checked` when no
  probe is wired. Templates: a template owns four hook slots (context,
  prelude, postlude, on_failure), each empty or holding one script; the
  only fact worth stating is a slot whose script is not there, by stat,
  named by template and slot. The
  credential resolver by path; its services only by name and mode, `not
  checked`, since only the resolver can say whether one resolves, and
  running it would be an action. A root config's paths are CWD-relative
  and are checked as such, which is also how the run opens them.
- **Runs**: the store's tolerant audit scan plus each header and replay:
  the `faber runs` state vocabulary (LIVE from the run lock, then
  incomplete, then the run-end status, with a settled run reading `ok` or
  `FAILED` by its failed count), wall time (start to the newest record, or
  to now while live), and for a live run its newest running step.
- **Running since**: the journal's `start` records — a step whose last
  start has no result written after it in the journal is running (or died
  mid-box when the run is not live); never by the record's own timing,
  which an adopted result keeps from the execution that produced it.
  Derived, never tracked.
- **Run view**: the replay, the IR re-derived from the header's config path
  the way resume does (a config that no longer loads leaves the IR nil and
  the report journal-only), the reporter with every workflow as a generate
  target so instances read in dependency order, loop caps from the IR and
  the journal, the attempt directory for `output.log`, and the
  **history**: per workflow and step name (an id's last segment, which
  repeats across loops, instances and runs; a step is the same step only
  within its workflow) the duration distribution of ok executed attempts
  — p50, p90, p99 and the sample count — in one of two scopes: **all
  runs** of this workflow in the store (the default: the step, not the
  run, sets its duration, and the sample is large enough for p90 to mean
  something) or **this run** (is this cycle slower than the others under
  the same conditions). `h` toggles the scope for the open run, and the
  screen always says which is in force: STEP's history line reads `89
  attempts   all runs of task   h to switch` or `12 attempts   this run
  …`, and `usually`/`slow` follow the same scope. p50 is the `usually
  4m10s` beside a running step (`slow` past twice); STEP shows all three
  with the count; the workflow preview has no run, so it shows p50 and
  p90 from all runs on every step row and says so, and reads as "what
  this workflow costs, from your own history".

## Home

Header (the config path, the clock — which gives way first, the path then
keeping its tail behind `~`), a rule, two panes — under eighty columns, as
on the Run screen, only the focused one the whole width, its title naming
where `tab` goes (`tab  RUNS`, `tab  PROJECT`) when that fits and not in
the preflight drill-down, which answers `esc`; the runs title gives up
`other configs: n` there — a rule, the
selected run's block, the footer. The project pane lists workflows with
`name=<required>` / `name=default` params, then the **preflight as a
checklist**: a dim header `PREFLIGHT   status   detail`, then one line per
class — `config`, `images`, `keys`, `hooks`, `credentials` — with the
state in a fixed column of four words (`ok`, `MISSING`, `FAIL`, `not
checked`, coloured) and one precise fact in the last (`valid`, `4 built`,
`2 of 4   faber build`, `3 of 3 roles`, `3 slots in 2 templates`,
`resolver ./hooks/get-token, 1 service`, `resolver missing, 1 service`, or
`2 services, no resolver needed` when every service is a proxy or helper
handle, since only file-mode services call the resolver). Beneath a class that is not ok,
up to two problem rows as columns — who, then what (and the fix when it
fits after the whole reason; the drill-down always has it): `merger      key file not found`, `implement/prelude
./hooks/claim-item missing`, `review      faber build` — then `+k more`
when the class has more; one row per class on a short pane. The summary
never scrolls: five classes and at most three rows each. The cursor can
rest on a class line; `enter` or right **drills in**: the pane shows the
crumb `PREFLIGHT > hooks` and every problem of that class with its fix
(`merger   not in the registry   faber add-key --role merger`), a cursor
and a window that scrolls as the runs table does; `esc` or left comes back
with the cursor on the class, `q` quits as on Home. On a pane under fifty
columns the problem rows drop their indent and the drill-down folds the fix
into the what column, so the reason stays on screen. Fifty healthy roles are one line; a
missing image is a row with `faber build`, and its drill-down row carries
the tag hash it was looked up under, so `MISSING` is checkable against
`docker image ls`; a role no template names is counted as unused in the
keys fact, not listed as a problem. The runs
pane is the `faber runs` table with wall and a `now` column (the live run's
breadcrumb), folding to id / state / now under a hundred columns; the
selection is the plate. A cell is whole or left out: a workflow's params
list the ones that fit whole and `+k`, a preflight fact that does not fit
is dropped (the drill-down has it whole), a problem's reason wraps under
itself, a `now` breadcrumb too long for its column is not drawn and its
`running` goes first. Under a hundred columns a run id shows its tail
(`4fc8c4f3`), in the table and in the selected run's block, as in the Run
header; that block's parts (id, workflow, state, started) are whole or
left out from the end, and so are the `now` line's. Live runs are pinned at the top
whatever their age, with a blank line under the block and the count in
the title (`LIVE 2`); the history beneath is newest first and scrolls so
the cursor stays visible while the live block never scrolls away. `/`
filters the table over id, name, workflow and state (`live`, `failed`,
`epic`), the title names the filter, and esc clears it before it quits. Below: `now` (the running step with
elapsed and p50), `last` (the newest settlement) — computed on refresh,
never while drawing; the `now` line's parts are fitted to the width when
drawn. A quiet live run gets no `next` line: the journal
cannot say what the scheduler waits on, so the view does not guess. Keys: `tab` (or
left/right) moves the focus between the runs and the workflows pane;
`j`/`k` move within it; enter opens the selected run, or — with the
workflows pane focused — the selected workflow's preview, or the
preflight class under the cursor; `r` prompts `run
<workflow> [k=v …]` and spawns the child; `p` pauses a live run (and
refuses, with a message, a run that is not live — no marker is written);
`R` spawns the resume (and refuses a live run, which holds its own lock);
`q` quits. The footer lists every key the screen answers to. Prune,
upgrade and key management stay CLI-only.

## Run

Header (id, state badge, workflow, name, params; started and wall on the
right), the **now/next strip** — the newest running step with elapsed and
median, `+n more running`; or `nothing running · failed at <crumb> · next:
resume`; or the last settlement — a rule, then the left view beside STEP
over OUTPUT, and the footer. Each header part needs a width, read from the
layout file: under a hundred columns the id shows its tail (`d0feb66b`, the
CLI still takes only the whole id or a name) and the params are left out,
and the strip says `slow` without `usually …`; a part that does not fit is
left out whole — the clock first, then the params from the end (`+k` when
that fits).

**Widths.** From 100 columns the Run screen has two panes, the left view
taking half on the flow and 42% on the tree and the timeline. From 80 it
shows one pane the whole width: the view, with the selected row's line
beneath it (name, status, duration, attempt, and `when …` when it fits
whole), and `tab` moves to STEP over OUTPUT and on, as it cycles the focus
— the pane with the focus is the one drawn, and its title names where `tab`
goes (`tab  STEP` on the list, `tab  OUTPUT` on STEP, `tab  FLOW`, `STEPS`
or `TIMELINE` on OUTPUT), when that fits beside the title whole. From 40 columns the flow's frames are drawn as their
left guides alone, two cells a level (`╭ ↺ cycles`, `│`, `╰ until …`), with
no right edges. Below 40×16 the screen is one line, `need 40x16, have
WxH`. Narrowing gives up, in order, the steering values (the tree's
notes), the durations, and only then the names' tails; the timeline's
legend gives up its parts from the end.

- **tree**: the report's reading order (`pipeline.RunReport.ReadingOrder`)
  folded exactly as the text report folds it, plus live states: plain steps;
  loops as `<status> <name> n of up to cap [exhausted] [-> body@i]`, the
  status `running` while an iteration under it runs in a live run and n
  the executed iterations; each
  executed iteration as `@i <status> <wall> <composition>` where the
  composition is the executed step kinds in order with multiplicity
  (`implement . review x2 . fix . merge`), expanded to its own rows when it
  failed, halted, holds a start with no result, or was opened with enter; an
  iteration the report does not count yet because its first box has
  started and not finished (the journal holds its start, no result) is
  drawn from the starts as `@i` with a row per started node — `running`
  while the run is live, else `absent` with "started, no result" — always
  expanded and never inside a range; a nested loop with only such an
  iteration draws its rows the same way; not
  reached and absent ranges as one row; generate nodes with their items and
  the items' own reading order — every item the source listed, its title
  in the note column, `running` while a box under it runs, a node in its
  first box drawn from its start (a loop node as its loop and started
  iteration). An iteration row is named `@i <id>` by the first `subject`
  event among its steps — its settled steps in reading order, then its
  started ones in the order they started; the
  subjects are read through a cache keyed by each events file's size and
  mtime, so a tick reads only what grew. The status column is the vocabulary of the
  report and the stream (ok, FAIL, HALT, not needed, not reached, absent,
  running); the selection is the plate; a note is whole or not drawn;
  the window scrolls to keep it visible.
- **flow**: the workflow as the author wrote it, vertical, showing its
  structure and its state — never a condition. Steps are lines in
  dependency order: the name, the status, the duration, `xN` when the step
  took more than one attempt, and the outputs some `when` or `until` reads
  (`verdict=approved`, `done=false`) — the values that steer the run, each
  whole or not drawn. The name and status columns are as wide as what the
  pane shows, the status column measured over every iteration so paging
  never moves it. A guard, a `depends_on` and a loop's exit are read in
  STEP. A sub-workflow is a group row naming its workflow with the body one
  level in, no frame, since it does not repeat. A loop is a frame:
  `╭─ ↺ name  x5 ──╮` opening it, its body inside, and a closing edge that
  says how the shown iteration ended — `until held: loop ended`, `until did
  not hold: next @4`, `until never held: exhausted`, `until not evaluated
  yet` (a loop still running), and nothing for a loop whose `until` reads no
  step — read
  from the iterations the journal holds and the loop's rollup (the journal
  records no evaluation of `until`, so a later iteration means it did not
  hold and an ok loop's last one means it did). A caption too long for its
  frame gives up its tail a part at a time (`@1 of 2, up to 5`, `@1 of 2`,
  `@1`) so the corner stays. A generate is a line with its name and state;
  on a run its instances sit side by side beneath it, indented inside the
  frames the generate is in and no deeper; an instance reads `running`
  while any of its nodes is in a box of a live run, as the tree and the
  instance list read it. No edges are drawn: faber workflows are sequences
  with guards and loops, and the only true fan-out is a generate. On a run
  each frame's body carries the journal's state for one iteration, the
  latest until another is picked: its opening edge reads `@3 of 8, up to
  45` (the shown iteration, how many have an executed or started node,
  the cap), `not run` when none has; the status column holds the state,
  `running` on the live step. The cursor rests on steps and generates;
  left and right page the nearest frame around the selected row (on
  `implement` in `cycles`, `cycles`; on `review` in `review-cycle`,
  `review-cycle` within the shown `cycles` iteration), the cursor staying
  on the same row of the structure and STEP reading it in the iteration
  now shown. That frame is drawn in the accent colour and the footer names
  it when it has more than one iteration; a row in no frame has no arrows.
  A frame whose body holds no step and no generate of its own, only
  frames, is paged from its opening edge: the cursor rests there, with the
  plate; no other edge is a stop. A nested frame pages within the outer
  frame's shown iteration, and paging the outer one returns the frames
  inside it to their latest. Paging turns follow off; `f` turns it on and
  returns every frame to its latest. `enter` on a generate replaces the
  rows with its instances, one per item (id, title, status, duration,
  `running` while any of its nodes is in a box; the titles one column,
  whole, or left out together), and `enter` on an
  instance with its workflow's flow carrying that instance's state, paged
  the same way; the FLOW title carries the path (`FLOW   epic > tasks >
  I-3 (task)`), `esc` and backspace go up a level with the cursor back
  where it was (left pages, so it does not go up here), the levels are
  re-derived from the run at every tick, opening one turns follow off and
  `f` returns to the top. The same rows draw the workflow preview with
  `x5` for the cap, p50 and p90 in place of the state, no closing verdict,
  and a cursor that skips every edge.
- **timeline**: one level at a time, drilled down by id prefix. At the
  top, one row per outermost iteration (`review-cycle@2`) or top-level
  step; a group's bar is the executed attempts' step initials (`X` for a
  failure) coloured by status, a step's a solid bar (the glyph set's bar), on an axis scaled to
  the level's own span and the width, the running step extended to now. A
  column keeps the first letter written into it, so a short step is never
  hidden by the long one after it at a coarse scale. Enter on a group (an
  iteration, a generate instance, a sub-workflow — anything with attempts
  under it, marked `>`) replaces the rows with that group's own, on its
  own axis, so a twenty-minute cycle fills the width and its steps are
  wide bars; nesting goes as deep as the ids do. The breadcrumb above the
  axis carries the full path (`cycles 21/45 > review-cycle 1/3`), and one
  dim line draws the parent's bar with this level's window marked, so the
  place in the whole run stays visible; an axis time that does not fit is
  not drawn. Right arrow drills in and left
  arrow goes one level up with the cursor back on the row entered (enter,
  esc and backspace are aliases of the two); esc at the top leaves the
  run. The timeline has its own cursor, the selected row is the selection
  bar, STEP and OUTPUT follow a selected step. `+`/`-` zoom the columns
  by powers of two within a level, the window centred on the selected row.
- **STEP**: in groups, each a table whose columns are its own. The head
  line — the step's name, status, duration (`slow` past the p90), attempt
  — and the crumb of where it sits; `since` or `reason`. *Why it ran*:
  `when` (its guard, leaf names), `after` (its `depends_on`), and on the
  flow the paged loop's `until`, each whole, with its outcome — `held`,
  `did not hold`, `not evaluated yet`, the loop's as on its closing edge —
  in one column past the longest condition, or every outcome under its
  condition when that does not fit. *What it gave*: every output on its
  own line, names aligned, a long value wrapped in its column — or, when
  that column is narrower than the layout file's `wrap_min`, every value
  wrapped under its name; the
  attempt's subject (`subject`, `title`, `summary` rows from its newest
  `subject` event, an empty field left out). Then the history (its parts
  whole or left out, `h to switch` first), then the hooks'
  own account of the step — `hook events` with the count, each event one
  line (continued on the next when the pane is too narrow, a name longer
  than the line split, never cut): its name, `from` the hook that wrote it, and its `result` field
  as a status word (`ok`, `FAIL` for `failed`, the value itself
  otherwise) in the status colour, folded over its other fields, which
  open one per line as key and value, keys aligned, a value never cut
  (a long one wraps under itself); names take the width of the longest;
  a `halt` event's name in the FAIL colour; every line the reader refused
  as `malformed   line N: …`. A step with more than one attempt groups
  its events under one line per attempt, newest first — `attempt 3   3
  events` and the attempt's outcome: the result record's status for the
  attempt it names, `FAIL` with the reason for an earlier one in the
  record's attempt history (entries with no attempt number — deferred,
  cached — are not attempts), `running` for the live attempt, `no result
  yet` otherwise; the title then reads `hook events   7 in 3 attempts`.
  The newest attempt starts open, earlier ones and every event folded;
  an event with no field but `result` has nothing to open. The block
  takes the room the error, handoff, re-enter command (`printed on q`)
  and halt leave (STEP grows to three quarters of the column when there
  are events and the screen is tall enough); when short it keeps its
  first lines — the newest attempt's — and its title says how many more
  lie below (`4 more below`), all of them reachable with STEP focused; no
  block when no hook wrote anything. On the flow, a loop's edge has its own
  STEP (the loop, its caption, `until` and its outcome, or `ends at its cap`
  for a loop with no `until` the run can check); a generate its source,
  workflow, bound and item count; an instance its workflow and its steps by
  state. A halt
  event's `next` sentence replaces `resume` on the now strip's
  `failed at … next:`. **OUTPUT**: the newest attempt's `output.log` tail,
  terminal-sanitized, as the events are; `c` switches it to the attempt's
  briefing — the `CONTEXT.md` its agent was given, as the box sent it
  when the bundle loaded — read from its top, the title naming the file
  (`OUTPUT   attempt 1   CONTEXT.md   c for output.log`), `no briefing
  captured` when there is none; `c` again returns to the log, and the
  choice holds across selections. **Both scroll**: `tab` cycles the
  Run screen's focus from the list to STEP to OUTPUT and back (left and
  right keep their meaning on the list, so they do not switch panes here);
  the focused pane's title is drawn behind the pointer in the accent colour (`▸ STEP`), `j`/`k` and the page keys
  move it a row or ten — STEP by a line cursor the window keeps in view,
  `enter` opening or closing the attempt or event under it — and its
  title says how much lies above (`STEP   3 above`, `OUTPUT   attempt 1
  output.log   40 above`). The offsets
  reset when the selected step changes or another run opens; `esc` or left
  returns the focus to the list, and `q` leaves the run from any pane with
  the same re-enter command the list prints.

One key vocabulary on every screen: `j`/`k`, arrows and page keys move
the list that has the cursor; `tab` and left/right move between panes
where a screen has two (Home: left is the project, right the runs; the
preview: left the flow, right the details; on the Run screen `tab` alone
cycles the list, STEP and OUTPUT, since left and right belong to the
list there); right or enter goes into the
thing under the cursor (opens an iteration, drills into a timeline group,
opens a block) and left comes out of it (closes the iteration, even from
inside it, with the cursor back on its row; a level up); esc backs out
one step if there is one (a timeline level, the details pane, a prompt)
and otherwise leaves the screen, which `q` always does; `r`, `p`, `R`
run, pause and resume the run under the cursor on Home or the run on
screen. The footer lists every key the screen answers to, and folds onto
a second row on a narrow terminal rather than dropping one; when two rows
cannot hold it, the footer is `? keys   q back` (`q` with the screen's own
word: `quit` on Home), and `?` shows every key, in as many columns as the
rows need and holding the keys while it is open (only `?` and `esc` close
it; it closes too when the footer can list every key again),
the screen answers to over the screen until `?` or `esc`. On the Run
screen: `j`/`k` and arrows move (and turn follow off), page keys jump ten,
`n` the next FAIL/HALT/WAIT — each on the cursor of the view shown — `/` a filter over id, name and status, `f`
toggles follow (selection on the newest running step, else the first
problem — one step, the one the now strip names, mapped into whichever
view is shown; on the timeline the level follows too, down the chain of
groups to the step's own row, and leaving a level or entering a group
turns follow off), `enter` opens or closes an iteration (on the timeline: `enter`/right drills into a group, left/`esc` comes up; on the flow, left and right page the loop around the selected row, `enter` opens a generate to its instances and an instance to its flow, `esc` comes up), `h` switches the history scope, `c` switches OUTPUT between the log and the briefing (from the list or the focused pane), `t`/`w`/`l` switch tree, workflow, timeline,
`q` returns to Home — and, with a failed step selected, remembers its
re-enter command (or the run's resume command) to print on stdout when the
view exits. The footer is per view and lists every key the view answers
to: a key it does not name does not exist.

## Workflow preview

Enter on a workflow opens the Run screen's views over the IR alone: an
empty replay reported through the same reporter, so the tree and the flow
show the flow before any run exists — loops as frames with their cap and
exit, their body listed once (nested loops framed the same way, in
dependency order), generate nodes, sub-workflows — with no status column,
since nothing has state. STRUCTURE lists loop shapes once (`cycles >
review-cycle, up to 5`), never the unrolled iterations. The right pane
is **blocks that start folded**, each one summary line whose parts are
whole — counts give way before the verdict after them, so `NEEDS … 9
MISSING` keeps its `9 MISSING` — so the screen holds the minimum and opens
on request. Under a hundred columns, as on the Run screen, the screen
draws one pane the whole width: the flow or the tree (`tab  DETAILS`), or
the blocks under a `DETAILS` title (`tab  FLOW` or `tab  STEPS`), `tab`
moving between them as it moves the cursor today; the flow's frames are
left guides under eighty, and below 40×16 the screen asks for room: `PARAMS   2 params`, `STRUCTURE
1 loop`, `NEEDS   4 images   3 roles   4 templates   1 service   ok` — Home's
checklist narrowed to this workflow's templates (images, keys, hooks,
credentials; the config line has no per-workflow meaning), the same
state and fact columns and up to two problem rows per class (so `task`
lists `implement` and `epic` lists `implement-next`, while Home lists the
union); the full list is Home's drill-down — and
`STEP`, open by default, with the selected step's schema
facts: template, identity with its state, lane, guard (leaf names), retry,
on_failure, then sub-blocks `hooks   2 of 4 set   ok` (all four hooks
listed when open, `none` where unset, each path's state), `inputs/outputs`
(bindings as the YAML wrote them, outputs with their type), the agent
line (skill, model, effort, tools), and `history` (p50 in the summary,
the distribution when open, always all runs of this workflow). Inside a block
the columns are the block's own and every fact is whole or left out; a
guard wraps rather than being cut. Nothing
opaque — env, volumes, packages — is shown. A block with a MISSING opens
itself once; after that the user's fold wins. `tab` moves the cursor to
the pane, where `j`/`k` walk the block heads (marked `>` closed, `v`
open), `enter` opens or closes, and `tab` returns to the flow; the footer
names the keys of whichever side has the cursor. `t`/`w` switch tree and
workflow, enter on the flow opens a generate (below), `r` starts this
workflow through the same prompt as Home, `q` returns.

A generate opens to its workflow: enter on a generate row of the flow
replaces the rows with the target workflow's own flow, drawn as that
workflow's preview, and the FLOW title carries the path
(`FLOW   epic > tasks (task)`, the STEPS title too, the path cut from its
start when long); a generate inside it opens the same way. Left, `esc`
and backspace go one level up with the cursor back on the generate row,
and `esc` leaves the screen only from the top. The
right pane reads the workflow on screen (its params, structure, needs and
steps); the header and `r` keep the workflow the screen was opened on.

## Liveness

A one-hertz tick reloads the store and redraws; so does every keystroke. A
journal is replayed only when its size or mtime moved; the history is
recomputed only when some journal was; the project reloads when the
config's mtime moved, and the images are re-probed on a slow cadence. A
run started by another process is watched the same way, the run lock being
what makes it LIVE. A store that cannot be listed shows its error on the
status row over the last good table. Ctrl-C and Ctrl-D arrive as bytes in
raw mode and quit like `q`; SIGTERM and SIGHUP cancel the loop's context,
so the terminal is restored on every exit path. A run whose config no
longer loads still renders from its journal, with the reason on the strip
and an empty flow. The bell rings once per newly seen FAIL or HALT step and
once when the watched run pauses — one byte the terminal turns into a
notification, so the operator can leave the window.

## Actions are detached children

`r` and `R` spawn `faber run <wf> --param k=v … --config <path> --progress
json` / `faber resume <id> --progress json` in their own session with
stdout and stderr appended to `<state>/logs/<sub>-<timestamp>-<pid>.log`
(nanosecond timestamp, so two spawns never share a file); the
view reports the exact command and the log path and sees the run through
the journal within a tick. Closing the view never stops a run.

Requirements implemented: Journal-fed live view, Four screens, Honest
actions.
