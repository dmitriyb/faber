package box

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dmitriyb/faber/agent/contract"
)

// frameLog is a concurrency-safe frame stream the box writes into, so a fake
// agent can read what was sent before it started.
type frameLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *frameLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

// files returns the file frames sent so far, by name, the latest body kept,
// and how many times each name was sent.
func (l *frameLog) files(t *testing.T) (map[string]string, map[string]int) {
	t.Helper()
	l.mu.Lock()
	raw := append([]byte(nil), l.buf.Bytes()...)
	l.mu.Unlock()
	h := &collect{bodies: map[string]string{}, count: map[string]int{}}
	if err := contract.ReadFrames(bytes.NewReader(raw), h); err != nil && !errors.Is(err, contract.ErrStreamUnterminated) {
		t.Fatalf("read frames: %v", err)
	}
	return h.bodies, h.count
}

type collect struct {
	bodies map[string]string
	count  map[string]int
}

func (c *collect) Frame(kind, name string, _ time.Time, body io.Reader, _ int64) error {
	b, err := io.ReadAll(body)
	if kind == contract.FrameFile {
		c.bodies[name] = string(b)
		c.count[name]++
	}
	return err
}

func (c *collect) Foreign([]byte) error { return nil }

const briefingFrame = "result/" + contract.ContextCopy

// Scenario 28. Verifies b880aa49b3b9: once the bundle loads, the box has
// sent CONTEXT.md, as the prelude left it, before the agent starts, and
// leaves no copy where the agent could rewrite it.
func TestBriefingReachesTheHostBeforeTheAgent(t *testing.T) {
	d := newTestDirs(t)
	fr := &fakeRunner{}
	ctxHook := writeHook(t, d, contract.HookContext)
	prelude := writeHook(t, d, contract.HookPrelude)
	stream := &frameLog{}
	var atAgent map[string]string
	fr.handle = func(spec CmdSpec, stream_ bool) (CmdResult, error) {
		switch spec.Argv[0] {
		case ctxHook:
			if err := os.WriteFile(filepath.Join(d.bundle, contract.ContextDoc), []byte("task body\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		case prelude:
			f, err := os.OpenFile(filepath.Join(d.bundle, contract.ContextDoc), os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			f.WriteString("prelude line\n")
			f.Close()
		case "agent-cli":
			atAgent, _ = stream.files(t)
			writeOutput(t, d, `{}`)
		}
		return CmdResult{}, nil
	}
	b := newTestBox(t, d, nil, fr)
	b.Frames = contract.NewFrameWriter(stream)
	if code := Main(context.Background(), b); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	want := "task body\nprelude line\n"
	if atAgent == nil {
		t.Fatal("the agent never ran")
	}
	if got, ok := atAgent[briefingFrame]; !ok || got != want {
		t.Fatalf("when the agent started the host held %q (sent: %v), want %q", got, ok, want)
	}
	if _, err := os.Stat(filepath.Join(d.result, filepath.FromSlash(contract.ContextCopy))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the briefing was put in the agent-writable result directory: %v", err)
	}
	if _, count := stream.files(t); count[briefingFrame] != 1 {
		t.Fatalf("briefing sent %d times before shipping, want 1", count[briefingFrame])
	}
}

// Verifies b880aa49b3b9: a skipped agent still had a briefing, and the host
// gets it; a halting prelude owes no bundle and sends none.
func TestBriefingOnSkipAndHalt(t *testing.T) {
	t.Run("skipped agent", func(t *testing.T) {
		d := newTestDirs(t)
		fr := &fakeRunner{}
		prelude := writeHook(t, d, contract.HookPrelude)
		postlude := writeHook(t, d, contract.HookPostlude)
		base := skipPreludeHandler(t, d, prelude, "1", false)
		fr.handle = func(spec CmdSpec, stream bool) (CmdResult, error) {
			if spec.Argv[0] == postlude {
				writeOutput(t, d, `{}`)
			}
			return base(spec, stream)
		}
		stream := &frameLog{}
		b := newTestBox(t, d, map[string]string{contract.EnvAgentOptional: "1"}, fr)
		b.Frames = contract.NewFrameWriter(stream)
		if code := Main(context.Background(), b); code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		if rec := readRecord(t, d); !rec.AgentSkipped {
			t.Fatalf("record = %+v, want agent_skipped", rec)
		}
		if bodies, _ := stream.files(t); bodies[briefingFrame] != "body\n" {
			t.Fatalf("briefing frame = %q, want the prelude's body", bodies[briefingFrame])
		}
	})
	t.Run("halting prelude", func(t *testing.T) {
		d := newTestDirs(t)
		fr := &fakeRunner{}
		prelude := writeHook(t, d, contract.HookPrelude)
		fr.handle = func(spec CmdSpec, stream bool) (CmdResult, error) {
			if spec.Argv[0] == prelude {
				os.WriteFile(filepath.Join(d.bundle, contract.ContextDoc), []byte("unused\n"), 0o644)
				os.WriteFile(filepath.Join(d.result, contract.HaltFile), []byte(`{"reason":"needs-triage"}`), 0o644)
			}
			return CmdResult{}, nil
		}
		stream := &frameLog{}
		b := newTestBox(t, d, nil, fr)
		b.Frames = contract.NewFrameWriter(stream)
		if code := Main(context.Background(), b); code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		if _, count := stream.files(t); count[briefingFrame] != 0 {
			t.Fatalf("a halting prelude sent a briefing %d times", count[briefingFrame])
		}
	})
}
