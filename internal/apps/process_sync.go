package apps

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"agentgo/internal/shellcmd"
)

// The declaration follows the handlers by itself.
//
// agentgo-app.json is derived from server.py: the kit writes it with `python server.py --sync-declaration`. An
// agent that changed an action had to know that, find a shell tool that would run Python (the one for sessions
// refuses it, the one for scripts has to be searched for), run it, and only then restart. Every run of the
// creation task did that dance, two to four turns each, and a turn is the thing an agent runs out of.
//
// So starting an app does it: before a program is started, the declaration is regenerated from the code that is
// about to run. The program is started on the user's approval anyway, and this runs the same file.

const defaultSyncTimeout = 20 * time.Second

// kitScript returns the script of an app built on aap_kit, and false for any other app. Only those answer
// --sync-declaration; a program that does not know the flag would start serving instead.
func kitScript(start ProcessStart) (string, bool) {
	if len(start.Command) < 2 || strings.TrimSpace(start.Dir) == "" {
		return "", false
	}
	script := start.Command[len(start.Command)-1]
	if !strings.EqualFold(filepath.Base(script), "server.py") {
		return "", false
	}
	if info, err := os.Stat(filepath.Join(start.Dir, "aap_kit.py")); err != nil || info.IsDir() {
		return "", false
	}
	return script, true
}

// syncDeclaration regenerates the declaration file of a kit-built app from its handlers. The note says what
// changed ("" when nothing did, or when the app is not one this applies to). An error means server.py does not
// even load, which also means the program could not start, so the output is what the agent has to read.
func (s *ProcessAppService) syncDeclaration(ctx context.Context, app InnerApp, start ProcessStart) (string, error) {
	source := strings.TrimSpace(app.Metadata["app.source"])
	if source == "" {
		return "", nil
	}
	if _, ok := kitScript(start); !ok {
		return "", nil
	}
	before, err := os.ReadFile(source)
	if err != nil {
		return "", nil // nothing to compare with; the start reports a missing declaration itself
	}
	command := append(append([]string{}, start.Command...), "--sync-declaration")
	if err := s.runToEnd(ctx, app.Name, start, command); err != nil {
		return "", fmt.Errorf("server.py of %q does not load, so the app cannot start and its declaration cannot follow the handlers. %s", app.Name, err)
	}
	after, err := os.ReadFile(source)
	if err != nil || sameJSON(before, after) {
		return "", nil
	}
	names := declaredActionNames(source)
	return fmt.Sprintf("%s was out of date with the handlers in server.py and has been regenerated from them (actions: %s). Nothing for you to run.",
		AppManifestFileName, strings.Join(names, ", ")), nil
}

// sameJSON reports whether two documents say the same thing. The scaffold and the kit write the declaration
// with different spacing, so comparing bytes would announce a change on every first start.
func sameJSON(a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return bytes.Equal(a, b)
	}
	return reflect.DeepEqual(x, y)
}

func declaredActionNames(source string) []string {
	decl, err := LoadAppDeclaration(source)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(decl.Actions))
	for _, a := range decl.Actions {
		names = append(names, a.Name)
	}
	return names
}

// runToEnd runs a command of the app to completion, bounded in time. A command that outlives the bound is ended
// with everything it started. The error carries the end of its output, which is what explains a failure.
func (s *ProcessAppService) runToEnd(ctx context.Context, name string, start ProcessStart, command []string) error {
	program, args, err := resolveProgram(start.Dir, command)
	if err != nil {
		return err
	}
	var out bytes.Buffer
	cmd := exec.Command(program, args...)
	cmd.Dir = start.Dir
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.Env = childEnv(name, start, "0")
	tree, err := shellcmd.StartTreeWith(cmd, shellcmd.TreeOptions{})
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- tree.Wait() }()

	limit := s.SyncTimeout
	if limit <= 0 {
		limit = defaultSyncTimeout
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case err := <-done:
		if err != nil {
			return fmt.Errorf("%s exited with %v. Its output:\n%s", strings.Join(command, " "), err, tailText(out.String(), 2000))
		}
		return nil
	case <-timer.C:
		tree.Kill()
		<-done
		return fmt.Errorf("%s did not finish within %s, so it was ended. It must only load the handlers and return, not start serving before app.run(). Its output so far:\n%s",
			strings.Join(command, " "), limit, tailText(out.String(), 2000))
	case <-ctx.Done():
		tree.Kill()
		<-done
		return fmt.Errorf("cancelled while regenerating the declaration")
	}
}

// tailText is the last n bytes of s, cut at a line start so nobody is handed half a line.
func tailText(s string, n int) string {
	s = strings.TrimRight(s, "\r\n")
	if s == "" {
		return "(no output)"
	}
	if len(s) > n {
		s = s[len(s)-n:]
		if i := strings.IndexByte(s, '\n'); i >= 0 && i+1 < len(s) {
			s = s[i+1:]
		}
	}
	return strings.ToValidUTF8(s, "?")
}
