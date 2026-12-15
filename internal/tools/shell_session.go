package tools

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/aymanbagabas/go-pty"
	"github.com/cloudwego/eino/components/tool/utils"

	"agentgo/internal/governance"
	"agentgo/internal/shellcmd"
)

// Interactive commands: an installer that asks "continue? [y/N]", a wizard that wants a name, a prompt that waits for
// a line. execute_bash runs a command to the end and cannot answer; shell_start keeps the process alive with its input
// open, shell_input answers it, shell_read looks again, shell_stop ends it.
//
// This is a pipe, not a terminal. Programs that read their answers from standard input work; programs that insist on a
// real terminal (full-screen editors, ssh password prompts, anything that switches the console to raw mode) will not
// show their prompts or may refuse to run, and the tool says so instead of pretending.
//
// Governance: shell_start is host execution exactly like execute_bash (always asks, same destructive-command checks).
// Because the input of a running program is a command channel, shells, interpreters and remote-login programs cannot be
// started this way; the model uses execute_bash for scripts. shell_input only reaches sessions of the same conversation.

const (
	maxShellSessions     = 6                // live sessions at once, process-wide
	shellSessionIdle     = 30 * time.Minute // a session nobody touches for this long is ended
	shellSessionKeep     = 1 << 20          // output kept per session (tail)
	shellReplyCap        = 24000            // characters returned by one call
	shellQuietDefault    = 600 * time.Millisecond
	shellWaitDefaultMS   = 3000
	shellWaitMaxMS       = 30000
	shellDonePreviewSize = 6000
)

// ShellSessionDone describes an interactive command that ended while no call was waiting on it.
type ShellSessionDone struct {
	SessionID string // the conversation that started it
	ID        string
	Command   string
	Status    string // completed, failed, canceled
	ExitCode  int
	Output    string
}

// SetShellSessionDone sets who is told when an interactive command ends unattended, so the conversation can continue.
func (r *Registry) SetShellSessionDone(fn func(ShellSessionDone)) {
	if r == nil {
		return
	}
	shellSessionHub.mu.Lock()
	shellSessionHub.onDone = fn
	shellSessionHub.mu.Unlock()
}

var interactiveBlocked = map[string]bool{
	"cmd": true, "powershell": true, "pwsh": true, "bash": true, "sh": true, "zsh": true, "fish": true, "dash": true,
	"wsl": true, "python": true, "python3": true, "py": true, "node": true, "deno": true, "bun": true, "ruby": true,
	"irb": true, "perl": true, "php": true, "lua": true, "rscript": true, "ssh": true, "telnet": true, "ftp": true,
	"sftp": true, "nc": true, "ncat": true, "netcat": true, "sudo": true, "su": true, "runas": true, "eval": true,
}

// blockedInteractive names the shell or interpreter in a command line, "" when there is none.
func blockedInteractive(line string) string {
	for _, tok := range strings.FieldsFunc(line, func(r rune) bool {
		return strings.ContainsRune(" \t\r\n&|;()<>\"'`^", r)
	}) {
		w := strings.ToLower(tok)
		if i := strings.LastIndexAny(w, `/\`); i >= 0 {
			w = w[i+1:]
		}
		w = strings.TrimSuffix(w, ".exe")
		if interactiveBlocked[w] {
			return w
		}
	}
	return ""
}

type shellSession struct {
	id, command, owner string
	started            time.Time
	stdin              interface{ Write([]byte) (int, error) }
	closeStdin         func() error
	tree               shellcmd.ProcessTree
	// pty is set instead of tree when the session runs on a real terminal
	// (shell_pty.go): the terminal is the process's stdin and stdout, so there is
	// no process tree wrapper and no separate stdin pipe.
	pty     pty.Pty
	ptyProc *os.Process
	ptyCols int
	ptyRows int

	mu       sync.Mutex
	buf      []byte // tail of the output
	total    int64  // bytes ever written
	dropped  int64  // bytes cut from the front of buf
	readPos  int64  // absolute offset the model has been given
	lastAt   time.Time
	exited   bool
	exitCode int
	stopped  bool
	attended int // calls currently waiting on this session
	idle     *time.Timer
}

func (s *shellSession) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.buf = append(s.buf, p...)
	s.total += int64(len(p))
	s.lastAt = time.Now()
	if over := len(s.buf) - shellSessionKeep; over > 0 {
		s.buf = append([]byte(nil), s.buf[over:]...)
		s.dropped += int64(over)
	}
	return len(p), nil
}

// unread returns the output the model has not seen yet and marks it seen.
func (s *shellSession) unread() (text string, skipped int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	from := s.readPos - s.dropped
	if from < 0 {
		skipped = -from
		from = 0
	}
	text = string(s.buf[from:])
	s.readPos = s.total
	return text, skipped
}

type shellHub struct {
	mu     sync.Mutex
	byID   map[string]*shellSession
	seq    int
	onDone func(ShellSessionDone)
}

var shellSessionHub = &shellHub{byID: map[string]*shellSession{}}

func (h *shellHub) live() int {
	n := 0
	for _, s := range h.byID {
		s.mu.Lock()
		if !s.exited {
			n++
		}
		s.mu.Unlock()
	}
	return n
}

func (h *shellHub) get(ctx context.Context, id string) (*shellSession, string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.byID[strings.TrimSpace(id)]
	if s == nil {
		return nil, fmt.Sprintf("no interactive session %q (it may have ended long ago); start one with shell_start", id)
	}
	if owner := governance.SessionIDFromContext(ctx); s.owner != "" && owner != s.owner {
		return nil, "that session belongs to another conversation"
	}
	return s, ""
}

type shellStartInput struct {
	Command string `json:"command" jsonschema:"required,description=Program and arguments to start, for example 'npm init' or 'winget install foo'. Not a shell or interpreter (cmd powershell bash python node ssh ...): use execute_bash for scripts."`
	WaitMS  int    `json:"wait_ms,omitempty" jsonschema:"description=How long to wait for the first output in milliseconds (default 3000 max 30000). Returns earlier once the output goes quiet."`
	PTY     bool   `json:"pty,omitempty" jsonschema:"description=Give the program a real terminal instead of pipes. Needed for full-screen interfaces, raw mode, or a prompt that hides what you type; most programs do not need it."`
	Cols    int    `json:"cols,omitempty" jsonschema:"description=pty only: terminal width in columns (default 120)"`
	Rows    int    `json:"rows,omitempty" jsonschema:"description=pty only: terminal height in rows (default 40)"`
}

type shellInputInput struct {
	SessionID  string `json:"session_id" jsonschema:"required,description=The session_id returned by shell_start"`
	Input      string `json:"input,omitempty" jsonschema:"description=Text to type into the program. A line break is added unless no_enter is set."`
	NoEnter    bool   `json:"no_enter,omitempty" jsonschema:"description=Do not add a line break after the input"`
	CloseInput bool   `json:"close_input,omitempty" jsonschema:"description=Close the program's input afterwards (end of input), for programs that read until it ends"`
	WaitMS     int    `json:"wait_ms,omitempty" jsonschema:"description=How long to wait for the program to react in milliseconds (default 3000 max 30000)"`
}

type shellReadInput struct {
	SessionID string `json:"session_id,omitempty" jsonschema:"description=Session to look at; empty lists this conversation's sessions"`
	WaitMS    int    `json:"wait_ms,omitempty" jsonschema:"description=How long to wait for new output in milliseconds (default 3000 max 30000)"`
}

type shellStopInput struct {
	SessionID string `json:"session_id" jsonschema:"required,description=Session to end"`
}

type shellSessionInfo struct {
	SessionID string `json:"session_id"`
	Command   string `json:"command"`
	Running   bool   `json:"running"`
	AgeSec    int    `json:"age_seconds"`
}

type shellSessionOutput struct {
	SessionID       string             `json:"session_id,omitempty"`
	Output          string             `json:"output"`
	Running         bool               `json:"running"`
	ExitCode        *int               `json:"exit_code,omitempty"`
	WaitingForInput bool               `json:"waiting_for_input,omitempty"`
	Message         string             `json:"message,omitempty"`
	Sessions        []shellSessionInfo `json:"sessions,omitempty"`
}

func waitMS(ms int) time.Duration {
	if ms <= 0 {
		ms = shellWaitDefaultMS
	}
	return time.Duration(min(ms, shellWaitMaxMS)) * time.Millisecond
}

// settle waits until the program has reacted: it ended, or it produced output and then went quiet, or max ran out.
func (s *shellSession) settle(ctx context.Context, max time.Duration) {
	s.mu.Lock()
	s.attended++
	startTotal := s.total
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.attended--
		s.mu.Unlock()
	}()
	deadline := time.Now().Add(max)
	tick := time.NewTicker(40 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		s.mu.Lock()
		done := s.exited
		got := s.total > startTotal
		quiet := time.Since(s.lastAt) >= shellQuietDefault
		s.mu.Unlock()
		if done || (got && quiet) || time.Now().After(deadline) {
			return
		}
	}
}

func (s *shellSession) reply(withMessage string) shellSessionOutput {
	text, skipped := s.unread()
	clean := stripANSIString(text)
	r := []rune(clean)
	trimmed := false
	if len(r) > shellReplyCap {
		clean, trimmed = "…"+string(r[len(r)-shellReplyCap:]), true
	}
	s.mu.Lock()
	out := shellSessionOutput{SessionID: s.id, Output: clean, Running: !s.exited}
	if s.exited {
		code := s.exitCode
		out.ExitCode = &code
	} else if strings.TrimSpace(clean) != "" && !strings.HasSuffix(clean, "\n") && !strings.HasSuffix(clean, "\r") {
		// The last line has no line break yet: a prompt waiting for an answer looks exactly like that.
		out.WaitingForInput = true
	}
	s.mu.Unlock()
	msgs := []string{}
	if withMessage != "" {
		msgs = append(msgs, withMessage)
	}
	if skipped > 0 || trimmed {
		msgs = append(msgs, "Earlier output was cut; only the most recent part is shown.")
	}
	if out.Running && strings.TrimSpace(clean) == "" {
		msgs = append(msgs, "No new output yet. The program may still be working, or it may be waiting without printing a prompt (it only sees a pipe, not a terminal).")
	}
	out.Message = strings.Join(msgs, " ")
	return out
}

func (s *shellSession) finish(err error) {
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			code = 1
		}
	}
	s.mu.Lock()
	s.exited, s.exitCode = true, code
	attended, stopped := s.attended > 0, s.stopped
	owner, id, command := s.owner, s.id, s.command
	if s.idle != nil {
		s.idle.Stop()
	}
	s.mu.Unlock()
	if attended || stopped || owner == "" {
		return // a call is waiting and will report the end itself, or it was stopped on purpose
	}
	shellSessionHub.mu.Lock()
	fn := shellSessionHub.onDone
	shellSessionHub.mu.Unlock()
	if fn == nil {
		return
	}
	status := "completed"
	if code != 0 {
		status = "failed"
	}
	s.mu.Lock()
	tail := stripANSIString(string(s.buf))
	s.mu.Unlock()
	fn(ShellSessionDone{SessionID: owner, ID: id, Command: command, Status: status, ExitCode: code, Output: tailRunesTools(tail, shellDonePreviewSize)})
}

func tailRunesTools(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return "…" + string(r[len(r)-n:])
}

func (s *shellSession) touch() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.idle != nil && !s.exited {
		s.idle.Reset(shellSessionIdle)
	}
}

func (s *shellSession) stop() {
	s.mu.Lock()
	s.stopped = true
	done := s.exited
	proc := s.ptyProc
	s.mu.Unlock()
	if done {
		return
	}
	// A terminal session has no shellcmd process tree, so ending it needs its own
	// tree kill: killing the direct child leaves whatever that child started
	// running. Measured: stopping a `cmd /c more` session killed cmd.exe and left
	// `more` alive, still attached to a console nobody was reading.
	//
	// The terminal itself is NOT closed here: closing a ConPTY while its program is
	// attached delivers a console-control event that took the whole host down under
	// `go test`. The wait goroutine closes it once the program is gone, which is
	// also what releases the blocked reader.
	if proc != nil {
		killPTYTree(proc)
		return
	}
	if s.tree != nil {
		s.tree.Kill()
	}
}

func startShellSession(ctx context.Context, root, command string) (*shellSession, error) {
	h := shellSessionHub
	h.mu.Lock()
	if h.live() >= maxShellSessions {
		h.mu.Unlock()
		return nil, fmt.Errorf("%d interactive sessions are already running; end one with shell_stop first", maxShellSessions)
	}
	for k, old := range h.byID { // ended sessions are kept for an hour so their last output can still be read
		old.mu.Lock()
		gone := old.exited && time.Since(old.lastAt) > time.Hour
		old.mu.Unlock()
		if gone {
			delete(h.byID, k)
		}
	}
	h.seq++
	id := fmt.Sprintf("sh-%d", h.seq)
	h.mu.Unlock()

	cmd := shellcmd.Command(context.Background(), command)
	cmd.Dir = root
	s := &shellSession{id: id, command: command, owner: governance.SessionIDFromContext(ctx), started: time.Now(), lastAt: time.Now()}
	cmd.Stdout, cmd.Stderr = s, s
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	s.stdin, s.closeStdin = in, in.Close
	tree, err := shellcmd.StartTree(cmd)
	if err != nil {
		return nil, err
	}
	s.tree = tree
	s.idle = time.AfterFunc(shellSessionIdle, s.stop)
	h.mu.Lock()
	h.byID[id] = s
	h.mu.Unlock()
	go func() { s.finish(tree.Wait()) }()
	return s, nil
}

// RegisterShellSessionTools adds shell_start, shell_input, shell_read and shell_stop. root gives the workspace folder
// commands start in.
func RegisterShellSessionTools(r *Registry, root func() string) error {
	start, err := utils.InferTool("shell_start",
		"Start a command that asks questions while it runs (an installer's [y/N], a wizard, a prompt) and keep it alive so you can answer. "+
			"Returns its output so far and a session_id; answer with shell_input, look again with shell_read, end it with shell_stop. "+
			"A program that needs a real terminal (full-screen interface, raw mode, a password prompt that hides typing) reports weird output or exits early: "+
			"start it again with pty true to give it a terminal instead of pipes. "+
			"Shells, interpreters and remote-login programs are refused (use execute_bash for scripts). "+
			"HIGH RISK — requires user approval, like execute_bash.",
		func(ctx context.Context, in shellStartInput) (shellSessionOutput, error) {
			command := strings.TrimSpace(in.Command)
			if command == "" {
				return shellSessionOutput{}, fmt.Errorf("empty command")
			}
			if w := blockedInteractive(command); w != "" {
				return shellSessionOutput{}, fmt.Errorf("%q cannot be started as an interactive session because what is typed into it would run unchecked; use execute_bash for scripts", w)
			}
			var (
				s   *shellSession
				err error
			)
			if in.PTY {
				// A caller that asked for a terminal must not silently get pipes: a
				// program misbehaving on a pipe looks like the program's fault.
				if !ptySupported() {
					return shellSessionOutput{}, fmt.Errorf("this machine cannot open a terminal (pty is unavailable here); start it without pty and expect a pipe")
				}
				s, err = startPTYSession(ctx, root(), command, in.Cols, in.Rows)
			} else {
				s, err = startShellSession(ctx, root(), command)
			}
			if err != nil {
				return shellSessionOutput{}, err
			}
			s.settle(ctx, waitMS(in.WaitMS))
			return s.reply("Started. Answer with shell_input using this session_id."), nil
		})
	if err != nil {
		return err
	}
	input, err := utils.InferTool("shell_input",
		"Type into a program started with shell_start (adds Enter unless no_enter) and return how it reacted. "+
			"Look at 'waiting_for_input' and the output before answering the next question; do not guess answers to prompts about money, deletion or credentials — ask the user.",
		func(ctx context.Context, in shellInputInput) (shellSessionOutput, error) {
			s, msg := shellSessionHub.get(ctx, in.SessionID)
			if s == nil {
				return shellSessionOutput{}, fmt.Errorf("%s", msg)
			}
			s.touch()
			s.mu.Lock()
			done := s.exited
			s.mu.Unlock()
			if done {
				return s.reply("The program has already ended."), nil
			}
			text := in.Input
			if !in.NoEnter && (text != "" || !in.CloseInput) {
				text += "\n"
			}
			if text != "" {
				if _, err := s.stdin.Write([]byte(text)); err != nil {
					return s.reply("The program no longer accepts input (" + err.Error() + ")."), nil
				}
			}
			if in.CloseInput && s.closeStdin != nil {
				_ = s.closeStdin()
			}
			s.settle(ctx, waitMS(in.WaitMS))
			return s.reply(""), nil
		})
	if err != nil {
		return err
	}
	read, err := utils.InferTool("shell_read",
		"Read the new output of a program started with shell_start, waiting a moment for it. With no session_id, lists this conversation's interactive sessions.",
		func(ctx context.Context, in shellReadInput) (shellSessionOutput, error) {
			if strings.TrimSpace(in.SessionID) == "" {
				return listShellSessions(ctx), nil
			}
			s, msg := shellSessionHub.get(ctx, in.SessionID)
			if s == nil {
				return shellSessionOutput{}, fmt.Errorf("%s", msg)
			}
			s.touch()
			s.settle(ctx, waitMS(in.WaitMS))
			return s.reply(""), nil
		})
	if err != nil {
		return err
	}
	stop, err := utils.InferTool("shell_stop",
		"End a program started with shell_start, together with everything it started, and return its last output.",
		func(ctx context.Context, in shellStopInput) (shellSessionOutput, error) {
			s, msg := shellSessionHub.get(ctx, in.SessionID)
			if s == nil {
				return shellSessionOutput{}, fmt.Errorf("%s", msg)
			}
			s.stop()
			s.settle(ctx, 3*time.Second)
			return s.reply("Stopped."), nil
		})
	if err != nil {
		return err
	}
	r.AddTool(start)
	r.AddTool(input)
	r.AddTool(read)
	r.AddTool(stop)
	return nil
}

func listShellSessions(ctx context.Context) shellSessionOutput {
	owner := governance.SessionIDFromContext(ctx)
	h := shellSessionHub
	h.mu.Lock()
	defer h.mu.Unlock()
	out := shellSessionOutput{}
	for _, s := range h.byID {
		if s.owner != "" && s.owner != owner {
			continue
		}
		s.mu.Lock()
		out.Sessions = append(out.Sessions, shellSessionInfo{SessionID: s.id, Command: s.command, Running: !s.exited, AgeSec: int(time.Since(s.started) / time.Second)})
		s.mu.Unlock()
	}
	if len(out.Sessions) == 0 {
		out.Message = "No interactive sessions."
	}
	return out
}
