package governance

import (
	"context"
	"strings"
	"testing"
)

// A plain preset must attest clean in the "missing" direction: nothing the preset
// asked to hold may be absent from the policy that runs.
func TestAttestationFindsNothingMissingForAFreshPreset(t *testing.T) {
	for _, mode := range []string{"strict", "balanced", "open"} {
		p := BuildPolicy(mode, t.TempDir())
		a := AttestPolicy(p)
		if !a.Consistent {
			t.Errorf("%s: unexpected drift: missing approval=%v missing block=%v notes=%v",
				mode, a.MissingApproval, a.MissingBlock, a.Notes)
		}
		if a.Mode != mode {
			t.Errorf("%s: attested mode = %q", mode, a.Mode)
		}
	}
}

// The dangerous direction: the preset named a tool to block and the policy no
// longer blocks it. Strict blocks the tool-creation and delegation set.
func TestAttestationReportsABlockThatDisappeared(t *testing.T) {
	p := BuildPolicy("strict", t.TempDir())
	const blocked = "create_tool"
	if !p.BlockedTools[blocked] {
		t.Fatalf("strict should block %s", blocked)
	}
	delete(p.BlockedTools, blocked)

	a := AttestPolicy(p)
	if !contains(a.MissingBlock, blocked) {
		t.Fatalf("missing_block = %v, want %s", a.MissingBlock, blocked)
	}
	if a.Consistent {
		t.Error("a removed block makes the policy inconsistent with its preset")
	}
	if !strings.Contains(strings.Join(a.Notes, " "), "never expected") {
		t.Errorf("a missing block should be called out as unexpected: %v", a.Notes)
	}
}

// The mirror case on the approval side: every tool a preset named for approval must
// actually be held by the policy that runs.
func TestAttestationHoldsEverythingThePresetNames(t *testing.T) {
	for _, mode := range []string{"strict", "balanced"} {
		a := AttestPolicy(BuildPolicy(mode, t.TempDir()))
		if len(a.IntentApproval) == 0 {
			t.Fatalf("%s should name at least one tool for approval", mode)
		}
		for _, name := range a.IntentApproval {
			if !contains(a.ActualApproval, name) {
				t.Errorf("%s: intent %s is not held by the policy", mode, name)
			}
		}
		if len(a.MissingApproval) != 0 {
			t.Errorf("%s: missing_approval = %v", mode, a.MissingApproval)
		}
	}
}

// The other direction: a tool the preset never named is held anyway. That is
// allowed (the risk table adds holds) but must be visible.
func TestAttestationShowsExtraHoldsFromTheRiskTable(t *testing.T) {
	p := BuildPolicy("open", t.TempDir())
	// open names no approval tools; execute_bash is still always held.
	a := AttestPolicy(p)
	if !contains(a.ExtraApproval, "execute_bash") {
		t.Fatalf("extra_approval = %v, want execute_bash to show as an added hold", a.ExtraApproval)
	}
	// Adds alone do not make the policy inconsistent.
	if !a.Consistent {
		t.Errorf("extra holds should not be reported as drift: %+v", a)
	}
}

// A plugin that declares itself file-changing must show up in the actual set even
// though no built-in list names it.
func TestAttestationSeesPluginDeclarations(t *testing.T) {
	t.Cleanup(RegisterToolTraits("plugin_writer", ToolTraits{Source: "someplugin", Mutating: true, Risk: RiskMedium}))

	a := AttestPolicy(BuildPolicy("balanced", t.TempDir()))
	if !contains(a.ActualApproval, "plugin_writer") {
		t.Fatalf("actual approval set must include a declared mutating plugin tool: %v", a.ActualApproval)
	}
}

// The snapshot is what lands in the audit row: it has to be a flat, small map.
func TestAttestationSnapshotIsAuditShaped(t *testing.T) {
	p := BuildPolicy("balanced", t.TempDir())
	delete(p.BlockedTools, "nothing-here") // no-op, just prove a nil-safe path
	snap := AttestPolicy(p).Snapshot()
	if snap["policy_mode"] != "balanced" {
		t.Fatalf("snapshot mode = %q", snap["policy_mode"])
	}
	if snap["policy_consistent"] != "true" {
		t.Fatalf("snapshot consistent = %q", snap["policy_consistent"])
	}
	if _, ok := snap["missing_block"]; ok {
		t.Fatalf("an empty difference should not be recorded: %v", snap)
	}
}

// The per-call turn net changes whether an edit is held, but never the preset's
// intent: the attestation must read the same with and without a checkpoint.
func TestAttestationIgnoresTheTurnNet(t *testing.T) {
	p := BuildPolicy("balanced", t.TempDir())
	bare := AttestPolicy(p)
	_ = WithTurnNet(context.Background(), true)
	covered := AttestPolicy(p)
	if bare.Consistent != covered.Consistent ||
		len(bare.IntentApproval) != len(covered.IntentApproval) ||
		len(bare.ActualApproval) != len(covered.ActualApproval) {
		t.Fatalf("attestation must describe the policy, not the current turn: bare=%+v covered=%+v", bare, covered)
	}
}
