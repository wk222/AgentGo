package declaredtool

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"agentgo/internal/processutil"
)

const (
	defaultCommandTimeout = 60 * time.Second
	defaultCommandMaxOut  = 32 << 10
)

// runCommand runs the declared program.
//
// The security property that matters is that the model's arguments become argv elements, never shell
// text. The command is started with an explicit argv slice and no shell, so an argument containing
// "&& rm -rf" is one argument that the program receives literally. Substitution is a whole-element
// replacement ("${name}" as an entire element) or a textual one inside an element; either way it never
// gains the power to add an element or a separator, because there is no shell to interpret one.
//
// A shell would be the obvious shortcut and is the one thing this must not do: `sh -c` with a model-
// supplied string turns every declared tool into arbitrary command execution, which is a worse
// capability than the Go plugin system this feature exists to avoid.
func runCommand(ctx context.Context, d DeclaredTool, argumentsInJSON string) (string, error) {
	if d.Command == nil {
		return "", fmt.Errorf("tool %q has no command block", d.Name)
	}
	cfg := d.Command

	var args map[string]any
	if trimmed := strings.TrimSpace(argumentsInJSON); trimmed != "" && trimmed != "{}" {
		if err := json.Unmarshal([]byte(trimmed), &args); err != nil {
			return "", fmt.Errorf("tool %q: arguments are not a JSON object: %w", d.Name, err)
		}
	}

	argv, err := buildArgv(d, args)
	if err != nil {
		return "", err
	}

	timeout := defaultCommandTimeout
	if cfg.TimeoutSeconds > 0 {
		timeout = time.Duration(cfg.TimeoutSeconds) * time.Second
	}
	if timeout > maxDeclaredTimeout {
		timeout = maxDeclaredTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	// The desktop build has no console of its own; without this a command line program gets a window that
	// flashes on screen and can take the focus from what the person is doing.
	processutil.HideWindow(cmd)
	maxOut := defaultCommandMaxOut
	if cfg.MaxOutputBytes > 0 {
		maxOut = cfg.MaxOutputBytes
	}
	// stderr gets a tenth of the budget: a failing command explains itself there, and losing that for a
	// verbose stdout would turn "it failed" into "it failed, no idea why".
	maxErr := maxOut / 10
	if maxErr < 1024 {
		maxErr = 1024
	}
	stdout := newCappedBuffer(maxOut)
	stderr := newCappedBuffer(maxErr)
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	runErr := cmd.Run()

	out := stdout.String()
	errText := strings.TrimSpace(stderr.String())
	if runErr != nil {
		// The command's own message is the useful part; the Go error ("exit status 2") is appended so a
		// crash with no output still says something.
		if errText != "" {
			return "", fmt.Errorf("tool %q: %s (exit: %v)", d.Name, errText, runErr)
		}
		return "", fmt.Errorf("tool %q: %v", d.Name, runErr)
	}
	if errText != "" {
		// Success with warnings on stderr: keep them, because a program that printed something there
		// usually means it and the model benefits from seeing it.
		out = strings.TrimRight(out, "\n") + "\n[stderr] " + errText
	}
	return out, nil
}

// buildArgv substitutes the arguments into the fixed argv. The program itself never comes from the
// model, and the argument list is fixed in the declaration except for the substitutions.
func buildArgv(d DeclaredTool, args map[string]any) ([]string, error) {
	program, err := resolveProgram(strings.TrimSpace(d.Command.Program))
	if err != nil {
		return nil, fmt.Errorf("tool %q program: %w", d.Name, err)
	}
	argv := make([]string, 0, len(d.Command.Args)+1)
	argv = append(argv, program)
	for _, raw := range d.Command.Args {
		// A whole-element placeholder substitutes the value as one element. That is the safe form and
		// the one a declaration should use: "${path}" becomes the path, whatever is in it.
		if name, ok := wholePlaceholder(raw); ok {
			value, err := argString(d.Name, name, args)
			if err != nil {
				return nil, err
			}
			argv = append(argv, value)
			continue
		}
		argv = append(argv, substituteInElement(d.Name, raw, args))
	}
	return argv, nil
}

// wholePlaceholder reports whether s is exactly "${name}" and returns the name.
func wholePlaceholder(s string) (string, bool) {
	trimmed := strings.TrimSpace(s)
	if !strings.HasPrefix(trimmed, "${") || !strings.HasSuffix(trimmed, "}") {
		return "", false
	}
	name := strings.TrimSpace(trimmed[2 : len(trimmed)-1])
	// An environment variable reference is not an argument reference. Distinguishing them keeps the two
	// uses from colliding when a name happens to be both.
	if name == "" || strings.Contains(name, " ") {
		return "", false
	}
	return name, true
}

// argString renders one argument value as text. Scalars are rendered; a missing required argument is an
// error naming it, because a silent empty string would run the command with the wrong arguments.
func argString(toolName, key string, args map[string]any) (string, error) {
	v, ok := args[key]
	if !ok {
		return "", fmt.Errorf("tool %q: missing argument %q", toolName, key)
	}
	switch typed := v.(type) {
	case string:
		return typed, nil
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64), nil
	case bool:
		return strconv.FormatBool(typed), nil
	case nil:
		return "", fmt.Errorf("tool %q: argument %q is null", toolName, key)
	}
	encoded, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("tool %q: argument %q: %w", toolName, key, err)
	}
	return string(encoded), nil
}

// substituteInElement replaces ${name} inside a longer string. A missing name is left as written rather
// than becoming an empty string: an argument the author expected but the model did not supply should be
// visible in the command line, not silently dropped.
func substituteInElement(toolName, raw string, args map[string]any) string {
	if !strings.Contains(raw, "${") {
		return raw
	}
	var b strings.Builder
	rest := raw
	for {
		start := strings.Index(rest, "${")
		if start < 0 {
			b.WriteString(rest)
			return b.String()
		}
		end := strings.Index(rest[start:], "}")
		if end < 0 {
			b.WriteString(rest)
			return b.String()
		}
		end += start
		b.WriteString(rest[:start])
		name := strings.TrimSpace(rest[start+2 : end])
		if name == "" {
			b.WriteString(rest[start : end+1])
			rest = rest[end+1:]
			continue
		}
		if v, ok := args[name]; ok {
			if rendered, err := argString(toolName, name, args); err == nil {
				b.WriteString(rendered)
				rest = rest[end+1:]
				continue
			}
			_ = v
		}
		// Not an argument: leave it alone. It may be an environment variable the program expects to read
		// from its own environment, which this runtime does not set.
		b.WriteString(rest[start : end+1])
		rest = rest[end+1:]
	}
}

// cappedBuffer keeps at most limit bytes and remembers whether it dropped any. Writing past the limit
// must not panic or grow the buffer: a command that prints a hundred megabytes would otherwise be a
// memory problem, not a bad answer.
type cappedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func newCappedBuffer(limit int) *cappedBuffer {
	return &cappedBuffer{limit: limit}
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	written := len(p)
	if c.buf.Len() >= c.limit {
		c.truncated = true
		return written, nil
	}
	remaining := c.limit - c.buf.Len()
	if len(p) > remaining {
		c.buf.Write(p[:remaining])
		c.truncated = true
		return written, nil
	}
	c.buf.Write(p)
	return written, nil
}

func (c *cappedBuffer) String() string {
	out := c.buf.String()
	if c.truncated {
		out += "\n… (output truncated to " + strconv.Itoa(c.limit) + " bytes)"
	}
	return out
}
