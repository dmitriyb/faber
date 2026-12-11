package tui

import (
	"testing"
	"time"

	"github.com/dmitriyb/faber/failure"
	"github.com/dmitriyb/faber/pipeline"
)

// Verifies 1d5d7c4db2fe (test_tui scenario 28, the timeline's follow).
func TestFollowTimelineWithoutBar(t *testing.T) {
	rp := &failure.Replay{Header: failure.Header{RunID: "r", Workflow: "epic", Started: t0}, Results: map[failure.Key]failure.ResultRecord{}}
	for i, step := range []string{"cycles@1/implement", "cycles@1/review_cycle@1/review", "cycles@2/implement"} {
		id := "epic/" + step
		s := t0.Add(time.Duration(i) * 2 * time.Minute)
		rp.Results[failure.Key{StepID: id, InputHash: "h"}] = failure.ResultRecord{StepID: id, InputHash: "h", Result: okRes(s, s.Add(time.Minute), `{}`)}
	}
	v := &RunView{ID: "r", Replay: rp, Report: &pipeline.RunReport{}}
	m := &model{st: style{}, now: func() time.Time { return fixed }, screen: "run", run: v, view: "timeline", open: map[string]bool{}, alerted: map[string]bool{}}
	m.tpath, m.tback, m.tsel = []string{"epic/cycles@1/"}, []int{0}, 1
	m.followTimeline("epic/cycles@2/merge")
	if len(m.tpath) != 0 || m.tsel != 1 {
		t.Errorf("no bar for the target: level %v cursor %d, want the top with cycles@2 selected", m.tpath, m.tsel)
	}
	m.tpath, m.tback, m.tsel = []string{"epic/cycles@2/"}, []int{1}, 0
	m.followTimeline("epic/elsewhere/x")
	if len(m.tpath) != 1 || m.tpath[0] != "epic/cycles@2/" || m.tsel != 0 {
		t.Errorf("no group holds the target: level %v cursor %d, want both untouched", m.tpath, m.tsel)
	}
}
