package officedoc

import (
	"os"
	"testing"
)

// The tests build plain decks unless they ask for a template: the built-in default is switched off here and turned
// on by the tests of the default itself.
func TestMain(m *testing.M) {
	defaultTemplate = ""
	os.Exit(m.Run())
}
