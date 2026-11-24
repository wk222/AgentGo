package tools

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"agentgo/internal/governance"
)

func TestBlockedInteractive(t *testing.T) {
	for line, want := range map[string]string{
		"npm init":                    "",
		"winget install foo":          "",
		"cmd /c dir":                  "cmd",
		`C:\Windows\System32\cmd.exe`: "cmd",
		"powershell -NoProfile":       "powershell",
		"git status && bash":          "bash",
		"python -i":                   "python",
		"ssh host":                    "ssh",
		"echo hi | sh":                "sh",
		`"C:\Program Files\nodejs\node.exe" x.js`: "node",
	} {
		if got := blockedInteractive(line); got != want {
			t.Errorf("blockedInteractive(%q) = %q, want %q", line, got, want)
		}
	}
}

// sort reads standard input to its end on every platform, which makes it a small stand-in for "a program that
// takes its answers from standard input".
func TestShellSessionAnswersAndEnds(t *testing.T) {
	ctx := governance.WithSessionID(context.Background(), "conv-1")
	s, err := startShellSession(ctx, t.TempDir(), "sort")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.stop)
	s.settle(ctx, 300*time.Millisecond)
	if out := s.reply(""); !out.Running || out.ExitCode != nil {
		t.Fatalf("sort should be waiting for input: %+v", out)
	}
	for _, line := range []string{"pear\n", "apple\n", "fig\n"} {
		if _, err := s.stdin.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	_ = s.closeStdin()
	s.settle(ctx, 5*time.Second)
	out := s.reply("")
	if out.Running || out.ExitCode == nil || *out.ExitCode != 0 {
		t.Fatalf("sort should have ended cleanly: %+v", out)
	}
	got := strings.Fields(out.Output)
	if strings.Join(got, ",") != "apple,fig,pear" {
		t.Fatalf("output = %q", out.Output)
	}
	if again := s.reply(""); strings.TrimSpace(again.Output) != "" {
		t.Fatalf("output was returned twice: %q", again.Output)
	}
}

func TestShellSessionEndingUnattendedWakesTheConversation(t *testing.T) {
	var mu sync.Mutex
	var got []ShellSessionDone
	r := &Registry{}
	r.SetShellSessionDone(func(d ShellSessionDone) { mu.Lock(); got = append(got, d); mu.Unlock() })
	t.Cleanup(func() { r.SetShellSessionDone(nil) })

	ctx := governance.WithSessionID(context.Background(), "conv-2")
	s, err := startShellSession(ctx, t.TempDir(), "sort")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.stop)
	_, _ = s.stdin.Write([]byte("pear\nfig\n"))
	_ = s.closeStdin() // nobody is waiting on it: the program ends on its own

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 || got[0].SessionID != "conv-2" || got[0].Status != "completed" || !strings.Contains(got[0].Output, "fig") {
		t.Fatalf("done notice = %+v", got)
	}
}

func TestShellSessionBelongsToItsConversation(t *testing.T) {
	ctxA := governance.WithSessionID(context.Background(), "conv-A")
	s, err := startShellSession(ctxA, t.TempDir(), "sort")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.stop)
	if got, _ := shellSessionHub.get(governance.WithSessionID(context.Background(), "conv-B"), s.id); got != nil {
		t.Fatal("another conversation reached the session")
	}
	if got, _ := shellSessionHub.get(ctxA, s.id); got == nil {
		t.Fatal("the owner could not reach its own session")
	}
}

func TestShellSessionStopEndsTheProgramQuietly(t *testing.T) {
	var notified bool
	r := &Registry{}
	r.SetShellSessionDone(func(ShellSessionDone) { notified = true })
	t.Cleanup(func() { r.SetShellSessionDone(nil) })
	ctx := governance.WithSessionID(context.Background(), "conv-3")
	s, err := startShellSession(ctx, t.TempDir(), "sort")
	if err != nil {
		t.Fatal(err)
	}
	s.stop()
	s.settle(ctx, 3*time.Second)
	if out := s.reply(""); out.Running {
		t.Fatalf("still running after stop: %+v", out)
	}
	time.Sleep(100 * time.Millisecond)
	if notified {
		t.Fatal("a session the model stopped itself must not wake the conversation")
	}
}
