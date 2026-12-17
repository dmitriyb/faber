# Test section: TUI tests

Unit tests over a seeded store and the reference config; no terminal, no
docker. The screens are rendered into frames and compared colour-stripped.

## Fixtures

- A temp store with two `task` runs against `config/testdata/reference.yaml`:
  one failed (implement ok; review-cycle@1 review changes → fix pushed;
  @2 review failed with a handoff; the rest not reached; run-end settled,
  1 failed) with an `output.log` for the failed review; one live (implement
  ok, review@1 started four minutes ago, the run lock held by the test).
- A fixed clock.
- Goldens under `testdata/`: `home`, `run-tree`, `run-flow`,
  `run-timeline`, `run-live` at 221×51 and 80×24, and `workflow-flow`,
  `workflow-tree` at 221×51 (`UPDATE_GOLDEN=1` regenerates). The four design mock-ups the screens were settled against
  live in the proposal's history; the goldens are the renderer's own.

## Scenarios

1. **Golden screens.** Home and the three Run views on the failed run, and
   the tree on the live run, at both sizes, match their goldens; with
   follow on, every view of the failed run rests on the failed review (the
   timeline inside `review-cycle@2`), and the live tree draws `@1 |
   running` with its running review selected.
2. **Live derivation.** The live run lists first as LIVE, the failed one as
   FAILED; the live run's running step is review-cycle@1/review; the now
   strip reads `review-cycle 1/3 > review   running  4m00s   usually 4m00s`;
   releasing the lock drops LIVE on the next refresh.
3. **Tree folding and keys.** Rows read `implement | ok`, `review-cycle |
   FAIL | 2 of up to 3`, `@1 | ok | review . fix`, `@2 I-1 | FAIL` expanded with
   `review | FAIL | agent-failed` and `fix | not reached | after review`,
   `@3 | not reached`, `merge | not reached`; `n` selects the failed review;
   enter on iteration 1 adds its two rows; `/fix` leaves only fix rows; `q`
   returns home.
4. **Honest actions.** Quitting the run with the failed review selected
   sets the quit command to `faber resume <id> --interactive
   task/review-cycle@2/review`; `p` on the settled run reports "not live"
   and writes no marker.
5. **Colour is additive.** The colour-stripped coloured frame equals the
   plain render; `FAIL`, `STEPS`, and identifiers carry their slots; no
   256-colour sequence appears.
6. **Key decoder.** `j`, CSI up, CR, CSI 6~, a lone ESC, `q` decode to
   `j up enter pgdn esc q` — the key after a lone escape is not eaten.
7. **Flow rows.** On the failed run the flow reads `implement ok`, the
   `review-cycle` frame at `2 of up to 3` with `until review.verdict ==
   "approved"`, inside it `review FAIL` and `fix` with `if review.verdict
   == "changes"` not reached, the closing edge, then `merge` with its
   guard; `j` from the top lands on `review` (frame edges are skipped) and
   STEP follows the flow cursor.

8. **Workflow preview.** Tab moves the Home focus to the workflows pane
   (and the runs pane keeps only a dim marker, so one row is highlighted);
   enter on `task` opens the preview; its flow and tree frames at 221×51
   match their goldens; rows carry `review-cycle||up to 3 iterations` with the
   body steps once and no status words; `j` moves the flow cursor; `q`
   returns home.
9. **Missing image names its tag.** With a probe that reports every image
   absent under `…:20be39bb9bb7`, Home prints `images   4   4 MISSING`
   and a row per image, `merge   faber build   20be39bb9bb7`.

10. **Timeline cursor, letters, zoom, drill-down.** Rows are `implement`,
    `review-cycle@1`, `review-cycle@2` under `whole run`; `j` twice
    selects iteration 2 and marks its row; enter drills in: `review` is
    the only row, the breadcrumb reads `review-cycle 2/3`, the parent bar
    says `in task`, STEP reads `review-cycle 2/3 > review`, the footer
    names `-> in   <- up`; left comes back up with the
    cursor on iteration 2, right drills in again, esc comes up, and esc
    at the top leaves the run; at a 12-column scale the
    3-minute implement keeps its letter beside the review that follows;
    `+` and `-` zoom in and out and the legend says `zoom x2`.
11. **History as a distribution, in a named scope.** The store's `task`
    `review` attempts give n=1 (the failed one is not history), p50 = p90
    = p99 = 4m; a run's STEP shows `history   1 attempt   all runs of
    task   h to switch` with the three rows; on `implement`, which ran ok
    in both runs, `h` switches to `1 attempt   this run` and back, the
    cursor untouched; the preview rows carry `p50 … p90 …`.

12. **Spawn is a faber child.** With `Options.Executable` pointing at a
    script, `r` runs `faber run task --param repo=x --config <abs>
    --progress json` detached; the script sees exactly those arguments and
    its output lands in the log the status line names.
13. **Resume refused on a live run.** `R` on the LIVE row sets a status
    naming the run and spawns nothing.
14. **Quit keys and tiny screens.** Bytes 0x03 and 0x04 end the view like
    `q`; every view renders at 80×9, 40×12 and 221×51 with exactly that
    many rows; an empty store renders Home with `no runs in the store yet`
    and at 80×9.
15. **A run without its config.** A third run whose header names a config
    that is gone opens with `Err` set and no IR: the tree still lists its
    steps, the strip carries `config: …`, and the flow says `nothing to
    show`.
16. **Replay cache by stat.** A quiet tick leaves the cache version
    unchanged; appending a record to a journal bumps it, the history
    follows, and the new step's attempt appears in it.

17. **Timeline drills down.** Forty-five iterations each holding a
    nested `review-cycle`: enter on `cycles@21` shows `implement
    review-cycle@1 merge` on its own axis, enter on the nested iteration
    shows `review fix` with the path `cycles 21/45 > review-cycle 1/3`
    and the parent bar `in cycles@21`, a 24-row pane does not overflow,
    and backspace twice returns to the top with the cursor on row 21.

18. **Preflight.** Against the reference config, whose hooks and keys are
    not beside it, Home reads the checklist: `keys          MISSING
    3 of 3 roles` with `implementer   key file not found` and `merger` as
    its two rows and `+1 more`, `hooks         MISSING       5 slots in 3
    templates` with `fix/context   ./hooks/fetch-change missing` first,
    `credentials   MISSING       resolver missing, 1 service` with
    `resolver   ./hooks/get-token missing` beneath it. A copy with
    the files present, run from its own directory, two roles by registry
    (a fake key probe knows one) and one declared role no template uses,
    reads `keys          MISSING       1 of 4 roles, 1 unused` with
    `merger        not in the registry   faber add-key --role merger`,
    `hooks         ok            4 templates`, `credentials   ok
    resolver ./hooks/get-token, 1 service`. Enter on the `keys` line
    drills in: the crumb `PREFLIGHT > keys`, every role with its state and
    fix, `j` moves, `esc` comes back with the cursor on `keys`.
19. **Preview folds.** The task preview opens with `> PARAMS   2 params`,
    `> STRUCTURE   1 loop`, NEEDS opened by its own MISSING count showing
    the checklist narrowed to the task (`images   not checked   4 of 4`,
    `keys     MISSING   3 of 3 roles` with two rows), STEP open on
    `implement` with `v hooks   3 of 4 set   3 MISSING` listing all four
    (`postlude   none`), `> inputs/outputs   2 inputs   2 outputs`,
    `> history   2 attempts   p50 3m00s`; PARAMS' rows are not on screen.
    `tab` focuses the pane and the footer says `tab back to the flow`;
    enter opens PARAMS; `j` twice and enter fold NEEDS despite its problem;
    `tab` returns the cursor to the flow, where `j` moves again.

20. **One key vocabulary.** Left on Home focuses the project pane and
    right the runs; page keys clamp. On the preview, right focuses the
    details pane, esc returns to the flow before it leaves the preview,
    left returns too. On the tree, right opens an iteration and left
    closes it from inside, cursor on its row. `p` on the open settled run
    says `not live`, `R` on the open live run says `is live`. At 80
    columns the tree footer folds to two rows and still ends in `q back`.

21. **Runs table.** Thirty settled runs newer than the live one: the live
    run is first, a blank line under it, the newest settled run right
    after; the title reads `LIVE 1`; four page-downs clamp on the last row
    and it is on screen with the live block still at the top; `/failed`
    leaves the failed run alone and the title names the filter; esc clears
    the filter, a second esc quits.

22. **NEEDS lists the workflow's images.** With a probe that reports every
    image absent, the task preview's NEEDS reads `images   MISSING   4 of 4
    faber build` with `implement   faber build   20be39bb9bb7` and
    `review` beneath it; the epic preview lists its own templates' images.

23. **STEP shows the hooks' events.** The failed review's attempt carries
    an events file with a subject, a verified push, a failed checks read
    and one line that is not JSON: STEP reads `subject   I-1`, `title
    graph: node editing`, `summary   modified by …`, then `hooks   attempt
    1   3 events   1 malformed line`, `fetch-change   push_verify
    ref=work/x result=ok`, `checks_read   attempts=3  pr=17  result=failed`
    and `malformed  line 4: not a JSON object`; the now strip reads `next:
    resume`. A `halt` event appended with a `next` sentence puts that
    sentence after `next:`. The live run's implement, which no hook wrote
    about, has no hooks block.
24. **Preflight states.** With a probe that answers every tag with
    `ErrImageInputs: hooks.prelude not found`, Home's images line reads
    `not checked   4 of 4, a hook is missing or broken` and no FAIL appears; with a
    probe whose tags fail for another reason (`no faber-box binary to
    bake`) it reads `FAIL   4 of 4` with the reason on the rows, the
    template prefix dropped.
25. **STEP and OUTPUT scroll.** On the failed run with the failed review
    selected, `tab` focuses STEP (its title in reverse), `j` three times
    drops three rows from its top and the title reads `3 above`; `tab`
    again focuses OUTPUT, `k` walks back from the tail and the title says
    how many lines lie above; `esc` returns the focus to the list; moving
    the list's cursor resets both offsets; at 24 rows the footer still
    ends in `q back`.

26. **Home's selection never repeats a line.** Against a config whose
    `cycles` loop holds a nested `review_cycle` loop: a finished ok run
    shows one `last` line under SELECTED; a live run shows the `now` line
    of its running review, then `last`; a failed run shows `now … failed
    at …`, then `last`.
27. **A started iteration is drawn, not folded into a range.** Cycles 1
    and 2 settled and cycle 3's `implement` started with no result: live,
    the tree reads `cycles | running | 2 of up to 4`, `@3 | running` with
    `implement | running` beneath, `@4`
    alone in the absent range, and follow selects the implement; not live,
    `@3 | absent` with `implement | absent | started, no result …`. With
    cycle 3's implement settled and its nested review started (and again
    with only the nested start), the nested loop reads `review_cycle |
    running | 0 of up to 3`, `@1 | running`, `review | running`, `@2..@3 |
    absent`, and follow selects the review. With cycle 3's implement settled
    and its merge started: live, `cycles | running | 3 of up to 4`, `@3 |
    running`, `merge | running`; not live, `cycles | ok`, `@3 | ok` expanded
    with `merge | absent | started, no result …`, and no row reads
    `running`. A loop body whose first step is a sub-workflow, cycle 1
    settled and cycle 2's `sub/a` started: `@2 | running` with `sub/a |
    running` beneath, and follow selects it. A dead run whose `x`, before
    the loop, failed while `cycles@1/a` was in flight (`b` skipped after
    `x`): `cycles | absent | 0 of up to 3`, as the same loop reads without
    the start, over `@1 | absent` and `a | absent | started, no result`.
28. **One follow target across the views.** Cycle 2 with its review loop
    in round 2, the review started: the flow's nested frame reads `2 of up
    to 3` with id `epic/cycles@2/review_cycle` and its review row runs
    under the flow cursor; the timeline's level is `cycles@2/` then
    `review_cycle@2/` with the review selected; tree, flow and timeline
    select `epic/cycles@2/review_cycle@2/review`, the step the now line
    names. Leaving the level turns follow off; drilled into round 1, a
    refresh leaves the level there; `f` turns follow on and jumps back. A
    target that drew no bar leaves the cursor on the deepest group holding
    it; a target no group holds moves neither the level nor the cursor.
29. **Follow is the newest running step, else the first problem.** Two
    steps started in cycle 2, review after merge (so the newer one is not
    the tree's first running row): tree, flow and timeline select the
    review and the now line names it. A dead run whose review
    failed and whose merge started with no result: every view selects the
    failed review and the now line reads `failed at … review`, still so
    with the tree filtered to `implement`.
30. **A generate's items, named.** A live epic run, journaled as the
    scheduler would (the generate's own ok record included), whose members
    step listed `I-1` (`graph: node editing`), `I-2` (`cli: flags`) and
    `I-3`: `I-1` settled its first review cycle and its second review is
    in its box; `I-2`'s first review settled and its fix is in its box;
    `I-3` has not started; the two running steps carry subject events, the
    fix's with escapes in its id and title. Rows read `[I-1] | running |
    graph: node editing`, `[I-2] | running | cli: flags`, `[I-3] |
    absent`, `@1 | ok | review . fix` folded with neither of its steps
    drawn beside it, `@2 T-1 | running`, `@1 T-?[31m2 | running` with
    `fix | running` beneath it; no step is drawn twice; with the fix
    selected STEP reads `subject   T-?[31m2` and `title     cli ?[2J
    flags` and the frame holds no escape byte. A subject written to an
    attempt's events file after the view first read it, and a newer one
    after that, each show on the next read.
31. **OUTPUT shows the briefing.** On the failed review, `c` shows
    `OUTPUT   attempt 1   CONTEXT.md   c for output.log` with the
    briefing's first line and not the log; with OUTPUT focused `j` moves
    one line down from the top; `c` there returns to the log with the
    offset reset; a step without a briefing reads `no briefing captured`.

## Edge cases

- Follow names one step: the newest running step, else the first problem
  in the tree's reading order. Each view maps that id onto its own rows;
  a view with no row for it (a filtered tree, a generate instance in the
  flow) leaves its cursor where it was.

- Hooks are four fixed slots per template; the `hooks` class lists only
  a template's slot whose script is missing or broken, never the slots
  that are fine.
- A missing hook is one problem, not two: the hooks class names the slot
  and path, and the images line reads `not checked` with `a hook is
  missing` as its fact, never a second `FAIL` repeating the path; a tag
  failure of another kind (no faber-box to bake) is `FAIL` with its reason
  minus the template prefix.
- The checklist never scrolls: five classes, at most two problem rows
  each (one under 30 rows) and a `+k more`; everything beyond is the
  drill-down, which windows around its cursor like the runs table.
- Paths: a root config's hook, key and resolver paths are CWD-relative,
  so the preflight checks them against the working directory the view
  (and a run it spawns) has; an included file's are declarer-absolute and
  are shown relative to the config.
- Narrow terminals: the runs table folds its columns, the header is cut
  before the right-hand facts, and the footer drops the CLI equivalent
  rather than overflowing.
- A config that no longer loads: scenario 15.
- Output tails: controls and non-ASCII render as `?`; a zero-height pane
  reads nothing.
