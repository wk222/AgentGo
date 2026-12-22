package agent

import (
	"testing"

	"agentgo/internal/config"
)

// pinGate sets the completion gate's flags for one test and puts them back when it ends. An empty kinds or max
// means "the flag's own default", whatever an earlier test or the environment left behind: the flags are process
// environment variables, so a test that sets one without restoring it changes every test that runs after it.
func pinGate(t *testing.T, on, kinds, max string) {
	t.Helper()
	t.Setenv(config.CompletionGate.Name(), on)
	t.Setenv(config.CompletionGateKinds.Name(), kinds)
	t.Setenv(config.CompletionGateMax.Name(), max)
}
