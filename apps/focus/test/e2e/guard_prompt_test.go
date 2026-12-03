package e2e

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// promptTimeout bounds how long a test waits for one prompt to appear or for
// the command to finish after the answer is sent.
const promptTimeout = 20 * time.Second

// TestGuardSparesConfirmationPrompts proves the bounded execution guard does
// not kill a command that is waiting for a human (kanban t_8b25250e SEC-1).
//
// The unit tests cover the timeout mechanics and the source scan in
// internal/cli covers the exemption list; this runs the real binary with a
// 1s guard bound, holds stdin open past the prompt for 3x the bound, and
// requires the command to still be waiting. Before `focus template delete`
// and `focus config reset` were exempted both aborted mid-prompt with
// "appears stalled" and exit 1. `focus remove` was already exempt and is the
// control.
func TestGuardSparesConfirmationPrompts(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs the real focus binary")
	}

	bin, _ := buildFocus(t)

	cases := []struct {
		name      string
		args      []string
		seed      func(t *testing.T, home string)
		cancelled string
	}{
		{
			name:      "template delete",
			args:      []string{"template", "delete", "guardprobe"},
			seed:      seedTemplate,
			cancelled: "Template deletion cancelled",
		},
		{
			name:      "config reset",
			args:      []string{"config", "reset"},
			cancelled: "Configuration reset cancelled",
		},
		{
			name:      "remove (control)",
			args:      []string{"remove", "ctl-task-1"},
			seed:      seedTask,
			cancelled: "Mission erasure cancelled",
		},
	}

	const bound = 1 * time.Second
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			if tc.seed != nil {
				tc.seed(t, home)
			}

			// 3x the guard bound: long enough for the guard to fire if the
			// command is not exempt, short enough to keep the suite quick.
			promptWait(t, bin, home, tc.args, bound, 3*bound, tc.cancelled)
		})
	}
}

// promptWait runs one command with the guard bound set to `bound`, waits for
// the y/N prompt, keeps stdin open for `hold`, and asserts the command is
// still waiting. It then answers "n" and requires the cancel message and a
// zero exit.
func promptWait(t *testing.T, bin, home string, args []string, bound, hold time.Duration, cancelled string) {
	t.Helper()

	env := append(smokeEnv(home), "FOCUS_COMMAND_TIMEOUT="+bound.String())
	cmd := exec.Command(bin, args...)
	cmd.Env = env
	out := &syncBuffer{}
	cmd.Stdout = out
	cmd.Stderr = out

	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", strings.Join(args, " "), err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	fail := func(format string, a ...any) {
		_ = cmd.Process.Kill()
		<-done
		t.Fatalf(format+"\n--- output ---\n%s", append(a, tail(out.String()))...)
	}

	// The command must reach its prompt.
	deadline := time.Now().Add(promptTimeout)
	for !strings.Contains(out.String(), "(y/N)") {
		select {
		case err := <-done:
			t.Fatalf("%s exited before reaching its confirmation prompt: %v\n--- output ---\n%s",
				strings.Join(args, " "), err, tail(out.String()))
		default:
		}
		if time.Now().After(deadline) {
			fail("%s did not show its confirmation prompt within %s", strings.Join(args, " "), promptTimeout)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// The guard must not fire while a human is still answering.
	select {
	case err := <-done:
		t.Fatalf("%s exited %v while waiting for an answer to its confirmation prompt;\n"+
			"the guard bound of %s killed it (add it to interactiveCommands)\n--- output ---\n%s",
			strings.Join(args, " "), err, bound, tail(out.String()))
	case <-time.After(hold):
	}
	if strings.Contains(out.String(), "appears stalled") {
		fail("%s reported a stall while waiting for an answer", strings.Join(args, " "))
	}

	// Answering must complete the command normally.
	if _, err := fmt.Fprint(stdin, "n\n"); err != nil {
		fail("answering the prompt: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			fail("%s exited with error %v after the answer was declined", strings.Join(args, " "), err)
		}
	case <-time.After(promptTimeout):
		fail("%s did not exit after the answer was declined", strings.Join(args, " "))
	}
	if !strings.Contains(out.String(), cancelled) {
		t.Fatalf("%s did not report the cancelled confirmation.\n--- output ---\n%s", strings.Join(args, " "), tail(out.String()))
	}
}

func seedTemplate(t *testing.T, home string) {
	t.Helper()
	focusDir := filepath.Join(home, ".focus")
	if err := os.MkdirAll(focusDir, 0o755); err != nil {
		t.Fatal(err)
	}
	templates := `[{"id":"tpl-guardprobe","name":"guardprobe","description":"guard probe","created_at":"2026-11-27T00:00:00Z","updated_at":"2026-11-27T00:00:00Z"}]`
	if err := os.WriteFile(filepath.Join(focusDir, "templates.json"), []byte(templates), 0o644); err != nil {
		t.Fatal(err)
	}
}

func seedTask(t *testing.T, home string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(home, ".focus"), 0o755); err != nil {
		t.Fatal(err)
	}
	tasks := `[{"id":"ctl-task-1","description":"control task","status":"pending"}]`
	if err := os.WriteFile(filepath.Join(home, ".focus", "tasks.json"), []byte(tasks), 0o600); err != nil {
		t.Fatal(err)
	}
}

// syncBuffer is a bytes.Buffer safe for a command's stdout and stderr.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}
