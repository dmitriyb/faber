//go:build linux || darwin

package infra

import (
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/dmitriyb/faber/config"
)

// Verifies 0acac696dcf1 (test_infra scenario 3): refused unopened, since
// reading a FIFO would block the build.
func TestSkillsRefuseFIFO(t *testing.T) {
	dir := writeSkill(t, t.TempDir(), map[string]string{"SKILL.md": "A"})
	fifo := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Skip("mkfifo unavailable:", err)
	}
	b := NewImageBuilder(&fakeDocker{}, &fakeNix{}, testPin(), "", testBox(t), testLogger())
	_, err := b.ImageTag("review", config.BuildDef{Packages: []string{"git"}}, ImageInputs{Skills: &config.ResolvedSkills{Sources: []config.SkillSource{{Name: "a", Dir: dir}}}})
	if err == nil || !contains(err.Error(), "templates.review.skills", fifo, "not a regular file") {
		t.Fatalf("FIFO in a skills tree: %v", err)
	}
}

func contains(s string, parts ...string) bool {
	for _, p := range parts {
		if !strings.Contains(s, p) {
			return false
		}
	}
	return true
}
