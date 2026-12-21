package tui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/dmitriyb/faber/config"
)

func kvRow(st style, k, val string, w int) string {
	key := ""
	if k != "" {
		key = "  " + st.dim(k)
	}
	return pad(key, layout.StepKeyW) + val
}

// wordWrap breaks s at spaces into lines of at most n cells; a word longer
// than a line is split, never cut.
func wordWrap(s string, n int) []string {
	n = max(1, n)
	if vis(s) <= n {
		return []string{s} // a line that fits keeps its own spacing
	}
	var out []string
	cur := ""
	for _, word := range strings.Fields(s) {
		for vis(word) > n {
			if cur != "" {
				out, cur = append(out, cur), ""
			}
			r := []rune(word)
			out, word = append(out, string(r[:n])), string(r[n:])
		}
		switch {
		case cur == "":
			cur = word
		case vis(cur)+1+vis(word) <= n:
			cur += " " + word
		default:
			out, cur = append(out, cur), word
		}
	}
	if cur != "" || len(out) == 0 {
		out = append(out, cur)
	}
	return out
}

// wrapRow is a key and a value wrapped in the value's column.
func wrapRow(st style, k, val string, w int) []string {
	var out []string
	for i, piece := range wordWrap(val, w-layout.StepKeyW) {
		if i > 0 {
			k = ""
		}
		out = append(out, kvRow(st, k, piece, w))
	}
	return out
}

// indentWrap is a block's text under its title, wrapped, never cut.
func indentWrap(s string, w int) []string {
	var out []string
	for _, piece := range wordWrap(s, w-2) {
		out = append(out, "  "+piece)
	}
	return out
}

type whyRow struct{ k, cond, outcome string }

// whyBlock is a table: every outcome in one column past the longest
// condition, or, when that does not fit, every outcome under its condition.
func whyBlock(st style, w int, rows []whyRow) []string {
	condW, outW := 0, 0
	for _, r := range rows {
		condW, outW = max(condW, vis(r.cond)), max(outW, vis(r.outcome))
	}
	inline := layout.StepKeyW+condW+3+outW <= w
	var out []string
	for _, r := range rows {
		if inline {
			v := r.cond
			if r.outcome != "" {
				v = pad(v, condW) + "   " + st.dim(r.outcome)
			}
			out = append(out, kvRow(st, r.k, v, w))
			continue
		}
		out = append(out, wrapRow(st, r.k, r.cond, w)...)
		if r.outcome != "" {
			out = append(out, kvRow(st, "", st.dim(r.outcome), w))
		}
	}
	return out
}

// whenOutcome is what a step's status says of its guard.
func whenOutcome(status string) string {
	switch status {
	case "not needed":
		return "did not hold"
	case "", "not reached", "running", "absent":
		return "not evaluated yet"
	}
	return "held"
}

// outputsBlock lists one output a line, the names in one column and a
// long value wrapped in its own.
func outputsBlock(st style, w int, outs map[string]any) []string {
	keys := sortedKeys(outs)
	kw := 0
	for _, k := range keys {
		kw = max(kw, vis(k))
	}
	var out []string
	key := func() string {
		if len(out) == 0 {
			return "outputs"
		}
		return ""
	}
	under := w-layout.StepKeyW-kw-3 < layout.WrapMin // too narrow beside the names: each value goes under its name
	for _, k := range keys {
		val := sanitize(fmt.Sprintf("%v", outs[k]))
		if under {
			out = append(out, kvRow(st, key(), k, w))
			for _, piece := range wordWrap(val, w-layout.StepKeyW-2) {
				out = append(out, kvRow(st, "", "  "+piece, w))
			}
			continue
		}
		for i, piece := range wordWrap(val, w-layout.StepKeyW-kw-3) {
			name := k
			if i > 0 {
				name = ""
			}
			out = append(out, kvRow(st, key(), pad(name, kw)+"   "+piece, w))
		}
	}
	return out
}

// nodeOf finds a row's node and the IR holding it: the run's own, or, for
// a generate instance (`<gen>[<item>]/<rest>`), the generate's workflow.
func (v *RunView) nodeOf(id string) (*config.Node, *config.IR) {
	if v == nil || v.IR == nil {
		return nil, nil
	}
	return v.nodeIn(v.IR, iterationOne(id))
}

func (v *RunView) nodeIn(ir *config.IR, sid string) (*config.Node, *config.IR) {
	for _, n := range nodesOf(ir) {
		if n.ID == sid {
			return n, ir
		}
	}
	open, shut := strings.Index(sid, "["), strings.Index(sid, "]/")
	if open < 0 || shut < open {
		return nil, nil
	}
	gen, _ := v.nodeIn(ir, sid[:open])
	if gen == nil || gen.Gen == nil || v.Targets[gen.Gen.Workflow] == nil {
		return nil, nil
	}
	target := v.Targets[gen.Gen.Workflow]
	return v.nodeIn(target, target.Workflow+"/"+sid[shut+2:]) // the rest may hold a generate of its own
}

// orderedAfter names id's depends_on as written: desugaring turns a loop
// into edges from its body. id is at iteration 1, where no chain edge ends.
func orderedAfter(ir *config.IR, id string) []string {
	if ir == nil {
		return nil
	}
	base := func(seg string) string { return iterSeg.ReplaceAllString(seg, "") }
	var out []string
	seen := map[string]bool{}
	var walk func(*config.IR)
	walk = func(g *config.IR) {
		for _, e := range g.Edges {
			if e.To != id || !e.IsOrdering() {
				continue
			}
			from, to := strings.Split(e.From, "/"), strings.Split(e.To, "/")
			i := 0
			for i < len(from) && i < len(to) && from[i] == to[i] {
				i++
			}
			if i >= len(from) {
				continue
			}
			if name := base(from[i]); !seen[name] {
				seen[name] = true
				out = append(out, name)
			}
		}
		for i := range g.Nodes {
			if g.Nodes[i].Sub != nil {
				walk(g.Nodes[i].Sub)
			}
		}
	}
	walk(ir)
	sort.Strings(out)
	return out
}

// stepSide is STEP for the flow's rows that are not steps: a loop's edge,
// a generate, an instance.
func stepSide(st style, m *model, w int) ([]string, bool) {
	f := m.selectedFlow()
	if m.view != "flow" || f == nil || m.run == nil || (f.kind != "open" && f.kind != "gen" && f.kind != "inst") {
		return nil, false
	}
	v := m.run
	wf := v.Replay.Header.Workflow
	var out []string
	kv := func(k, val string) { out = append(out, kvRow(st, k, val, w)) }
	parent := func(id string) {
		if c := crumb(id, wf, v.Bounds); strings.Contains(c, " > ") {
			out = append(out, st.dim(c[:strings.LastIndex(c, " > ")]))
		}
	}
	head := func(name, status, dur string) {
		h := st.chrome(name)
		if status != "" {
			h += "   " + st.status(status)
		}
		if dur != "" {
			h += "   " + dur
		}
		out = append(out, h)
	}
	switch f.kind {
	case "open":
		head(f.name, "", "")
		if f.cap != "" {
			kv("", f.cap)
		}
		parent(f.id)
		out = append(out, "")
		if f.guard != "" {
			out = append(out, whyBlock(st, w, []whyRow{{"until", strings.TrimPrefix(f.guard, "until "), strings.TrimPrefix(untilOutcome(m, m.frows, m.fsel), "until ")}})...)
		} else {
			kv("ends", st.dim("at its cap: no until the run can check"))
		}
	case "gen":
		head(f.name, f.status, f.dur)
		parent(f.id)
		out = append(out, "")
		if n, _ := v.nodeOf(f.id); n != nil && n.Gen != nil {
			out = append(out, wrapRow(st, "source", n.Gen.Source, w)...)
			kv("workflow", n.Gen.Workflow)
			if n.Gen.MaxParallel > 0 {
				kv("at once", fmt.Sprintf("%d", n.Gen.MaxParallel))
			}
		}
		if len(m.frows) > m.fsel+1 && m.frows[m.fsel+1].kind == "items" {
			out = append(out, "")
			kv("items", fmt.Sprintf("%d", len(m.frows[m.fsel+1].cells))+st.dim("   enter lists them"))
		}
	case "inst":
		head(f.name, f.status, f.dur)
		gen := strings.TrimSuffix(f.id, "["+f.name+"]/")
		out = append(out, st.dim(crumb(gen, wf, v.Bounds)))
		out = append(out, "")
		if f.guard != "" {
			out = append(out, wrapRow(st, "title", f.guard, w)...)
		}
		for _, g := range v.Report.Generate {
			if g.Node != gen {
				continue
			}
			for _, it := range g.Items {
				if it.ID != f.name {
					continue
				}
				if n, _ := v.nodeOf(gen); n != nil && n.Gen != nil {
					kv("workflow", n.Gen.Workflow)
				}
				counts := map[string]int{}
				var order []string
				for _, ln := range it.Steps {
					word := statusWord(ln.Status)
					if counts[word] == 0 {
						order = append(order, word)
					}
					counts[word]++
				}
				var parts []string
				for _, word := range order {
					parts = append(parts, fmt.Sprintf("%d %s", counts[word], st.status(word)))
				}
				if len(parts) > 0 {
					kv("steps", strings.Join(parts, "   "))
				}
			}
		}
		out = append(out, "", kvRow(st, "", st.dim("enter opens its flow"), w))
	}
	return out, true
}

// runIDTail is the part of a run id that tells runs apart once the start
// time is on screen: what follows the date and time.
func runIDTail(id string) string {
	if i := strings.LastIndex(id, "-"); i >= 0 && i+1 < len(id) {
		return id[i+1:]
	}
	return id
}

// onePane draws only the focused pane under the two-pane width; the list
// keeps its selected row's line, which STEP would otherwise carry.
func (m *model) onePane(f *frame, st style, w, h, stepH int) {
	keys := m.runKeys()
	foot, _ := footerLines(st, w, keys, "= faber runs + report")
	bodyH := max(3, h-3-len(foot))
	hint := func(rows []string, at int, to string) []string { return tabHint(st, rows, at, to, w) }
	list := map[string]string{"flow": "FLOW", "timeline": "TIMELINE"}[m.view]
	if list == "" {
		list = "STEPS"
	}
	var body []string
	if m.rfocus == "" {
		listH := bodyH - 2
		switch m.view {
		case "flow":
			body = flowPane(st, m, w, listH)
		case "timeline":
			body = timelinePane(st, m, w, listH)
		default:
			body = treePane(st, m, w, listH)
		}
		body = append(hint(padRows(body, listH), 0, "STEP"), st.rule(w), m.selectedStrip(st, w))
	} else {
		stepH = bodyH * stepH / max(1, h-4)
		step := padRows(stepPane(st, m, w, stepH), stepH)
		body = append(step, outputPane(st, m, w, bodyH-stepH)...)
		if m.rfocus == "step" {
			body = hint(body, 0, "OUTPUT")
		} else {
			body = hint(body, len(step), list)
		}
	}
	for i, row := range padRows(body, bodyH) {
		f.put(3+i, row)
	}
	putFooter(f, st, m, keys, "= faber runs + report")
}

// tabHint ends the focused pane's title with where tab goes, when it fits whole.
func tabHint(st style, rows []string, at int, to string, w int) []string {
	if at < len(rows) {
		hint := st.dim("tab  ") + st.chrome(to)
		if t := trimCells(rows[at]); vis(t)+2+vis(hint) <= w {
			rows[at] = pad(t, w-vis(hint)) + hint
		}
	}
	return rows
}

// selectedStrip is the line under a one-pane view: the selected row, how
// it went, and its guard when that fits whole.
func (m *model) selectedStrip(st style, w int) string {
	r := m.selectedRow()
	if r == nil || m.run == nil {
		return ""
	}
	s := st.chrome(leaf(strings.TrimSuffix(r.id, "/")))
	if r.kind == "item" || r.kind == "loop" {
		s = st.chrome(stripSGR(r.name))
	}
	if r.status != "" {
		s += "   " + st.status(r.status)
	}
	if ln, ok := m.lineOf(r.id); ok && ln.Duration != "" {
		s += "   " + fmtDur(ln.Duration)
	}
	if n := lastAttempt(m.run.Replay, r.id); r.kind == "step" && n > 1 {
		s += "   " + st.dim("attempt") + fmt.Sprintf(" %d", n)
	}
	if n, _ := m.run.nodeOf(r.id); r.kind == "step" && n != nil && n.When != nil {
		why := st.dim("when ") + leafCEL(strings.TrimSpace(n.When.CEL)) + "  " + st.dim(whenOutcome(r.status))
		if vis(s)+3+vis(why) <= w {
			s += "   " + why
		}
	}
	return s
}
