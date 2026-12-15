package apps

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"agentgo/internal/shellcmd"
)

// Supervisor starts the programs of process apps and keeps hold of them.
//
// It exists because a process app that only works while a person remembers to launch it by hand is not
// something an agent can build and then use: the loop "write it, start it, call it, fix it" has to close
// inside one conversation. What it does is deliberately small. It starts a program from a declaration,
// waits until the program answers, keeps the process tree so it can be stopped, and gives back the end of
// the log when something goes wrong. It does not restart, schedule or reconfigure anything: a program
// that dies is reported as dead, because silently resurrecting it would hide the bug that killed it.
type Supervisor struct {
	mu       sync.Mutex
	procs    map[string]*supervised
	starting map[string]bool
}

type supervised struct {
	name    string
	tree    shellcmd.ProcessTree
	pid     int
	url     string
	logPath string
	cmdline string
	started time.Time
	done    chan struct{}
	exitErr error // set before done is closed
}

// NewSupervisor returns an empty supervisor.
func NewSupervisor() *Supervisor {
	return &Supervisor{procs: map[string]*supervised{}, starting: map[string]bool{}}
}

// StartRequest is one program to start.
type StartRequest struct {
	Name    string
	BaseURL string
	// Health is the path polled until the program answers; empty falls back to "something accepts a
	// connection on the port".
	Health string
	Start  ProcessStart
	// LogPath receives the program's output. It is truncated on each start so a log always belongs to
	// one run.
	LogPath string
	// Ready bounds the wait for the program to answer. 0 means Start.ReadySeconds, then 20 seconds.
	Ready time.Duration
}

// StartOutcome says what Start did.
type StartOutcome struct {
	// State is "started", "already_running" (this supervisor already holds it), "adopted" (something
	// else already answers at the address, so nothing was started) or "occupied" (somebody else's program
	// holds the address, so nothing was started and nothing was adopted).
	State string
	// Occupant says whose program holds the address when State is "occupied".
	Occupant string
	PID      int
	URL      string
	LogPath  string
	// LogTail is the end of the program's output, for the model to read when the program is not behaving.
	LogTail string
	Waited  time.Duration
}

// Status describes a supervised program.
type Status struct {
	Running bool
	PID     int
	URL     string
	LogPath string
	Started time.Time
	// Exit says how a program that has stopped ended.
	Exit string
}

const defaultReady = 20 * time.Second

// Start launches the program of a process app and waits until it answers.
func (s *Supervisor) Start(ctx context.Context, req StartRequest) (StartOutcome, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return StartOutcome{}, fmt.Errorf("start: no app name")
	}
	host, port, err := loopbackAddress(req.BaseURL)
	if err != nil {
		return StartOutcome{}, fmt.Errorf("start %q: %w", name, err)
	}
	if len(req.Start.Command) == 0 {
		return StartOutcome{}, fmt.Errorf("start %q: the app declares no start command", name)
	}
	if info, err := os.Stat(req.Start.Dir); err != nil || !info.IsDir() {
		return StartOutcome{}, fmt.Errorf("start %q: working folder %q does not exist", name, req.Start.Dir)
	}
	base := strings.TrimRight(req.BaseURL, "/")
	healthURL := ""
	if h := strings.TrimSpace(req.Health); h != "" {
		healthURL = base + h
	}

	s.mu.Lock()
	if cur := s.procs[name]; cur != nil {
		select {
		case <-cur.done:
			delete(s.procs, name)
		default:
			s.mu.Unlock()
			return StartOutcome{State: "already_running", PID: cur.pid, URL: cur.url, LogPath: cur.logPath, LogTail: tailOf(cur.logPath)}, nil
		}
	}
	if s.starting[name] {
		s.mu.Unlock()
		return StartOutcome{}, fmt.Errorf("start %q: a start is already in progress", name)
	}
	s.starting[name] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.starting, name)
		s.mu.Unlock()
	}()

	// Something already answering at the address is not started again: a second instance would fail to
	// bind, and worse, would make the log of a healthy program look like a crash. When what answers is
	// somebody else's program it is not adopted either, because every call would then go to the wrong
	// program: the caller has to move this app to another port.
	if who := probeAddress(ctx, healthURL, host, port); who.Up || who.Listening {
		if who.foreignTo(name, req.Start.Dir) {
			return StartOutcome{State: "occupied", URL: base, Occupant: who.describe()}, nil
		}
		return StartOutcome{State: "adopted", URL: base}, nil
	}

	program, args, err := resolveProgram(req.Start.Dir, req.Start.Command)
	if err != nil {
		return StartOutcome{}, fmt.Errorf("start %q: %w", name, err)
	}
	if err := os.MkdirAll(filepath.Dir(req.LogPath), 0o755); err != nil {
		return StartOutcome{}, fmt.Errorf("start %q: log folder: %w", name, err)
	}
	logFile, err := os.OpenFile(req.LogPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return StartOutcome{}, fmt.Errorf("start %q: log file: %w", name, err)
	}
	defer logFile.Close() // the child holds its own handle; ours is only needed until it has started

	cmd := exec.Command(program, args...)
	cmd.Dir = req.Start.Dir
	cmd.Stdout, cmd.Stderr = logFile, logFile
	cmd.Env = childEnv(name, req.Start, port)
	tree, err := shellcmd.StartTreeWith(cmd, shellcmd.TreeOptions{})
	if err != nil {
		return StartOutcome{}, fmt.Errorf("start %q: %w", name, err)
	}
	proc := &supervised{
		name: name, tree: tree, pid: cmd.Process.Pid, url: base, logPath: req.LogPath,
		cmdline: req.Start.CommandLine(), started: time.Now(), done: make(chan struct{}),
	}
	go func() {
		proc.exitErr = tree.Wait()
		close(proc.done)
	}()

	ready := req.Ready
	if ready <= 0 && req.Start.ReadySeconds > 0 {
		ready = time.Duration(req.Start.ReadySeconds) * time.Second
	}
	if ready <= 0 {
		ready = defaultReady
	}
	began := time.Now()
	deadline := time.NewTimer(ready)
	defer deadline.Stop()
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-proc.done:
			return StartOutcome{}, fmt.Errorf("start %q: the program exited before it answered (%v).%s Its output:\n%s",
				name, describeExit(proc.exitErr), lostThePort(ctx, name, healthURL, host, port, req.Start.Dir), tailOf(req.LogPath))
		case <-ctx.Done():
			proc.tree.Kill()
			<-proc.done
			return StartOutcome{}, fmt.Errorf("start %q: cancelled while waiting for the program", name)
		case <-deadline.C:
			proc.tree.Kill()
			<-proc.done
			return StartOutcome{}, fmt.Errorf("start %q: nothing answered at %s within %s. The program must listen on the port given in the PORT environment variable (%s).%s Its output:\n%s",
				name, base, ready, port, lostThePort(ctx, name, healthURL, host, port, req.Start.Dir), tailOf(req.LogPath))
		case <-tick.C:
			// The answer has to be this program's: if the port was taken in the meantime, the other
			// program answering is not ours being ready.
			if who := probeAddress(ctx, healthURL, host, port); who.Up && !who.foreignTo(name, req.Start.Dir) {
				s.mu.Lock()
				s.procs[name] = proc
				s.mu.Unlock()
				return StartOutcome{State: "started", PID: proc.pid, URL: base, LogPath: req.LogPath, LogTail: tailOf(req.LogPath), Waited: time.Since(began)}, nil
			}
		}
	}
}

// Stop ends the program of an app and everything it started. It reports whether there was one.
func (s *Supervisor) Stop(name string) bool {
	s.mu.Lock()
	proc := s.procs[strings.TrimSpace(name)]
	delete(s.procs, strings.TrimSpace(name))
	s.mu.Unlock()
	if proc == nil {
		return false
	}
	proc.tree.Kill()
	select {
	case <-proc.done:
	case <-time.After(5 * time.Second):
	}
	return true
}

// StopAll ends every supervised program; it is what a shutting-down runtime calls so that nothing it
// started is left running behind it.
func (s *Supervisor) StopAll() {
	s.mu.Lock()
	names := make([]string, 0, len(s.procs))
	for name := range s.procs {
		names = append(names, name)
	}
	s.mu.Unlock()
	for _, name := range names {
		s.Stop(name)
	}
}

// Status reports on one program. A program this supervisor never started reports Running false.
func (s *Supervisor) Status(name string) Status {
	s.mu.Lock()
	proc := s.procs[strings.TrimSpace(name)]
	s.mu.Unlock()
	if proc == nil {
		return Status{}
	}
	st := Status{PID: proc.pid, URL: proc.url, LogPath: proc.logPath, Started: proc.started}
	select {
	case <-proc.done:
		st.Exit = describeExit(proc.exitErr)
	default:
		st.Running = true
	}
	return st
}

// loopbackAddress returns the host and port of a base URL, and refuses one that is not on this machine:
// a supervised program is by definition one that runs here, and a base URL pointing elsewhere would only
// make "started" mean nothing.
func loopbackAddress(base string) (host, port string, err error) {
	u, perr := url.Parse(strings.TrimSpace(base))
	if perr != nil || u.Host == "" {
		return "", "", fmt.Errorf("base_url %q is not a URL", base)
	}
	host, port = u.Hostname(), u.Port()
	if port == "" {
		return "", "", fmt.Errorf("base_url %q has no port; a local program needs one so it can be told which to listen on", base)
	}
	if host != "localhost" {
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			return "", "", fmt.Errorf("base_url host %q is not this machine; only a loopback address (127.0.0.1) can be started from here", host)
		}
	}
	return host, port, nil
}

// childEnv is the environment the program runs with: what this process has, the variables every
// declared program can count on, then what the declaration added.
func childEnv(name string, start ProcessStart, port string) []string {
	env := append([]string{}, os.Environ()...)
	set := map[string]string{
		"PORT":                    port,
		"AGENTGO_APP_NAME":        name,
		"AGENTGO_APP_DIR":         start.Dir,
		"PYTHONUNBUFFERED":        "1", // a log read after a crash must not be missing its last lines in a buffer
		"PYTHONIOENCODING":        "utf-8",
		"PYTHONDONTWRITEBYTECODE": "1",
	}
	for k, v := range start.Env {
		set[k] = v
	}
	for k, v := range set {
		env = append(env, k+"="+v)
	}
	return env
}

// resolveProgram finds the executable of a command. A name with a separator is a path, relative to the
// program's own folder; a bare name is looked up on PATH. python and python3 stand in for each other
// because which one exists depends on the machine, not on the program.
func resolveProgram(dir string, command []string) (string, []string, error) {
	program := strings.TrimSpace(command[0])
	args := append([]string{}, command[1:]...)
	if strings.ContainsAny(program, `\/`) {
		if !filepath.IsAbs(program) {
			program = filepath.Join(dir, program)
		}
		if _, err := os.Stat(program); err != nil {
			return "", nil, fmt.Errorf("program %q does not exist", program)
		}
		return program, args, nil
	}
	path, err := exec.LookPath(program)
	if err != nil {
		switch strings.ToLower(strings.TrimSuffix(program, ".exe")) {
		case "python", "python3":
			for _, alt := range []string{"python3", "python"} {
				if p, e := exec.LookPath(alt); e == nil {
					path, err = p, nil
					break
				}
			}
			if err != nil && runtime.GOOS == "windows" {
				if p, e := exec.LookPath("py"); e == nil {
					path, args, err = p, append([]string{"-3"}, args...), nil
				}
			}
		}
	}
	if err != nil {
		return "", nil, fmt.Errorf("program %q was not found on PATH; install it or put its full path in the start command", program)
	}
	if runtime.GOOS == "windows" && isStoreShim(path) {
		return "", nil, fmt.Errorf("%q resolves to the Microsoft Store shim (%s), which opens the Store instead of running Python; install Python, or use [\"py\", \"-3\", ...]", program, path)
	}
	return path, args, nil
}

func isStoreShim(path string) bool {
	p := strings.ToLower(filepath.ToSlash(path))
	return strings.Contains(p, "/microsoft/windowsapps/")
}

func describeExit(err error) string {
	if err == nil {
		return "exit status 0"
	}
	return err.Error()
}

// tailOf returns the last part of a log file, cut at a line start so the model is not handed half a line.
func tailOf(path string) string {
	const keep = 3000
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return "(no output)"
	}
	if len(data) > keep {
		data = data[len(data)-keep:]
		if i := strings.IndexByte(string(data), '\n'); i >= 0 && i+1 < len(data) {
			data = data[i+1:]
		}
	}
	return strings.ToValidUTF8(strings.TrimRight(string(data), "\r\n"), "?")
}
