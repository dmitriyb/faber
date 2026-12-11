# RecoveryModes — resume, fresh, interactive

## What it is

The three ways to re-enter a run that stopped — whether it failed, was killed,
or exhausted a budget. All three are entry points over the same two artifacts:
the run's journal and the deterministically re-derived IR. Nothing about a
stopped run is special state; recovery is just a different seeding of the
scheduler.

## resume

The default re-entry (`faber resume <run>`). Exclusivity comes first: resume
acquires the run's advisory lock (`run.lock`, see the Journal's same-run
exclusivity) before reading anything, and refuses loudly when another process
holds it — a live run cannot be resumed into, so there is never a second
journal appender and never a torn-tail repair against a live writer. Then the
journal header is checked, guards in fixed order, every refusal fail-closed
with `--fresh` as the escape:

1. **Format** — a journal whose `format` stamp is not this binary's refuses
   (no auto-migration; finish on the writer or start over).
2. **IR version** — a header journaled under a different IR schema refuses
   with a message naming the engine, not the operator's config.
3. **IR hash and params** — the config is re-loaded and re-desugared, and the
   resulting IR hash and supplied params must match the header — the config
   pipeline is deterministic, so a mismatch means the graph changed and
   journal keys cannot be trusted; resume refuses and points at fresh. One
   drift is compatible by design: a **raised loop cap**. The cap is baked
   into the node count, so the full hash moves, but the header also carries
   the cap-free key (the IR hashed with every cap forced to 1); when the
   current config's cap-free key matches it, the full-hash mismatch is
   tolerated, provided no loop's new cap is below the highest iteration the
   journal shows executed for it (a selector would otherwise adopt an
   earlier iteration as the loop's value). Iteration ids are stable, so the
   landed iterations are hits; a loop that exhausted left every dependent as
   a hashless skip, so the tail re-dispatches once the extended loop
   settles. This is what makes raising an exhausted loop's cap and resuming
   a round trip of one config edit.
   Journals written before the key keep the strict rule.
4. **Image inputs** — every reachable template's image tag is re-derived and
   compared against the header's recorded tags; a difference (a bumped
   default pin, an image-schema change, an overlay, hook or skill edit, or a
   faber upgrade that changed the baked faber-box — inputs the IR hash cannot
   see) refuses rather than silently invalidating every journal key.

Before any dispatch, resume clears a stale pause marker from the run
directory (under the run lock it already holds): a `faber runs pause` issued
while the run was down must not immediately re-pause the run it was too late
to stop. After a clean pause, resume needs nothing special — journal reuse
re-enters at the first step without an `ok` record, which is precisely the
next step the drained run never dispatched.

On a match, execution proceeds normally except that when a step becomes
ready, its input-hash is computed and looked up: a journaled `ok` record with a matching
`(step-id, input-hash)` is skipped, its payload reused for downstream
threading exactly as if the step had just run. A failed, halted, or absent
record means the step runs — a halted run is resumable at the halted step
exactly the way a failed run re-enters at the failed one. Execution therefore
restarts at the first non-ok or absent
step — not by finding it upfront, but as the natural consequence of
readiness-time lookup: everything before it hits, everything after it was
never journaled.

Reuse is exact, not fuzzy: the hash covers resolved input values, template
identity, and image tag, so an upstream step that re-ran and produced a
different output invalidates its dependents' keys automatically.

## fresh

`--fresh`: ignore the journal entirely and run everything. A new run
directory and journal are created; the old journal is left untouched as a
record of the abandoned run. This is the escape hatch for "the world changed
in ways the hash cannot see" — a companion service was reconfigured, the
remote's state was manually repaired — and the recovery from a resume refusal
after config edits.

## interactive

Manual diagnosis: reconstruct the failed step's box and put the operator
inside it. Failed-only: a halted step is refused (naming its actual state)
like any non-failed step — a halt preserves no handoff state to re-enter. Faber rebuilds exactly what the step ran with — the journaled
image tag (preferred over the current derivation, so an engine or pin upgrade
still reconstructs the box the step actually ran),
the same network, remote, and identity bindings (network attachment and
proxy env, remote and host-key material, a freshly spawned single-key agent
for the same identity), and the same resolved inputs exported as the step
env — but deliberately NO credential handles (the debug shell observes a
failed step and never runs the agent, so no token is resolved and none is
streamed; an operator who needs a secret sets it by hand), and with the
box's entry program replaced on the operator's terminal. The entry is the
harness's own session, not a bare shell, whenever the failed attempt saved
one: with session capture on (`--sessions`) and a profile `resume_argv`, the
saved transcript is sent into the box — never bound, so the archived record
stays immutable while the ephemeral session diverges — at the profile's
`session_dir` under the box `$HOME`, and `resume_argv` launches the operator
inside the conversation that produced the failure. `--shell` forces the bare
shell; a missing session or a profile without `resume_argv` falls back to
it. The failed attempt's handoff directory (preserved diagnostic state, per
the result contract) is sent in the same way and lands at `/faber/handoff`,
so the operator sees what the agent saw, with the agent's exact toolset on
hand. Nothing is mounted from the host: the box starts holding, receives the
files over `docker exec`, and the operator's terminal is a second exec into
it, dropped to the box's run user. Exiting the shell tears down the bindings as any run would. An
interactive session writes nothing to the journal — it is observation, not
execution — and the run's state is unchanged afterward; the operator then
chooses resume or fresh.

## the active-runs guard behind faber upgrade

The read-only run audit encoding the rule "faber is not upgraded mid-run"
enumerates journaled runs and classifies any that is live (its run lock is
held) or unfinished (no run-end marker in its journal) as blocking. It never
modifies a journal and never updates faber — the binary swap is external
(rebuild/release). The audit scan is format-tolerant (it probes record kinds
only), because its whole job is to look at journals the new binary may refuse
to replay.

It surfaces two ways, both in the config module (there is no longer a
standalone `upgrade-check` command). `faber upgrade` runs it first and REFUSES
(non-zero, listing the blocking runs) rather than swap faber out from under a
live or unfinished run; `--force` overrides that guard and proceeds. `faber
upgrade --check` runs the identical audit but only WARNS about active runs — its
job is to report availability, so it lists them and still exits 0, never
blocking. Across a schema bump the consequence is explicit either way: in-flight
runs are finished on the old binary or restarted `--fresh`; there is no
auto-migration.

## The runs operator surface

The run store's administration lives behind `faber runs` (config module
dispatch, failure module mechanism):

- **Reference resolution.** Commands that take a run reference (`resume`,
  `runs pause`) accept a run id or a header name. Resolution enumerates run
  directories and reads headers — no cross-run index is introduced. An id
  always wins over an equal name; an ambiguous name is an error naming the
  matching run ids; an unknown reference is an error.
- **Listing.** `faber runs` reports every journaled run's id, name, workflow,
  state, and started timestamp. State derives from the audit facts: `live`
  (lock held), else `incomplete` (no run-end marker — interrupted or
  crashed), else the last run-end record's status verbatim (`paused`,
  `settled`, `aborted`). The scan is the same tolerant kind-probe the
  upgrade audit uses, enriched with header identity fields — journals of any
  format still list.
- **Pause.** `faber runs pause <ref>` writes the pause marker into a live
  run's directory (see the Journal's pause-marker section); pausing a
  non-live run is an error.
- **Prune.** `faber runs prune` deletes run directories that are finished (a
  run-end record present) and not live. Paused runs are kept by default —
  they are resumable state by design; `--all` additionally removes paused
  and incomplete non-live runs (crashed or abandoned). A live run is never
  touched: each candidate's run lock is acquired non-blocking immediately
  before deletion (a refusal skips the run), and the journal is deleted
  first under that lock — recursive removal unlinks the lock file at an
  unspecified point, which would let a racing resume flock a fresh lock
  inode, but with the journal already gone that resume refuses loudly at
  its journal read instead of appending into a directory mid-deletion.

## Generate items are not special

A failed generate item is a normal failure plus journal entry — there is no
"partial run" state distinct from any other partly-completed graph. On resume,
the step the generate reads its items from always runs again — the IR marks it
`rerun` and the scheduler never adopts its journaled result — so the items are
computed now (expansion is run-time), instances are re-instantiated from them,
and the same readiness-time lookup applies per
instance: completed items hit the journal and skip, the failed item re-runs,
items the source no longer emits simply do not exist in the new expansion.
Fail-stop cascade within the fan-out (the failed item's dependents were
skipped; siblings completed) falls out of the same rules as everywhere else.

Requirement implemented: Recovery modes.
