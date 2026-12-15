package tools

// A real terminal for programs that insist on one.
//
// shell_start gives a program pipes, and its own description says so: a program
// that switches the console to raw mode, draws a full-screen interface, or reads a
// password without echo does not work through a pipe. `winget install` asking a
// question, a wizard redrawing its progress, an ssh-like prompt — all of them want
// a terminal (a TTY), not two pipes.
//
// This file starts the same kind of session over a pty, so those programs get a
// terminal. Nothing else changes: the session appears in the same hub, is answered
// with the same shell_input, read with shell_read and ended with shell_stop. The
// only difference is what the program sees on the other end.
//
// Reached with shell_start pty=true; the pipe path stays the default because it is
// simpler and most programs do not need a terminal.
//
// Verified on this Windows build: go-pty's ConPTY path reports its terminal size,
// streams the console capability handshake (\x1b[?9001h …), sets the window title,
// and delivers the program's output — i.e. it is a real ConPTY, not a pipe in
// disguise.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aymanbagabas/go-pty"

	"agentgo/internal/governance"
	"agentgo/internal/shellcmd"
)

// ptySupported reports whether this build can create a terminal. go-pty has a
// Windows (ConPTY) and a Unix implementation; the other platforms get an error
// rather than a silent fall back to pipes, because a caller that asked for a
// terminal and got a pipe would see the program misbehave for no visible reason.
func ptySupported() bool {
	p, err := pty.New()
	if err != nil {
		return false
	}
	_ = p.Close()
	return true
}

// startPTYSession starts command on a new terminal. It mirrors startShellSession:
// same hub, same limits, same idle timer, same owner check.
func startPTYSession(ctx context.Context, root, command string, cols, rows int) (*shellSession, error) {
	h := shellSessionHub
	h.mu.Lock()
	if h.live() >= maxShellSessions {
		h.mu.Unlock()
		return nil, fmt.Errorf("%d interactive sessions are already running; end one with shell_stop first", maxShellSessions)
	}
	for k, old := range h.byID {
		old.mu.Lock()
		gone := old.exited && time.Since(old.lastAt) > time.Hour
		old.mu.Unlock()
		if gone {
			delete(h.byID, k)
		}
	}
	h.seq++
	id := fmt.Sprintf("pty-%d", h.seq)
	h.mu.Unlock()

	p, err := pty.New()
	if err != nil {
		return nil, fmt.Errorf("this machine cannot open a terminal: %w", err)
	}
	if cols <= 0 {
		cols = 120
	}
	if rows <= 0 {
		rows = 40
	}
	_ = p.Resize(cols, rows)

	// The command runs through the platform shell so a quoted argument list works
	// the same way it does for execute_bash.
	cmd := p.Command(shellExecutable(), shellArguments(command)...)
	cmd.Dir = root
	if cmd.Env == nil {
		cmd.Env = shellcmd.WithUTF8Env(os.Environ())
	}
	setPTYProcessGroup(cmd)

	s := &shellSession{
		id: id, command: command, owner: governance.SessionIDFromContext(ctx),
		started: time.Now(), lastAt: time.Now(),
	}
	// A terminal is one stream, not two: reading and writing both go through p.
	s.stdin = p
	s.closeStdin = p.Close

	if err := cmd.Start(); err != nil {
		_ = p.Close()
		return nil, fmt.Errorf("cannot start %q in a terminal: %w", command, err)
	}
	s.pty = p
	s.ptyProc = cmd.Process
	s.ptyCols, s.ptyRows = cols, rows

	// Drain the terminal into the session buffer until it closes. A pty does not
	// reach EOF while the program is attached, so this ends on error/close rather
	// than on a marker.
	go func() {
		buf := make([]byte, 4096)
		for {
			n, rerr := p.Read(buf)
			if n > 0 {
				_, _ = s.Write(buf[:n])
			}
			if rerr != nil {
				return
			}
		}
	}()

	s.idle = time.AfterFunc(shellSessionIdle, s.stop)
	h.mu.Lock()
	h.byID[id] = s
	h.mu.Unlock()

	// The wait result goes through the same finish() the pipe path uses, so a
	// terminal session reports its end exactly like any other (status, exit code,
	// and the unattended-end notification).
	//
	// Ordering matters and is not obvious. A ConPTY's output pipe never reports EOF:
	// after the program exits, a reader still blocks in Read, forever. The only way
	// to release it is to close the terminal, and the only safe moment to close the
	// terminal is after the program is gone — closing it while the program still
	// runs delivers a console-control event to a live process, which took the whole
	// host down under `go test`. So: wait for the program, mark the session ended,
	// then close the terminal so the reader can return.
	go func() {
		werr := cmd.Wait()
		exitedAt := time.Now()
		// The process id is the system's again from here on. stop() must not aim taskkill at it during the
		// moments below, when the session still looks alive.
		s.mu.Lock()
		s.ptyProc = nil
		s.mu.Unlock()
		// The terminal may still be showing the program's last words. Report the end, and close the
		// terminal, only once it has finished.
		s.settleOutput(exitedAt, ptySettleQuiet, ptySettleMax)
		s.finish(werr)
		_ = p.Close()
	}()
	return s, nil
}

const (
	// ptySettleQuiet is how long a terminal has to say nothing, counted from the program's exit at the
	// earliest, before its output is taken to be complete.
	ptySettleQuiet = 300 * time.Millisecond
	// ptySettleMax bounds the wait, so something that keeps printing after the program is gone cannot hold
	// the session open.
	ptySettleMax = 2 * time.Second
)

// settleOutput waits for a terminal to finish showing what its program printed.
//
// A ConPTY renders the screen and sends it on in frames of its own, a little after the program wrote. The
// program can therefore be gone while its last line is still on the way, and closing the terminal at that
// moment throws the line away: the model is told the command completed and is shown a blank screen. (Seen
// as a flaky test: the clear-screen frames had arrived, the line `echo` printed had not.) The pipe has no
// end-of-output marker to wait for, so this waits until the terminal has been silent for quiet, and gives
// up after max.
func (s *shellSession) settleOutput(exitedAt time.Time, quiet, max time.Duration) {
	deadline := exitedAt.Add(max)
	for {
		s.mu.Lock()
		last := s.lastAt
		s.mu.Unlock()
		if last.Before(exitedAt) {
			last = exitedAt
		}
		now := time.Now()
		if now.Sub(last) >= quiet || !now.Before(deadline) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// resizePTY changes the terminal size, which a full-screen program needs in order
// to lay itself out.
func (s *shellSession) resizePTY(cols, rows int) error {
	if s == nil || s.pty == nil {
		return fmt.Errorf("this session is not a terminal")
	}
	if cols <= 0 || rows <= 0 {
		return fmt.Errorf("cols and rows must both be positive")
	}
	if err := s.pty.Resize(cols, rows); err != nil {
		return err
	}
	s.mu.Lock()
	s.ptyCols, s.ptyRows = cols, rows
	s.mu.Unlock()
	return nil
}

// shellExecutable and shellArguments pick the platform shell for a terminal
// command line. Windows uses cmd /c so the quoting matches execute_bash; elsewhere
// /bin/sh -c does.
//
// The shell is resolved to an absolute path on purpose: go-pty starts the program
// with the session's cwd, and a bare "cmd.exe" is then looked up relative to that
// directory rather than on PATH, which fails with "file does not exist" for every
// workspace that has no cmd.exe in it.
func shellExecutable() string {
	if strings.EqualFold(os.Getenv("OS"), "Windows_NT") {
		if root := os.Getenv("SystemRoot"); root != "" {
			return filepath.Join(root, "System32", "cmd.exe")
		}
		if comspec := os.Getenv("COMSPEC"); comspec != "" {
			return comspec
		}
		return "cmd.exe"
	}
	return "/bin/sh"
}

func shellArguments(command string) []string {
	if strings.EqualFold(os.Getenv("OS"), "Windows_NT") {
		return []string{"/c", command}
	}
	return []string{"-c", command}
}
