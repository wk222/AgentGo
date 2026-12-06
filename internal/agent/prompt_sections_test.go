package agent

import (
	"context"
	"strings"
	"testing"
)

func TestPromptSectionsOrderingAndDispose(t *testing.T) {
	r := &Runner{}

	dLate := r.RegisterPromptSection(PromptSection{
		ID:       "late",
		Title:    "Late Policy",
		Priority: 200,
		Render:   func(string) string { return "late body" },
	})
	dEarly := r.RegisterPromptSection(PromptSection{
		ID:       "early",
		Title:    "Early Guard",
		Priority: 10,
		Render:   func(sessionID string) string { return "guard for " + sessionID },
	})
	// Replace same ID cleans previous registration
	dEarly2 := r.RegisterPromptSection(PromptSection{
		ID:       "early",
		Title:    "Early Guard v2",
		Priority: 10,
		Render:   func(sessionID string) string { return "v2 for " + sessionID },
	})

	block := r.PromptSectionsBlock("sess-1")
	iEarly := strings.Index(block, "## Early Guard v2\nv2 for sess-1")
	iLate := strings.Index(block, "## Late Policy\nlate body")
	if iEarly < 0 || iLate < 0 || iEarly > iLate {
		t.Fatalf("unexpected section ordering: %q", block)
	}
	if strings.Contains(block, "guard for sess-1") {
		t.Fatalf("old section with duplicate ID should have been replaced: %q", block)
	}

	// Disposing the overwritten registration must not remove the newer replacement
	dEarly()
	if !strings.Contains(r.PromptSectionsBlock("sess-1"), "Early Guard v2") {
		t.Fatalf("stale disposer removed replacement section")
	}

	ctx := withPromptSectionsBlock(context.Background(), block)
	hints := runHints(ctx, DefaultSessionMode())
	if !strings.Contains(hints, "Early Guard v2") || !strings.Contains(hints, "Late Policy") {
		t.Fatalf("runHints missing prompt sections: %q", hints)
	}

	dEarly2()
	dEarly2() // idempotent
	dLate()
	if got := r.PromptSectionsBlock("sess-1"); got != "" {
		t.Fatalf("expected empty block after dispose, got %q", got)
	}
}
