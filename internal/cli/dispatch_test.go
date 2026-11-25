package cli

import (
	"strings"
	"testing"

	"agentgo/internal/engine"
)

// commandsInUsage returns the subcommands the usage text promises, in order. The usage
// block lists one command per line as "  agentgo-cli <name> ...", and the name may be
// followed by a pipe for an alias group ("approve|deny").
func commandsInUsage() []string {
	var out []string
	for _, line := range strings.Split(usage, "\n") {
		line = strings.TrimSpace(line)
		const prefix = "agentgo-cli "
		if !strings.HasPrefix(line, prefix) {
			continue
		}
		field := strings.Fields(strings.TrimPrefix(line, prefix))
		if len(field) == 0 {
			continue
		}
		// "chat|tui" is written as two names; "--json" would be a flag.
		for _, name := range strings.Split(field[0], "|") {
			name = strings.TrimSpace(name)
			if name == "" || strings.HasPrefix(name, "-") || strings.HasPrefix(name, "[") {
				continue
			}
			out = append(out, name)
		}
	}
	return out
}

// A command listed in the usage text but missing from the dispatch table is silently
// treated as a task for the model: `agentgo-cli friction` answered with an essay about
// the word "friction" instead of a report, and looked like it worked. The two lists are
// edited in different places, so this test is what keeps them together.
func TestEveryCommandInTheUsageIsDispatched(t *testing.T) {
	names := commandsInUsage()
	if len(names) < 8 {
		t.Fatalf("only found %d commands in the usage text (%v); the parser is wrong", len(names), names)
	}
	// A backend that records what it was asked to do, so the test can tell "dispatched
	// as a command" from "sent to the model as a task".
	be := &probeBackend{fakeBackend: newFake()}
	be.runs = []func(engine.EventSink) engine.RunResult{say("should not run")}

	for _, name := range names {
		var out strings.Builder
		var errOut strings.Builder
		env := IO{In: strings.NewReader(""), Out: &out, Err: &errOut}
		// Each command may want arguments; give it none and accept a usage error. What
		// matters is that it did not become a prompt.
		_ = Main([]string{name}, env, func(Config) (Backend, error) { return be, nil })
		if be.sawInput(name) {
			t.Errorf("%q is listed in the usage but was sent to the model as a task", name)
		}
	}
}

// friction and capabilities have to work on a backend that implements them, and say so
// plainly on one that does not, rather than printing an empty document.
func TestFrictionReportsOnABackendThatCanMeasure(t *testing.T) {
	be := &frictionBackend{fakeBackend: newFake(), text: "审批摩擦报告\n审批次数: 3\n"}
	var out, errOut strings.Builder
	env := IO{In: strings.NewReader(""), Out: &out, Err: &errOut}
	code := Main([]string{"friction"}, env, func(Config) (Backend, error) { return be, nil })
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "审批摩擦") {
		t.Errorf("output did not carry the report: %q", out.String())
	}
	if be.gotDays != 0 {
		t.Errorf("no --days means the whole log, got %d", be.gotDays)
	}
}

func TestFrictionSaysSoWhenTheBackendCannotMeasure(t *testing.T) {
	be := newFake()
	var out, errOut strings.Builder
	env := IO{In: strings.NewReader(""), Out: &out, Err: &errOut}
	code := Main([]string{"friction"}, env, func(Config) (Backend, error) { return be, nil })
	if code != ExitError {
		t.Errorf("exit %d, want an error exit", code)
	}
	if !strings.Contains(errOut.String(), "cannot measure") {
		t.Errorf("stderr should say it cannot measure: %q", errOut.String())
	}
}

func TestFrictionPassesTheWindowThrough(t *testing.T) {
	be := &frictionBackend{fakeBackend: newFake(), text: "x"}
	var out, errOut strings.Builder
	env := IO{In: strings.NewReader(""), Out: &out, Err: &errOut}
	_ = Main([]string{"friction", "--days", "7"}, env, func(Config) (Backend, error) { return be, nil })
	if be.gotDays != 7 {
		t.Errorf("--days 7 reached the backend as %d", be.gotDays)
	}
}

// probeBackend records the inputs it was asked to run as a conversation turn.
type probeBackend struct {
	*fakeBackend
}

func (p *probeBackend) sawInput(name string) bool {
	for _, in := range p.inputs {
		if strings.Contains(in, name) {
			return true
		}
	}
	return false
}

// frictionBackend is the scripted brain plus the ability to report approval friction.
type frictionBackend struct {
	*fakeBackend
	text    string
	gotDays int
}

func (f *frictionBackend) Friction(format string, days int) (string, error) {
	f.gotDays = days
	return f.text, nil
}
