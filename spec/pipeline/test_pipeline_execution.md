# Test section: Pipeline execution tests

Integration scenarios spanning Scheduler, ConditionEvaluator, GenerateExpander,
and RunReporter — the module-level behaviors of executing an IR to a report.
(Unit tests live beside the code.) Everything below the scheduler is faked at
its typed seam: a scripted StepRunner returning canned result records per node
ID (with optional latency), an in-memory journal, a scripted meter, and an
injected clock for defer wakes; a generate's items are the scripted output of
its source step, returned by the same StepRunner. No
docker anywhere in this section.

## Fixtures

- `testdata/reference_task.ir.json`, `testdata/reference_epic.ir.json` — the
  config module's golden IR files, consumed as-is (the executor's input
  contract is those bytes).
- Small hand-written IRs: a diamond (a -> b,c -> d), two independent chains,
  a wide fan-out (12 parallel nodes).
- Scripted source-step outputs (the `items` field of the reference epic's
  `members` step): three items with `I-3.deps = [I-1, I-2]`, empty set, a
  value without `items`, duplicate ids, in-set dep cycle, over the ceiling.

## Scenarios

1. **Diamond order and parallelism.** On the diamond with latency-scripted
   steps: b and c run concurrently (overlapping intervals observed), d starts
   only after both; with `--max-parallel 1` they serialize in node-ID order.
2. **Deterministic tie-break.** The 12-way fan-out dispatched with
   `--max-parallel 1` yields the identical dispatch sequence across 50 runs.
3. **Task loop settles on iteration 2.** Reference task IR; scripted verdicts
   `changes`, then `approved`: fix@1 runs, gate `!(until@1)` is true for
   iteration 2, review@2 approves, iteration 3 settles `skipped-condition`
   via the skipped-dep short-circuit, the review selector adopts review@2's
   payload, merge runs. Terminal map matches the expected states exactly.
4. **Loop exhaustion.** Three `changes` verdicts (each status ok — unfavorable
   is not failure): the review selector settles failed (loop-exhausted), merge
   settles `skipped-dependency` naming the selector, and the report's failure
   block says which bound was exhausted.
5. **Failure propagation spares independent branches.** Two independent
   chains, first node of chain A scripted to fail after `retry: 2`: all of
   chain A settles `skipped-dependency` with the root ancestor recorded on
   every record; chain B settles fully ok; run exit is nonzero.
6. **Defer and re-admission.** Meter scripted to `defer(until)` a node twice,
   then admit; separately a step failure carrying a rate-limit reset:
   both re-enter at the injected clock's wake, consume no retry attempt, and
   the report line shows the defer count and total wait.
7. **Epic fan-out respects item deps.** Reference epic IR + the members step
   scripted to output the three items: instances `epic/tasks[I-1]` and `[I-2]` run concurrently,
   `[I-3]`'s sources become ready only after both instances' sinks settle;
   each instance's merge runs under its own subgraph; the generate node's
   payload records `{count: 3}`.
8. **Fan-out cascade.** Same, with `[I-1]`'s implement scripted to fail:
   all of `[I-1]` and all of `[I-3]` (dep edge) settle `skipped-dependency`,
   `[I-2]` completes ok, and the rollup reads `3 items: 1 ok, 2 failed/skipped`
   with `[I-1]` as the named root cause.
9. **Resume from journal.** Run scenario 3 killing the scheduler (context
   cancel) after implement settles; re-run with the same journal: implement is
   a cached hit (StepRunner never invoked for it), execution restarts at
   review@1, and the final report marks implement `cached`. With `--fresh`
   every node re-runs.
10. **Report golden files.** The settled runs of scenarios 3, 4, and 8 render
    text and `--json` reports matching golden files byte-for-byte; the JSON
    report of a run reconstructed from the journal alone (fresh reporter, no
    scheduler state) is identical to the one produced at settle time.
11. **Halt stops the chain, not the run.** Diamond with b scripted `halted`
    (reason `needs-triage`): d settles `skipped-halt` naming b, c completes
    ok, the run's error is the typed halt error (exit 3, not the failure
    error), the run-end record counts one halted step, and the report shows
    a halt block with b's reason plus `halted`/`skipped-halt` totals. With
    another node also scripted to fail, the run error is the failure error
    (exit 1) — failures outrank halts — while the halt block still renders.
    On resume with the identical config, b re-runs (a halted record is not a
    reuse hit); scripted ok, the whole graph settles and exits 0.
12. **No run-time staging of image content.** A named-form template, an
    inline-form template and a template with hooks all yield ContainerSpecs with no
    `/faber/skills`, `/faber/hooks` or `/faber/bin` mount and no entry-binary
    field: those are image content. The attempt's mounts are the workspace
    volume and the tmpfs writables (`/faber/result` among them) only — no
    host bind.

13. **Pause drains and resumes.** A three-step chain with the pause probe
    scripted to turn true after the first settlement: step one's record is
    journaled ok, steps two and three are never dispatched (StepRunner never
    invoked), the run-end record says `paused`, the run's error is the typed
    pause error (exit 4), and the report carries the paused footer with the
    resume command while the undispatched steps read `absent`. Resuming with
    a fresh executor over the same journal: step one is a cached hit, the
    rest run, the fresh run-end says `settled`, exit 0.
14. **Pause lets parallel flights settle.** Two independent chains with the
    probe true while both heads are in flight: both heads settle and journal
    normally, no second node of either chain dispatches, the run ends
    `paused`. With one head scripted to fail, the run error is the failure
    error (exit 1) — failure outranks pause — while the run-end still says
    `paused` and the failed step keeps its own record.
15. **Pause after completion is not a pause.** The probe turning true when
    every node has already settled changes nothing: run-end `settled`,
    exit 0 — the run-end status is paused only when the drain ended the run.
16. **Session capture gates on both toggles.** With sessions on and a
    template profile naming a `session_dir`: the attempt's run spec carries
    `FABER_SESSIONS_DIR` = `$HOME/<session_dir>` and no bind for it, the
    host dir `<attempt>/sessions` exists (empty) before the container runs,
    the fake container's `sessions/a.jsonl` frame lands there with its mtime,
    and a second attempt gets a fresh empty dir while the first
    attempt's survives. A re-run at the SAME attempt number (the resume-reuse
    case — resumed runs restart attempt numbering) preserves the prior
    execution's non-empty transcript at the `<attemptDir>.sessions.<k>`
    sibling before the scrub and starts fresh. Sessions off, OR a profile
    without `session_dir`, OR
    no profile at all: no variable — run specs byte-identical to
    before the feature, and a `sessions/` frame from the fake is still
    written (the demuxer does not gate on the toggle; the box does). The run-spec assembler refuses `Sessions`
    against a template whose profile names no `session_dir` (the pair-set
    guard, exercised directly).
17. **Session-resuming re-entry.** With a saved non-empty
    `attempt-<final>/sessions` and a profile `resume_argv`: the interactive
    session's entry is the profile argv, its env pins `HOME` to the box home,
    its user is the spec's run uid:gid, the spec's entry is `faber-box hold`,
    its mounts carry a `/faber/handoff` tmpfs and no host bind, and the
    input stream parses (with the contract reader) to the handoff files as
    `handoff/<rel>` followed by the saved session as `sessions/<rel>` with
    the archived mtimes and the `latest` symlink as a `link` — the archived
    attempt bytes are untouched afterwards. Fallbacks each yield the bare
    shell with the handoff stream only: `--shell` despite a saved session, a
    missing/empty saved dir, a profile without `resume_argv`.

18. **Progress stream order.** The diamond under `--max-parallel 1` with a
    recording sink yields exactly `run-started (run id, workflow), started a,
    settled a, started b, settled b, started c, settled c, started d,
    settled d, run-ended` (run id, settled, 0 failed); the settled event carries the record's span and the ok state;
    the journal replays four `start` records, attempt 1 each, in dispatch
    order.
19. **Defer in the stream.** The rate-limit-then-ok script yields
    `started, deferred (until = reset), started, settled, run-ended`, both
    starts at attempt 1 (a defer consumes no attempt), two start records.
20. **Failure and skip reasons in the stream.** A failed `a` settles with its
    box reason; its dependent `b` settles `skipped-dependency` with `a` as the
    reason field.
21. **Text sink rendering.** A scripted epic-shaped stream (one cycle:
    implement, one review, convergence, a deferred then failed merge, two
    later cycles not reached) renders exactly: breadcrumbs with iteration
    and cap, `not needed` for the guard inside the live iteration, one
    `settled after 1 of 5` line and nothing for the unused cap, `WAIT` with
    the until time, and at run end one `not reached` range per loop
    (`land @2`, `cycles @2..@3`) naming the ancestor; a control byte in a
    box-authored reason renders as U+FFFD. With colour on, only the status
    word is wrapped, in a palette slot, and the rest of the line is
    byte-identical. The JSON sink writes one object per event carrying the
    run-started caps and the run-ended counts.
22. **Output log per attempt.** The run-prep seam sets `ContainerSpec.Output`;
    after `RunAttempt`, `<attempt>/output.log` holds exactly the bytes the
    fake container wrote to it, plus the foreign bytes it wrote to stdout
    outside any frame.
22b. **The demuxer.** The fake container writes frames to `ContainerSpec.Stdout`:
    two `event` lines, `result/output.json`, `result/hooks/events.jsonl`,
    `result/result.json`, `end`. After `RunAttempt` the host's
    `result/hooks/events.jsonl` holds the two lines (appended as they
    arrived, then replaced by the whole file), `result.json` is the record
    the adapter returned, and the file mtimes are the frames'. A frame named
    `../x`, `/etc/x` or `other/x` is refused: nothing is written for it, the
    attempt's record is `box-vanished` naming the violation when it came
    before `result.json`. A `result/result.json` frame whose declared length
    exceeds the bytes the fake wrote (a truncated stream) leaves no
    `result.json` and the record is `box-vanished`. A stream over
    `MaxAttemptStreamBytes` (the bound lowered for the test) is `box-vanished`
    naming the bound; a well-formed stream after a violation is discarded.
    A `link` frame under `result/` is refused as such (no link is written,
    the attempt is `box-vanished` naming it); a `link` named
    `sessions/evil` with an outside target followed by
    `sessions/evil/pwned`: nothing lands outside the attempt directory and
    the attempt is `box-vanished` naming the frame. With `result.json` shipped and no `end`,
    the record stands and a warning is logged.

23. **Loop-aware goldens.** The task-loop, exhaustion, and fan-out-cascade
    reports render in dependency order with loops folded (`review-cycle  2
    of up to 3  -> review@2`, `FAIL  review-cycle  3 of up to 3  exhausted`
    with `not reached  merge  after review-cycle`, idle instance loops as
    one line), the footer in ran / not run groups, and the JSON unchanged in
    `steps` plus an additive `loops`; golden files pin both forms.

24. **Generate bound.** Four independent items under `max_parallel: 2`
    with latency: at most two implement boxes overlap at any instant while
    the run-wide bound is unlimited, and a `step-waiting` names the generate
    pool.
25. **Lane serializes.** Three templates naming `lane: landing` under
    `lanes: {landing: 1}` plus one lane-less node: the lane boxes never
    overlap and launch in id order, the lane-less box overlaps the first,
    and exactly two `step-waiting` events name `lane landing 1 of 1`.
26. **Lane released on defer.** A rate-limit defer of the lane holder lets
    the next lane box in; the deferred box re-takes the lane and settles ok
    on re-dispatch (two attempts, one).
27. **Waiting on the stream.** Under `--max-parallel 1` the diamond's `c`
    emits one `step-waiting` with `slot 1 of 1` between `b`'s start and its
    own; the text sink renders a waiting event as `ready  <crumb>  waiting
    for <reason>`.

28. **Source not ok skips the fan-out.** A generate's source step scripted
    to fail, or skipped by its own condition: the generate settles
    `skipped-dependency` naming the source, no instance node exists, and no
    instance box ran. A source that settles ok without the field the edge
    reads fails the generate (`expansion`) before anything is launched.
29. **Resume re-derives the items.** A run whose members step emitted `I-1`
    (completed) and `I-2` (failed), resumed with the members step now
    emitting only `I-2`: the members step runs again (its journaled `ok`
    record is not adopted), `[I-2]` re-runs, nothing is instantiated for
    `I-1`, and no box ran for it.
30. **Step values reach every instance.** A generate whose `with:` binds a
    target param from `${steps.<id>.<field>}`: every instance's agents see
    the upstream step's settled value in that param.
31. **Items come from the source, with their titles.** The epic run with
    its members step listing `I-1` titled with a terminal escape, `I-2`
    with a numeric title and `I-3` with an empty one, its journal stripped
    of `I-3`'s records: the rollup lists three items, `I-1` carrying its
    title (the text line showing it with the escape replaced), the others
    none, `I-3` `absent` with no steps, the summary `3 items: 2 ok, 1 not
    reached`. With the generate's own record turned into a
    `skipped-condition` and no instance records, the rollup lists no
    item.

## Edge cases

- Empty item set: generate node settles ok, zero instances, dependents
  proceed, report shows the fan-out summary `0 items`; exit 0.
- A source value without `items`, duplicate ids, missing `${item.field}`, an
  in-set dep cycle, and an expansion over the node ceiling: each fails the
  generate node with the contract error naming the violation; no instance
  node was ever created and no box ran.
- Deps pointing outside the item set are ignored: no edge, no error.
- Meter `reject` settles the node failed with the budget error; propagation
  is indistinguishable from any other failure.
- Condition evaluation error against a well-typed activation (scripted
  hostile payload) fails the node — never silently false.
- A journal that refuses appends aborts the run process-level; the partial
  journal still renders a report with `absent` lines for undispatched nodes.
