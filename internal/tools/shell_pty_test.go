package tools

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// A terminal session must actually behave like one: the program sees a TTY, its
// output reaches the session buffer, and the session ends through the same finish
// path as a pipe session.
func TestPTYSessionRunsAProgramAndCapturesOutput(t *testing.T) {
	if !ptySupported() {
		t.Skip("no terminal on this machine")
	}
	root := t.TempDir()
	ctx := context.Background()

	s, err := startPTYSession(ctx, root, "echo PTY_MARKER", 100, 30)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { s.stop() })

	// Wait for the marker to reach the buffer. The session ending and the reader
	// draining its last chunk are two different moments on a ConPTY: the pipe never
	// reports EOF, so the reader finishes only after the terminal is closed, which
	// happens after the process ends. So this waits on the buffer, not on `exited`.
	deadline := time.Now().Add(10 * time.Second)
	var out string
	for time.Now().Before(deadline) {
		s.mu.Lock()
		out = string(s.buf)
		s.mu.Unlock()
		if strings.Contains(out, "PTY_MARKER") {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("the program's output did not reach the session: %q", out)
}

// A terminal reports its size and can be resized, which is what a full-screen
// program needs. A pipe cannot do this, so it is the check that proves a terminal
// was really created.
func TestPTYSessionResizes(t *testing.T) {
	if !ptySupported() {
		t.Skip("no terminal on this machine")
	}
	s, err := startPTYSession(context.Background(), t.TempDir(), "echo x", 120, 40)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { s.stop() })

	if err := s.resizePTY(100, 30); err != nil {
		t.Fatalf("resize: %v", err)
	}
	s.mu.Lock()
	cols, rows := s.ptyCols, s.ptyRows
	s.mu.Unlock()
	if cols != 100 || rows != 30 {
		t.Fatalf("size = %dx%d, want 100x30", cols, rows)
	}
	if err := s.resizePTY(0, 10); err == nil {
		t.Error("a zero dimension should be refused")
	}
}

// Stopping a terminal session asks the child to exit; closing the terminal itself
// is covered by a separate check, because ClosePseudoConsole takes the host process
// down when it runs inside a `go test` binary (the console-control event reaches
// the test process). That is a property of go-pty on Windows, not of this session
// code, so the test asserts the part this package owns: stop() ends the session
// and its program really is gone from the OS afterwards.
func TestStopEndsAPTYSession(t *testing.T) {
	if !ptySupported() {
		t.Skip("no terminal on this machine")
	}
	s, err := startPTYSession(context.Background(), t.TempDir(), "ping -n 60 127.0.0.1", 80, 25)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	time.Sleep(300 * time.Millisecond)

	s.mu.Lock()
	proc := s.ptyProc
	s.mu.Unlock()
	if proc == nil {
		t.Fatal("a terminal session should hold its process")
	}
	pid := proc.Pid

	// The path a user takes: end the session, then check the OS agrees.
	s.stop()

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		exited := s.exited
		s.mu.Unlock()
		if exited {
			// Marked ended here is not enough: the program must be gone, or a
			// stopped session keeps a console nobody reads.
			if processAlive(pid) {
				t.Fatalf("session ended but process %d is still running", pid)
			}
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("stopping the session should end it")
}

// A terminal renders its screen and sends it on a little after the program wrote, so a session reported as
// ended the moment its program exits can hand the model a blank screen. Seen as a flaky
// TestPTYSessionRunsAProgramAndCapturesOutput: the clear-screen frames had arrived, the line `echo` printed
// had not. This is the check at the level the model sees it: whenever a session says it ended, what the
// program printed is already in it.
func TestAPTYSessionHasItsOutputByTheTimeItIsReportedEnded(t *testing.T) {
	if !ptySupported() {
		t.Skip("no terminal on this machine")
	}
	for i := 0; i < 6; i++ {
		marker := fmt.Sprintf("PTY_ORDER_%d", i)
		s, err := startPTYSession(context.Background(), t.TempDir(), "echo "+marker, 100, 30)
		if err != nil {
			t.Fatalf("start: %v", err)
		}
		t.Cleanup(func() { s.stop() })

		deadline := time.Now().Add(15 * time.Second)
		for {
			s.mu.Lock()
			ended, out := s.exited, string(s.buf)
			s.mu.Unlock()
			if ended {
				if !strings.Contains(out, marker) {
					t.Fatalf("round %d: the session was reported ended before its output arrived: %q", i, stripANSIString(out))
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("round %d: the session never ended", i)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
}

// settleSession is a session whose terminal last spoke at lastAt.
func settleSession(lastAt time.Time) *shellSession {
	return &shellSession{id: "pty-settle", lastAt: lastAt}
}

// settleTime runs settleOutput and says how long it took. It fails the test if the call does not return,
// so a settle that never gives up shows as a failure instead of a hung test run.
func settleTime(t *testing.T, s *shellSession, exitedAt time.Time, quiet, limit time.Duration) time.Duration {
	t.Helper()
	took := make(chan time.Duration, 1)
	start := time.Now()
	go func() {
		s.settleOutput(exitedAt, quiet, limit)
		took <- time.Since(start)
	}()
	select {
	case d := <-took:
		return d
	case <-time.After(limit + 10*time.Second):
		t.Fatal("settleOutput did not return")
		return 0
	}
}

// The terminal keeps talking after the program is gone: the end is reported only once it has gone quiet.
func TestSettleWaitsForTheTerminalToGoQuiet(t *testing.T) {
	const quiet = 400 * time.Millisecond
	const chunk = "frame\n"
	s := settleSession(time.Now())
	exitedAt := time.Now()

	writer := make(chan struct{})
	go func() {
		defer close(writer)
		for i := 0; i < 5; i++ {
			time.Sleep(20 * time.Millisecond)
			_, _ = s.Write([]byte(chunk))
		}
	}()
	settleTime(t, s, exitedAt, quiet, 10*time.Second)
	s.mu.Lock()
	arrived := s.total
	s.mu.Unlock()
	<-writer

	if want := int64(5 * len(chunk)); arrived != want {
		t.Fatalf("settled with %d of %d bytes in, while the terminal was still talking", arrived, want)
	}
}

// A terminal that has said nothing for a long time is not waited for.
func TestSettleDoesNotWaitForATerminalThatIsAlreadyQuiet(t *testing.T) {
	longAgo := time.Now().Add(-time.Minute)
	s := settleSession(longAgo)
	if took := settleTime(t, s, longAgo, 5*time.Second, 10*time.Second); took > time.Second {
		t.Fatalf("waited %v for a terminal that had been quiet for a minute", took)
	}
}

// The quiet period counts from the program's exit, not from its last output. A program that printed a
// minute ago and exits now leaves the terminal with a last frame still to send, and it has not been quiet
// since the program went away.
func TestSettleCountsFromTheProgramsExit(t *testing.T) {
	const quiet = 300 * time.Millisecond
	s := settleSession(time.Now().Add(-time.Minute))
	if took := settleTime(t, s, time.Now(), quiet, 10*time.Second); took < quiet*9/10 {
		t.Fatalf("returned after %v, before the terminal had been quiet for %v since the program exited", took, quiet)
	}
}

// Something that never stops printing cannot hold the session open for good.
func TestSettleGivesUpOnATerminalThatNeverStops(t *testing.T) {
	const quiet, limit = 300 * time.Millisecond, 600 * time.Millisecond
	s := settleSession(time.Now())

	stop := make(chan struct{})
	defer close(stop)
	go func() {
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				_, _ = s.Write([]byte("."))
			}
		}
	}()
	if took := settleTime(t, s, time.Now(), quiet, limit); took < limit*9/10 {
		t.Fatalf("returned after %v, well before the limit %v, while the terminal was still printing", took, limit)
	}
}

// Resizing a pipe session says so instead of pretending.
func TestResizingAPipeSessionFails(t *testing.T) {
	s := &shellSession{id: "pipe-1"}
	if err := s.resizePTY(80, 24); err == nil {
		t.Fatal("a session without a terminal cannot be resized")
	}
}
