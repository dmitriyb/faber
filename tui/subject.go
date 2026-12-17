package tui

import (
	"os"
	"path/filepath"
	"time"

	"github.com/dmitriyb/faber/agent/contract"
	"github.com/dmitriyb/faber/pipeline"
)

// subjectCache keeps each attempt's subject by its events file's size and
// mtime, so labelling every iteration on every tick reads only what grew.
type subjectCache struct {
	entries map[string]subjectEntry
}

type subjectEntry struct {
	size  int64
	mtime time.Time
	s     contract.Subject
	ok    bool
}

func newSubjectCache() *subjectCache { return &subjectCache{entries: map[string]subjectEntry{}} }

func (c *subjectCache) get(path string) (contract.Subject, bool) {
	st, err := os.Stat(path)
	if err != nil {
		delete(c.entries, path)
		return contract.Subject{}, false
	}
	if e, ok := c.entries[path]; ok && e.size == st.Size() && e.mtime.Equal(st.ModTime()) {
		return e.s, e.ok
	}
	ev, err := contract.ReadEvents(path)
	if err != nil {
		return contract.Subject{}, false
	}
	s, ok := ev.Subject()
	c.entries[path] = subjectEntry{size: st.Size(), mtime: st.ModTime(), s: s, ok: ok}
	return s, ok
}

func (v *RunView) subject(id string) (contract.Subject, bool) {
	path := filepath.Join(pipeline.ResultDir(v.RunDir, id, lastAttempt(v.Replay, id)), contract.HooksEventsFile)
	if v.subjects == nil {
		v.subjects = newSubjectCache()
	}
	return v.subjects.get(path)
}

func (v *RunView) firstSubjectID(ids []string) string {
	for _, id := range ids {
		if s, ok := v.subject(id); ok && s.ID != "" {
			return s.ID
		}
	}
	return ""
}
