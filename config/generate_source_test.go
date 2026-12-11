package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// addSourceStep gives minimalConfig's flow a step "list" whose template
// outputs the items document, and a target workflow "per".
func addSourceStep(c *Config) {
	box := c.Templates["box"]
	box.Output = map[string]FieldDef{"items": {Type: "object", Required: true}, "note": {Type: "string"}}
	c.Templates["lister"] = box
	if _, ok := c.Workflows["per"]; !ok {
		c.Workflows["per"] = WorkflowDef{
			Params: map[string]ParamDef{"input": {Type: "string", Required: true}},
			Steps:  []StepDef{{ID: "one", Use: "box", With: map[string]any{"input": "${params.input}"}}},
		}
	}
	wf := c.Workflows["flow"]
	wf.Steps = append(wf.Steps, StepDef{ID: "list", Use: "lister", With: map[string]any{"input": "${params.subject}"}})
	c.Workflows["flow"] = wf
}

// generateOver returns minimalConfig with a source step and a generate
// "fan" reading source.
func generateOver(source string) *Config {
	c := minimalConfig()
	addSourceStep(c)
	wf := c.Workflows["flow"]
	wf.Steps = append(wf.Steps, StepDef{ID: "fan", Generate: &GenerateDef{Source: source, Workflow: "per", With: map[string]any{"input": "${item.id}"}}})
	c.Workflows["flow"] = wf
	return c
}

// validateAll is `faber validate` over one workflow: the schema pass, then
// desugar and wiring.
func validateAll(cfg *Config, workflow string) error {
	if err := Validate(cfg, nil); err != nil {
		return err
	}
	ir, err := Desugar(cfg, workflow)
	if err != nil {
		return err
	}
	return CheckWiring(ir, cfg)
}

// Verifies 014aaac22619: a generate's source desugars to a data edge from
// the step's output port into the generate's @source port, the GenSpec
// carries no command, and the source step alone is marked rerun.
func TestGenerateSourceDesugars(t *testing.T) {
	c := minimalConfig()
	box := c.Templates["box"]
	box.Output = map[string]FieldDef{"items": {Type: "object", Required: true}}
	c.Templates["triage"] = box
	c.Workflows["per"] = WorkflowDef{
		Params: map[string]ParamDef{"input": {Type: "string", Required: true}},
		Steps:  []StepDef{{ID: "one", Use: "box", With: map[string]any{"input": "${params.input}"}}},
	}
	wf := c.Workflows["flow"]
	// The generate is written before its source: order is documentation.
	wf.Steps = append(wf.Steps,
		StepDef{ID: "fan", Generate: &GenerateDef{Source: "${steps.triage.items}", Workflow: "per", With: map[string]any{"input": "${item.id}"}}},
		StepDef{ID: "triage", Use: "triage", With: map[string]any{"input": "${params.subject}"}},
	)
	c.Workflows["flow"] = wf
	if err := validateAll(c, "flow"); err != nil {
		t.Fatalf("a config with a source step must validate: %v", err)
	}
	ir, err := Desugar(c, "flow")
	if err != nil {
		t.Fatal(err)
	}
	if !hasEdge(ir, Edge{From: "flow/triage", FromPort: "items", To: "flow/fan", ToPort: GenSourcePort}) {
		t.Fatalf("no data edge triage.items -> fan.@source: %+v", ir.Edges)
	}
	fan := nodeByID(t, ir, "flow/fan")
	if fan.Gen.Source != "triage.items" {
		t.Errorf("GenSpec.Source = %q, want the reference as written", fan.Gen.Source)
	}
	for _, n := range ir.Nodes {
		if want := n.ID == "flow/triage"; n.Rerun != want {
			t.Errorf("%s rerun = %v, want %v", n.ID, n.Rerun, want)
		}
	}
	raw, err := EncodeIR(ir)
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{`"command"`, `"args"`, `"loops"`} {
		if strings.Contains(string(raw), banned) {
			t.Errorf("IR carries %s", banned)
		}
	}
	plain, err := EncodeIR(desugarRef(t, "task"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(plain), `"rerun"`) {
		t.Error("an IR with no generate carries no rerun key")
	}
}

// Verifies 014aaac22619 and 72d49cc06ac6: faber validate refuses a source
// that is not exactly one steps reference, a step that does not resolve in
// the generate's scope, a loop-body step seen from outside its loop, an
// undeclared field, and a field not typed object.
func TestGenerateSourceRefusals(t *testing.T) {
	refusal := "must be exactly one ${steps.<id>.<field>} reference"
	for _, tt := range []struct {
		name    string
		cfg     *Config
		wantErr string
	}{
		{"bare name", generateOver("list"), "workflows.flow.steps[2].generate.source: " + refusal},
		{"empty", generateOver(""), "workflows.flow.steps[2].generate.source: " + refusal},
		{"params reference", generateOver("${params.subject}"), "workflows.flow.steps[2].generate.source: " + refusal},
		{"surrounding text", generateOver("x${steps.list.items}"), "workflows.flow.steps[2].generate.source: " + refusal},
		{"unknown step", generateOver("${steps.ghost.items}"), `workflows.flow.steps[2].generate.source: unknown step "ghost"`},
		{"undeclared field", generateOver("${steps.list.graph}"), "flow/fan.generate.source: references flow/list.graph — output field does not exist"},
		{"field not object", generateOver("${steps.list.note}"), "flow/fan.generate.source: references flow/list.note of type string — a generate's source must be declared type: object"},
		{"loop-body step from outside", func() *Config {
			c := generateOver("${steps.inner.items}")
			wf := c.Workflows["flow"]
			wf.Steps = append(wf.Steps, StepDef{ID: "cycle", Loop: &LoopDef{Max: 2, Until: "true", Steps: []StepDef{
				{ID: "inner", Use: "lister", With: map[string]any{"input": "x"}},
			}}})
			c.Workflows["flow"] = wf
			return c
		}(), `workflows.flow.steps[2].generate.source: steps.inner is inside loop "cycle"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			wantErrContaining(t, validateAll(tt.cfg, "flow"), tt.wantErr)
		})
	}
}

// Verifies 014aaac22619: a generate and its source in the same loop body
// resolve per iteration — legal, and every iteration's source is rerun.
func TestGenerateSourceSameLoopBody(t *testing.T) {
	c := minimalConfig()
	addSourceStep(c)
	wf := c.Workflows["flow"]
	wf.Steps = append(wf.Steps, StepDef{ID: "cycle", Loop: &LoopDef{Max: 2, Until: "true", Steps: []StepDef{
		{ID: "inner", Use: "lister", With: map[string]any{"input": "x"}},
		{ID: "fan", Generate: &GenerateDef{Source: "${steps.inner.items}", Workflow: "per", With: map[string]any{"input": "${item.id}"}}},
	}}})
	c.Workflows["flow"] = wf
	if err := validateAll(c, "flow"); err != nil {
		t.Fatalf("generate and source in one loop body must validate: %v", err)
	}
	ir, err := Desugar(c, "flow")
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range []string{"1", "2"} {
		if !hasEdge(ir, Edge{From: "flow/cycle@" + i + "/inner", FromPort: "items", To: "flow/cycle@" + i + "/fan", ToPort: GenSourcePort}) {
			t.Errorf("iteration %s: no per-iteration source edge", i)
		}
		if !nodeByID(t, ir, "flow/cycle@"+i+"/inner").Rerun {
			t.Errorf("iteration %s: source not marked rerun", i)
		}
	}
}

// Verifies 23a6be447cc8: the 0.8 keys sources: and loop expect: are refused
// by name, exactly once each, when loaded from YAML (the decoder is lenient,
// so without the refusal they would vanish silently).
func TestRemovedKeysRefused(t *testing.T) {
	raw, err := os.ReadFile("testdata/reference.yaml")
	if err != nil {
		t.Fatal(err)
	}
	doc := strings.Replace(string(raw), "    steps:\n      - id: members\n",
		"    sources:\n      members: {command: ./hooks/list-members}\n    steps:\n      - id: members\n", 1)
	doc = strings.Replace(doc, "          max: 3\n", "          max: 3\n          expect: todo\n", 1)
	if doc == string(raw) || strings.Count(doc, "expect: todo") != 1 || strings.Count(doc, "sources:\n") != 1 {
		t.Fatal("fixture edit did not apply")
	}
	path := filepath.Join(t.TempDir(), "orchestrator.yaml")
	if err := os.WriteFile(path, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, viols, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	err = Validate(cfg, viols)
	var lines []string
	for _, e := range unwrapJoined(err) {
		lines = append(lines, e.Error())
	}
	want := []string{
		"workflows.epic.sources: sources were removed in 0.9.0: produce the items as a step output and reference it as generate.source",
		"workflows.task.steps[1].loop.expect: loop expect was removed in 0.9.0",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("violations:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	// A key set to null is still the key.
	nulled := strings.Replace(doc, "    sources:\n      members: {command: ./hooks/list-members}\n", "    sources:\n", 1)
	if err := os.WriteFile(path, []byte(nulled), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, viols, err = Load(path)
	if err != nil {
		t.Fatal(err)
	}
	wantErrContaining(t, Validate(cfg, viols), "workflows.epic.sources: sources were removed in 0.9.0")
}

func unwrapJoined(err error) []error {
	if err == nil {
		return nil
	}
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		return j.Unwrap()
	}
	return []error{err}
}
