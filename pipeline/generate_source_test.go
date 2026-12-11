package pipeline

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/dmitriyb/faber/config"
)

// Verifies 7c30f5aac83f: a source step that did not settle ok — failed, or
// skipped by its own condition — skips the generate as skipped-dependency
// naming it; nothing is instantiated and no task box runs. A failed source
// reaches the generate through the failure cascade; a condition-skipped one
// through the generate's own read of its edges. The generate's ordering
// dependent follows the engine's rule for any skip: a failure's cascade
// reaches it, a condition skip does not.
func TestGenerate_SourceNotOKSkips(t *testing.T) {
	for _, tt := range []struct {
		name       string
		prepare    func(h *harness, ir *config.IR)
		listState  string
		afterState string
	}{
		{"source failed", func(h *harness, ir *config.IR) {
			h.boxes.script("w/list", failedResult("agent", "box died"))
		}, StateFailed, StateSkippedDependency},
		{"source skipped by its condition", func(h *harness, ir *config.IR) {
			for i := range ir.Nodes {
				if ir.Nodes[i].ID == "w/list" {
					ir.Nodes[i].When = &config.CondSpec{CEL: "false", Deps: []string{}}
				}
			}
		}, StateSkippedCondition, StateOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h, ir := genUnitHarness(t, itemsJSON(map[string]any{"id": "I-1"}), nil)
			tt.prepare(h, ir)
			_ = h.run(t, ir, config.RunOptions{})
			states := h.states(t, "run-test")
			wantStates(t, states, map[string]string{
				"w/list":  tt.listState,
				"w/gen":   StateSkippedDependency,
				"w/after": tt.afterState,
			})
			if rec := h.record(t, "run-test", "w/gen"); rec.Result.Error == nil || rec.Result.Error.Detail != "w/list" {
				t.Errorf("generate skip names %+v, want ancestor w/list", rec.Result.Error)
			}
			for id := range states {
				if id == "w/gen[I-1]/step" {
					t.Errorf("instance %s exists although the source did not settle ok", id)
				}
			}
			if got := h.boxes.attempts("w/gen[I-1]/step"); got != 0 {
				t.Errorf("an instance box ran %d times", got)
			}
		})
	}
}

// Verifies 7c30f5aac83f: a source that settles ok without the field its
// edge reads fails the generate before anything is launched.
func TestGenerate_SourceWithoutFieldFails(t *testing.T) {
	h, ir := genUnitHarness(t, nil, nil)
	h.boxes.script("w/list", okPayload(map[string]any{"other": "x"}))
	if err := h.run(t, ir, config.RunOptions{}); err == nil {
		t.Fatal("want a failed run")
	}
	wantStates(t, h.states(t, "run-test"), map[string]string{
		"w/list":  StateOK,
		"w/gen":   StateFailed,
		"w/after": StateSkippedDependency,
	})
	rec := h.record(t, "run-test", "w/gen")
	if rec.Result.Error == nil || rec.Result.Error.Reason != reasonExpansion || !strings.Contains(rec.Result.Error.Detail, `settled without field "items"`) {
		t.Errorf("generate failure %+v, want reason %q naming the missing field", rec.Result.Error, reasonExpansion)
	}
	if got := len(h.boxes.startOrder()); got != 1 {
		t.Errorf("%d boxes ran, want only the source step", got)
	}
}

// Verifies 7c30f5aac83f: a ${steps.*} value of the generate's with: — a data
// edge into the generate node — binds the param of every instance.
func TestGenerate_StepBindingsReachInstances(t *testing.T) {
	h, ir := genUnitHarness(t, itemsJSON(map[string]any{"id": "I-1"}, map[string]any{"id": "I-2"}), nil)
	ir.Nodes = append(ir.Nodes, agentNode("w/up", "val"))
	ir.Edges = append(ir.Edges, config.Edge{From: "w/up", FromPort: "val", To: "w/gen", ToPort: "p"})
	h.boxes.script("w/up", okPayload(map[string]any{"val": "from-up"}))
	if err := h.run(t, ir, config.RunOptions{}); err != nil {
		t.Fatalf("run: %v", err)
	}
	for _, id := range []string{"w/gen[I-1]/step", "w/gen[I-2]/step"} {
		if got := h.boxes.inputs[id]["p"]; got != "from-up" {
			t.Errorf("%s input p = %v, want the upstream step's value", id, got)
		}
	}
}

// Verifies 87f006277d2c: resume re-derives the items. Run 1: the source
// emits I-1 and I-2, I-1 completes, I-2 fails. Resumed with the source now
// emitting only I-2, the source step runs again (never a journal hit), I-2
// re-runs, and nothing is instantiated for I-1.
func TestGenerate_ResumeRederivesItems(t *testing.T) {
	h, ir := genUnitHarness(t, nil, nil)
	h.boxes.script("w/list",
		sourcePayload(itemsJSON(map[string]any{"id": "I-1"}, map[string]any{"id": "I-2"})),
		sourcePayload(itemsJSON(map[string]any{"id": "I-2"})),
	)
	h.boxes.script("w/gen[I-2]/step", failedResult("agent", "box died"), okPayload(map[string]any{"out": "done"}))
	if err := h.run(t, ir, config.RunOptions{}); err == nil {
		t.Fatal("run 1: want a failed run (I-2 failed)")
	}
	if got := h.states(t, "run-test")["w/gen[I-1]/step"]; got != StateOK {
		t.Fatalf("run 1: I-1 settled %q, want ok", got)
	}

	if err := h.run(t, ir, config.RunOptions{Mode: "resume", RunID: "run-test"}); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if got := h.boxes.attempts("w/list"); got != 2 {
		t.Errorf("source step ran %d boxes across run+resume, want 2 (never a journal hit)", got)
	}
	if rec := h.record(t, "run-test", "w/list"); func() bool { _, _, c, _ := decodeAnnotations(rec.Result.Attempts); return c }() {
		t.Error("the resumed source step was adopted from the journal")
	}
	if got := h.boxes.attempts("w/gen[I-2]/step"); got != 2 {
		t.Errorf("I-2 ran %d boxes, want 2 (failed, then re-run)", got)
	}
	if got := h.boxes.attempts("w/gen[I-1]/step"); got != 1 {
		t.Errorf("I-1 ran %d boxes, want 1 (run 1 only)", got)
	}
	var payload struct {
		Count int      `json:"count"`
		IDs   []string `json:"ids"`
	}
	gen := h.record(t, "run-test", "w/gen")
	if err := json.Unmarshal(gen.Result.Payload, &payload); err != nil {
		t.Fatalf("decode generate payload: %v", err)
	}
	if payload.Count != 1 || len(payload.IDs) != 1 || payload.IDs[0] != "I-2" {
		t.Errorf("resumed expansion %+v, want only I-2", payload)
	}
	if got := h.states(t, "run-test"); got["w/gen[I-2]/step"] != StateOK || got["w/after"] != StateOK {
		t.Errorf("after resume: I-2 %q, after %q; want both ok", got["w/gen[I-2]/step"], got["w/after"])
	}
}
