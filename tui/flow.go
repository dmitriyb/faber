package tui

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dmitriyb/faber/config"
	"github.com/dmitriyb/faber/pipeline"
)

// frow is one line of the flow view: a step, a loop's opening or closing
// frame edge, a generate node, or one of its instances. depth is the
// frame nesting.
type frow struct {
	kind   string // "step" | "open" | "close" | "gen" | "items" | "sub" | "inst"
	depth  int
	id     string // node id (step), loop prefix (open/close), generate id, instance scope (inst)
	sid    string // the id in the structure: iteration 1's, the same in every iteration
	frame  int    // index of the nearest open row around this one, -1 for none
	stop   bool   // the cursor may rest here
	name   string
	guard  string // "if …" (steps), "until …" (loops)
	after  string // "after x" ordering dependency
	cap    string // loops: "x5" / "@2 of 3, up to 5" / "not run"; generate: "x4 at once"
	iter   int    // open rows on a run: the iteration the body shows
	iters  int    // open rows on a run: iterations with an executed or started node
	target string // gen rows: the workflow each instance runs
	status string
	dur    string
	since  time.Time
	cells  []string // items: "[id status]" cells
}

// loopInfo is what the IR says about one loop: its cap and its exit.
type loopInfo struct {
	cap   int
	until string
}

// flowRows reads the structure from iteration 1 of the IR and, on a run,
// the state from one iteration per loop: the picked one, else the latest.
func flowRows(v *RunView, preview bool, now time.Time, pick map[string]int) []frow {
	if v.IR == nil {
		return nil
	}
	return flowRowsAt(v, v.IR, v.IR.Workflow+"/", preview, now, pick)
}

// flowRowsAt is flowRows over ir with the state read under prefix: an
// instance's flow is its target IR over the instance's scope.
func flowRowsAt(v *RunView, ir *config.IR, prefix string, preview bool, now time.Time, pick map[string]int) []frow {
	wf := ir.Workflow
	loops := map[string]loopInfo{}
	for loop, cap := range config.LoopBounds(ir) {
		loops[loop] = loopInfo{cap: cap}
	}
	// until: the selector's exhaustion condition at the final iteration,
	// rewritten to leaf names
	var walkSel func(*config.IR)
	walkSel = func(g *config.IR) {
		for i := range g.Nodes {
			n := &g.Nodes[i]
			if n.Sub != nil {
				walkSel(n.Sub)
			}
			if n.Kind != config.KindSelector || n.Sel == nil || len(n.Sel.Candidates) == 0 || n.Sel.Exhausted == nil {
				continue
			}
			segs := strings.Split(n.Sel.Candidates[0], "/")
			for k := len(segs) - 1; k >= 0; k-- {
				if name, _, ok := config.IterationOf(segs[k]); ok {
					loop := strings.Join(append(append([]string{}, segs[:k]...), name), "/")
					li := loops[loop]
					if li.until == "" {
						u := strings.TrimSpace(n.Sel.Exhausted.CEL)
						// the exhaustion rule is !(until) at the final iteration
						if strings.HasPrefix(u, "!(") && strings.HasSuffix(u, ")") {
							u = u[2 : len(u)-1]
						}
						li.until = leafCEL(u)
					}
					loops[loop] = li
					break
				}
			}
		}
	}
	walkSel(ir)
	nodes := map[string]*config.Node{}
	var walkNodes func(*config.IR)
	walkNodes = func(g *config.IR) {
		for i := range g.Nodes {
			nodes[g.Nodes[i].ID] = &g.Nodes[i]
			if g.Nodes[i].Sub != nil {
				walkNodes(g.Nodes[i].Sub)
			}
		}
	}
	walkNodes(ir)
	// ordering edges within one scope: the author's depends_on. An edge out
	// of a selector is the loop's own plumbing and says nothing an author
	// wrote.
	after := map[string]string{}
	var walkEdges func(*config.IR)
	walkEdges = func(g *config.IR) {
		for _, e := range g.Edges {
			if !e.IsOrdering() {
				continue
			}
			if from := nodes[e.From]; from != nil && from.Kind == config.KindSelector {
				continue
			}
			if scopeOf(e.From) == scopeOf(e.To) {
				after[e.To] = leaf(e.From)
			}
		}
		for i := range g.Nodes {
			if g.Nodes[i].Sub != nil {
				walkEdges(g.Nodes[i].Sub)
			}
		}
	}
	walkEdges(ir)
	running := map[string]Running{}
	for _, r := range v.Running {
		running[r.Step] = r
	}
	// current iteration per loop on a run: the highest iteration with any
	// journaled or started node (1 when none)
	current := map[string]int{}
	if !preview {
		for key := range v.Replay.Results {
			if key.InputHash != "" {
				config.NoteLoopBounds(current, key.StepID)
			}
		}
		for _, s := range v.Replay.Starts {
			config.NoteLoopBounds(current, s.StepID)
		}
	}
	var out []frow
	var body func(scope, stateScope string, depth int)
	stateOf := func(id string) (status, dur string, since time.Time) {
		if preview {
			return "", "", time.Time{}
		}
		if r, ok := running[id]; ok && v.Live {
			return "running", durText(int(now.Sub(r.Since).Seconds())), r.Since
		}
		if line, ok := lineByID(v.Report, id); ok {
			if line.Status == pipeline.StateAbsent {
				return "", "", time.Time{}
			}
			return statusWord(line.Status), fmtDur(line.Duration), time.Time{}
		}
		return "", "", time.Time{}
	}
	body = func(scope, stateScope string, depth int) {
		// items at this scope: plain nodes, and nested loops folded once
		type item struct {
			id   string
			loop bool
		}
		var items []item
		seen := map[string]bool{}
		for id := range nodes {
			if !strings.HasPrefix(id, scope) {
				continue
			}
			rest := strings.TrimPrefix(id, scope)
			first, _, nested := strings.Cut(rest, "/")
			if !nested {
				if nodes[id].Kind == config.KindSelector || seen[id] {
					continue
				}
				seen[id] = true
				items = append(items, item{id: id})
				continue
			}
			if name, _, ok := config.IterationOf(first); ok {
				loop := scope + name
				if !seen[loop] {
					seen[loop] = true
					items = append(items, item{id: loop, loop: true})
				}
			}
		}
		rank := flowRank(ir, scope)
		sort.SliceStable(items, func(a, b int) bool {
			ra, rb := rank[items[a].id], rank[items[b].id]
			if ra != rb {
				return ra < rb
			}
			return items[a].id < items[b].id
		})
		for _, it := range items {
			if it.loop {
				li := loops[it.id]
				// it.id is the body's path from iteration 1; the journal's
				// current iteration is keyed by the instance path
				stateLoop := stateScope + strings.TrimPrefix(it.id, scope)
				iter, ran := 1, 0
				capText := "x" + strconv.Itoa(li.cap)
				if !preview {
					ran = current[stateLoop]
					capText = "not run"
					if ran > 0 {
						iter = ran
						if p := pick[stateLoop]; p >= 1 && p <= ran {
							iter = p
						}
						capText = fmt.Sprintf("@%d of %d, up to %d", iter, ran, li.cap)
					}
				}
				until := ""
				if li.until != "" {
					until = "until " + li.until
				}
				out = append(out, frow{kind: "open", depth: depth, id: stateLoop, sid: it.id, name: leaf(it.id), cap: capText, guard: until, iter: iter, iters: ran})
				body(it.id+"@1/", stateLoop+"@"+strconv.Itoa(iter)+"/", depth+1)
				out = append(out, frow{kind: "close", depth: depth, id: stateLoop, sid: it.id})
				continue
			}
			n := nodes[it.id]
			stateID := stateScope + strings.TrimPrefix(n.ID, scope)
			if n.Kind == config.KindGenerate && n.Gen != nil {
				r := frow{kind: "gen", depth: depth, id: stateID, sid: n.ID, name: leaf(n.ID), guard: "generate over " + n.Gen.Source + " -> " + n.Gen.Workflow, target: n.Gen.Workflow}
				if n.Gen.MaxParallel > 0 {
					r.cap = fmt.Sprintf("x%d at once", n.Gen.MaxParallel)
				}
				r.status, r.dur, _ = stateOf(stateID)
				out = append(out, r)
				if !preview {
					out = append(out, itemsRow(v, stateID, depth)...)
				}
				continue
			}
			if n.Kind == config.KindSubWorkflow && n.Sub != nil {
				r := frow{kind: "sub", depth: depth, id: stateID, sid: n.ID, name: leaf(n.ID), guard: "workflow " + n.Sub.Workflow}
				if n.When != nil {
					if g := guardCEL(n.When.CEL); g != "" {
						r.guard = "if " + g + "  " + r.guard
					}
				}
				if a := after[n.ID]; a != "" {
					r.after = "after " + a
				}
				r.status, r.dur, r.since = stateOf(stateID)
				out = append(out, r)
				body(n.ID+"/", stateID+"/", depth+1)
				continue
			}
			r := frow{kind: "step", depth: depth, id: stateID, sid: n.ID, name: leaf(n.ID)}
			if n.When != nil {
				if g := guardCEL(n.When.CEL); g != "" {
					r.guard = "if " + g
				}
			}
			if a := after[n.ID]; a != "" {
				r.after = "after " + a
			}
			r.status, r.dur, r.since = stateOf(stateID)
			if preview {
				if s, ok := v.Stats[leaf(n.ID)]; ok {
					r.dur = fmt.Sprintf("p50 %s  p90 %s", durText(int(s.P50.Seconds())), durText(int(s.P90.Seconds())))
				}
			}
			out = append(out, r)
		}
	}
	body(wf+"/", prefix, 0)
	return framed(out, preview)
}

// A sub-workflow does not repeat, so it is no frame; an opening edge is a
// stop only on a run, and only when no step or generate pages its frame.
func framed(rows []frow, preview bool) []frow {
	var open []int // the open rows enclosing the walk, innermost last
	for i := range rows {
		rows[i].frame = -1
		if rows[i].kind == "close" && len(open) > 0 {
			open = open[:len(open)-1]
		}
		if len(open) > 0 {
			rows[i].frame = open[len(open)-1]
		}
		if rows[i].kind == "open" {
			rows[i].frame = i
			open = append(open, i)
		}
	}
	owned := map[int]bool{}
	for i := range rows {
		switch rows[i].kind {
		case "step", "gen", "inst":
			rows[i].stop = true
			owned[rows[i].frame] = true
		}
	}
	for i := range rows {
		if rows[i].kind == "open" && !preview && !owned[i] {
			rows[i].stop = true
		}
	}
	return rows
}

// instanceState is an instance's word wherever it is drawn: the rollup
// counts only results, so a node in its box makes it running.
func instanceState(v *RunView, gen string, it pipeline.GenItem) string {
	scope := gen + "[" + it.ID + "]/"
	for _, run := range v.Running {
		if v.Live && strings.HasPrefix(run.Step, scope) {
			return "running"
		}
	}
	return statusWord(it.Status)
}

// instanceRows lists a generate's instances, one row per item.
func instanceRows(v *RunView, gen string) []frow {
	var out []frow
	for _, g := range v.Report.Generate {
		if g.Node != gen {
			continue
		}
		for _, it := range g.Items {
			scope := gen + "[" + it.ID + "]/"
			r := frow{kind: "inst", id: scope, sid: it.ID, name: it.ID, guard: sanitize(it.Title), status: instanceState(v, gen, it), dur: fmtDur(it.Duration), frame: -1, stop: true}
			out = append(out, r)
		}
	}
	return out
}

// flowRank orders a scope's items by longest dependency path, folded onto
// the items (a nested loop's nodes count for the loop).
func flowRank(ir *config.IR, scope string) map[string]int {
	fold := func(id string) string {
		if !strings.HasPrefix(id, scope) {
			return ""
		}
		rest := strings.TrimPrefix(id, scope)
		first, _, nested := strings.Cut(rest, "/")
		if nested {
			if name, _, ok := config.IterationOf(first); ok {
				return scope + name
			}
			return ""
		}
		return id
	}
	pred := map[string][]string{}
	var collect func(*config.IR)
	collect = func(g *config.IR) {
		for _, e := range g.Edges {
			a, b := fold(e.From), fold(e.To)
			if a != "" && b != "" && a != b {
				pred[b] = append(pred[b], a)
			}
		}
		for i := range g.Nodes {
			n := &g.Nodes[i]
			if n.Sub != nil {
				collect(n.Sub)
			}
			if n.When == nil {
				continue
			}
			b := fold(n.ID)
			for _, d := range n.When.Deps {
				if a := fold(d); a != "" && b != "" && a != b {
					pred[b] = append(pred[b], a)
				}
			}
		}
	}
	collect(ir)
	rank := map[string]int{}
	var rankOf func(string, int) int
	rankOf = func(id string, depth int) int {
		if r, ok := rank[id]; ok {
			return r
		}
		if depth > 64 {
			return 0
		}
		best := 0
		for _, p := range pred[id] {
			if r := rankOf(p, depth+1) + 1; r > best {
				best = r
			}
		}
		rank[id] = best
		return best
	}
	for id := range pred {
		rankOf(id, 0)
	}
	return rank
}

// itemsRow lists a generate's instances side by side, as cells.
func itemsRow(v *RunView, gen string, depth int) []frow {
	for _, g := range v.Report.Generate {
		if g.Node != gen {
			continue
		}
		var cells []string
		for _, it := range g.Items {
			cells = append(cells, "["+it.ID+" "+instanceState(v, gen, it)+"]")
		}
		if len(cells) == 0 {
			return nil
		}
		return []frow{{kind: "items", depth: depth, id: gen, cells: cells}}
	}
	return nil
}

var stepRef = regexp.MustCompile(`steps\["([^"]+)"\]`)

// guardCEL renders a node's guard for humans: step references become
// leaf names (steps["bead/review-cycle@1/review"].verdict -> review.verdict).
// The structure is read from iteration 1, which carries no loop gate, so
// the author's condition is shown whole — a leading !(…) is theirs.
func guardCEL(cel string) string {
	return leafCEL(strings.TrimSpace(cel))
}

// leafCEL rewrites steps["<id>"] references to the step's leaf name.
func leafCEL(cel string) string {
	return stepRef.ReplaceAllStringFunc(cel, func(m string) string {
		sub := stepRef.FindStringSubmatch(m)
		return leaf(sub[1])
	})
}

func scopeOf(id string) string {
	if i := strings.LastIndex(id, "/"); i >= 0 {
		return id[:i+1]
	}
	return ""
}

func lineByID(r *pipeline.RunReport, id string) (*pipeline.StepLine, bool) {
	for i := range r.Steps {
		if r.Steps[i].ID == id {
			return &r.Steps[i], true
		}
	}
	for _, g := range r.Generate {
		for _, it := range g.Items {
			for i := range it.Steps {
				if it.Steps[i].ID == id {
					return &it.Steps[i], true
				}
			}
		}
	}
	return nil, false
}

// flowPane renders the flow rows; the columns are measured over every
// iteration, so paging a loop never moves them.
func flowPane(st style, m *model, w, h int) []string {
	title := st.chrome("FLOW")
	if p := m.flowPath(); p != "" {
		title += "   " + st.ident(tail(p, w-8))
	}
	out := []string{title, st.rule(w)}
	rows := m.frows
	if len(rows) == 0 {
		return append(out, "  "+st.dim("nothing to show"))
	}
	avail := h - 2
	start := 0
	if m.fsel >= avail {
		start = m.fsel - avail + 1
	}
	g := st.gl()
	preview := m.preview || m.run == nil
	guides := m.termW > 0 && m.termW < layout.Tiers.Frames
	lead, ind, rind := 2, 3, 3 // the margin, a level's cells on the left and on the right
	if guides {
		lead, ind, rind = 0, 2, 0
	}
	maxDepth := 0
	for _, r := range rows {
		maxDepth = max(maxDepth, r.depth)
	}
	// the columns are as wide as what the pane shows; the status column
	// over every iteration, so paging never moves the durations
	nameW, statusW := 8, m.flowStatusW(rows)
	for _, r := range rows {
		if r.kind == "step" || r.kind == "gen" || r.kind == "inst" || r.kind == "sub" {
			nameW = max(nameW, vis(r.name)+2)
		}
	}
	// instance titles are one column: every title whole, or the column left out
	titleW := 0
	for _, r := range rows {
		if r.kind == "inst" || r.kind == "sub" {
			titleW = max(titleW, vis(r.guard))
		}
	}
	durW := layout.FlowDurW
	if preview {
		statusW, durW = 0, 21 // "p50 1m00s  p90 1m00s"
	}
	// a narrow pane gives up the durations first, then the names' tails
	room := (w - 1 - maxDepth*rind) - 1 - (lead + maxDepth*ind + 3)
	showDur := room-nameW >= statusW+durW || preview
	if !showDur {
		durW = 0
	}
	nameW = max(6, min(nameW, room-statusW-durW))
	col := lead + maxDepth*ind + 3 + nameW // the state column, one for the pane however deep the row
	var dec map[string][]string
	if !preview && m.run.IR != nil {
		dec = decisive(m.run.IR)
	}
	paged := m.pagedFrame()
	pclose := -1
	if paged >= 0 {
		pclose = closeOf(rows, paged)
	}
	inPaged := func(i, d int) bool { return paged >= 0 && i > paged && i < pclose && d == rows[paged].depth }
	bar := func(i, d int) string {
		if inPaged(i, d) {
			return st.accent(g.V)
		}
		return st.dim(g.V)
	}
	edge := func(i int, s string) string {
		if paged >= 0 && (i == paged || i == pclose) {
			return st.accent(s)
		}
		return st.dim(s)
	}
	for i := start; i < len(rows) && i-start < avail; i++ {
		r := rows[i]
		right := w - 1 - r.depth*rind
		left := strings.Repeat(" ", lead)
		for d := 0; d < r.depth; d++ {
			left += bar(i, d) + strings.Repeat(" ", ind-1)
		}
		var line string
		switch r.kind {
		case "open":
			mark := ""
			if g.Loop != "" {
				mark = g.Loop + " "
			}
			// the corner stays: the caption gives up its tail, a whole part at a time
			corner := g.TL + g.H + " "
			if guides {
				corner = g.TL + " "
			}
			capRoom := right - vis(left) - vis(corner) - vis(mark) - vis(r.name) - 2 - 3
			if i == m.fsel {
				capRoom -= 2
			}
			caption := ""
			for _, c := range []string{r.cap, strings.Split(r.cap, ",")[0], strings.Split(r.cap, " of ")[0]} {
				if vis(c) <= capRoom {
					caption = c
					break
				}
			}
			label := st.dim(mark) + st.ident(r.name)
			if caption != "" {
				label += "  " + caption
			}
			if i == m.fsel {
				label = st.plate(g.Ptr + " " + label)
			}
			gap := " "
			if i == m.fsel {
				gap = st.plateEnd()
			}
			line = left + edge(i, strings.TrimSuffix(corner, " ")) + gap + label
			if !guides {
				sep := " " // a plate's right end takes the cell of the space before the rule
				if i == m.fsel && st.color && g.PlateR != "" {
					sep = ""
				}
				fill := max(1, right-vis(line)-len(sep))
				line += sep + edge(i, strings.Repeat(g.H, fill)+g.TR)
			}
		case "close":
			verdict := ""
			if !preview {
				if fi := openOf(rows, i); fi >= 0 {
					verdict = untilOutcome(m, rows, fi)
				}
			}
			if guides {
				line = left + edge(i, g.BL)
				if verdict != "" && vis(line)+1+vis(verdict) <= w {
					line += " " + st.dim(verdict)
				}
				break
			}
			fill := right - vis(left) - 1
			if verdict == "" || fill < vis(verdict)+4 {
				line = left + edge(i, g.BL+strings.Repeat(g.H, max(1, fill))+g.BR)
			} else {
				line = left + edge(i, g.BL+g.H) + " " + st.dim(verdict) + " " + edge(i, strings.Repeat(g.H, fill-vis(verdict)-3)+g.BR)
			}
		case "items":
			line = left + "      " + st.dim(fitParts(r.cells, right-vis(left)-7, "  ")) // under the generate's name, inside its frames only
		default:
			sel := i == m.fsel
			name := st.ident(pad(trunc(r.name, nameW-1), nameW))
			if sel {
				line = left + " " + g.Ptr + " " + name
			} else {
				line = left + "   " + name
			}
			at := col
			if (r.kind == "inst" || r.kind == "sub") && titleW > 0 && vis(line)+titleW+2+statusW+durW < right {
				line += st.dim(pad(r.guard, titleW)) + "  "
				at = max(at, vis(line))
			}
			switch {
			case r.status != "":
				line = pad(line, at) + st.status(pad(r.status, statusW))
				if showDur {
					line += pad(r.dur, durW)
				}
			case r.dur != "":
				line = pad(line, at) + st.dim(pad(r.dur, durW)) // a preview's history
			}
			// the values that steer the run, each whole or not drawn
			if r.kind == "step" && !preview {
				var vals []string
				if n := lastAttempt(m.run.Replay, r.id); n > 1 {
					vals = append(vals, fmt.Sprintf("x%d", n))
				}
				if ln, ok := m.lineOf(r.id); ok {
					for _, k := range dec[iterationOne(r.id)] {
						if val, ok := ln.Outputs[k]; ok {
							vals = append(vals, k+"="+sanitize(fmt.Sprintf("%v", val)))
						}
					}
				}
				if len(vals) > 0 {
					at := max(col+statusW+durW, vis(strings.TrimRight(stripSGR(line), " "))+2)
					if f := fitParts(vals, right-1-at, " "); f != "" && !strings.HasPrefix(f, "+") {
						line = pad(line, at) + st.dim(f)
					}
				}
			}
			if sel {
				head, body := splitCells(line, vis(left))
				line = head + st.plateEnd() + st.plate(trimCells(strings.TrimPrefix(body, " ")))
			}
		}
		for d := r.depth; d > 0 && !guides; d-- {
			x := w - 1 - (d-1)*3
			if vis(line) < x {
				line = pad(line, x) + bar(i, d-1)
			}
		}
		out = append(out, line)
	}
	return out
}

// closeOf is the closing edge of the frame opened at row i.
func closeOf(rows []frow, i int) int {
	for j := i + 1; j < len(rows); j++ {
		if rows[j].kind == "close" && rows[j].depth == rows[i].depth && rows[j].id == rows[i].id {
			return j
		}
	}
	return len(rows)
}

// openOf is the opening edge of the frame closed at row i.
func openOf(rows []frow, i int) int {
	for j := i - 1; j >= 0; j-- {
		if rows[j].kind == "open" && rows[j].depth == rows[i].depth && rows[j].id == rows[i].id {
			return j
		}
	}
	return -1
}

var stepField = regexp.MustCompile(`steps\["([^"]+)"\]\.([A-Za-z_][A-Za-z0-9_]*)`)

var iterSeg = regexp.MustCompile(`@[0-9]+`)

// iterationOne is an id read in the structure: every iteration as the first.
func iterationOne(id string) string { return iterSeg.ReplaceAllString(id, "@1") }

// decisive lists the outputs a when or a loop's until reads, per step:
// the only values that explain why the run went the way it did.
func decisive(ir *config.IR) map[string][]string {
	out := map[string][]string{}
	seen := map[string]bool{}
	for _, n := range nodesOf(ir) {
		var cels []string
		if n.When != nil {
			cels = append(cels, n.When.CEL)
		}
		if n.Sel != nil && n.Sel.Exhausted != nil {
			cels = append(cels, n.Sel.Exhausted.CEL)
		}
		for _, cel := range cels {
			for _, mm := range stepField.FindAllStringSubmatch(cel, -1) {
				id := iterationOne(mm[1])
				if !seen[id+"."+mm[2]] {
					seen[id+"."+mm[2]] = true
					out[id] = append(out[id], mm[2])
				}
			}
		}
	}
	return out
}

// untilOutcome derives how the shown iteration ended: the journal records
// no until evaluation, only whether a later iteration ran.
func untilOutcome(m *model, rows []frow, fi int) string {
	f := rows[fi]
	if f.guard == "" || m.run == nil || f.iters == 0 {
		return ""
	}
	if f.iter < f.iters {
		return fmt.Sprintf("until did not hold: next @%d", f.iter+1)
	}
	if l := findLoop(m.run.Report.Loops, f.id); l != nil {
		switch {
		case l.Exhausted:
			return "until never held: exhausted"
		case l.Status == pipeline.StateOK && !m.loopRunning(f.id):
			return "until held: loop ended"
		}
	}
	return "until not evaluated yet"
}

// loopRunning is whether a node under the loop is in a box of a live run.
func (m *model) loopRunning(loop string) bool {
	if m.run == nil || !m.run.Live {
		return false
	}
	for _, r := range m.run.Running {
		if strings.HasPrefix(r.Step, loop+"@") {
			return true
		}
	}
	return false
}

func findLoop(ls []pipeline.LoopRollup, id string) *pipeline.LoopRollup {
	for i := range ls {
		if ls[i].Loop == id {
			return &ls[i]
		}
		for _, it := range ls[i].Iterations {
			if l := findLoop(it.Loops, id); l != nil {
				return l
			}
		}
	}
	return nil
}

// flowStatusW is the status column's width: the widest state any row on
// screen takes in any iteration, so paging never moves the columns.
func (m *model) flowStatusW(rows []frow) int {
	w := 0
	sids := map[string]bool{}
	for _, r := range rows {
		if r.status != "" {
			w = max(w, vis(r.status))
		}
		if r.kind == "step" || r.kind == "gen" {
			sids[iterationOne(r.id)] = true
		}
	}
	if m.run != nil && m.run.Report != nil {
		for _, ln := range m.run.Report.Steps {
			if sids[iterationOne(ln.ID)] && ln.Status != pipeline.StateAbsent {
				w = max(w, vis(statusWord(ln.Status)))
			}
		}
		if m.run.Live && len(m.run.Running) > 0 {
			w = max(w, vis("running"))
		}
	}
	return max(w, 2) + 3
}
