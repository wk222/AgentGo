package governance

import (
	"sort"
	"strconv"
	"strings"
)

// Policy self-attestation: what the preset asked for next to what the policy
// actually enforces.
//
// A preset is a declaration; the enforcement is the merge of that declaration with
// the static risk table, the plugin declarations, the always-approve list and the
// per-canvas tightening. Those two can drift apart without anyone noticing: a tool
// renamed in a plugin, a mutation tool that no longer matches its name list, a
// declaration that silently outranks the preset.
//
// Replit does the same thing for its sandbox (intendedPolicy next to MXC's applied
// profile and policy hash), so a disagreement is reported rather than assumed away.
// Here the two sides are computed from the same Policy value, so the check is cheap
// and can run on every run boundary.
//
// BOTH directions matter:
//   - expected ∧ ¬actual: the preset said to hold this tool and the policy would not.
//   - actual ∧ ¬expected: the policy holds a tool the preset never asked about.
//
// The second is not automatically wrong (the always-approve list and the risk table
// are meant to add holds) but it must be visible, because "it asked for more
// approvals than I configured" is exactly what makes a working session feel wrong.

// PolicyAttestation is one comparison of intent to enforcement.
type PolicyAttestation struct {
	// Mode is the control preset both sides were derived from.
	Mode string `json:"mode"`
	// IntentApproval are the tools the preset names as needing approval.
	IntentApproval []string `json:"intent_approval"`
	// ActualApproval are the tools the built policy actually holds for approval.
	ActualApproval []string `json:"actual_approval"`
	// IntentBlocked and ActualBlocked are the same comparison for blocked tools.
	IntentBlocked []string `json:"intent_blocked"`
	ActualBlocked []string `json:"actual_blocked"`
	// MissingApproval is intent ∧ ¬actual: the preset wanted a hold that is gone.
	MissingApproval []string `json:"missing_approval,omitempty"`
	// ExtraApproval is actual ∧ ¬intent: a hold the preset did not ask for. Expected
	// for the always-approve and risk-table tools; anything else is worth a look.
	ExtraApproval []string `json:"extra_approval,omitempty"`
	// MissingBlock is intent ∧ ¬actual: a blocked tool that is no longer blocked.
	MissingBlock []string `json:"missing_block,omitempty"`
	// ExtraBlock is actual ∧ ¬intent: a block nobody configured.
	ExtraBlock []string `json:"extra_block,omitempty"`
	// Consistent is true when nothing is missing in either direction. Extra holds
	// alone do not make it false: they are additions the design intends.
	Consistent bool `json:"consistent"`
	// Notes carries the reasons a difference is expected, so a reader does not have
	// to re-derive them.
	Notes []string `json:"notes,omitempty"`
}

// intentApprovalSet is the preset's own declaration, with nothing merged in: only
// the names it lists. The always-approve list and the risk table are deliberately
// NOT folded in — folding them in would make the "actual" side trivially equal to
// the "intent" side and hide drift.
func intentApprovalSet(ctrl ControlPolicy) []string {
	out := append([]string{}, ctrl.ApprovalRequiredTools...)
	if ctrl.Mode == ControlBalanced {
		// balanced always means tool mutation too; its ApprovalRequiredTools already
		// lists it, so this is only a safety net for a preset built by hand.
		out = append(out, toolMutationTools...)
	}
	return dedupeSorted(out)
}

// AttestPolicy compares the preset's declaration with the policy that will run.
//
// The intent side comes from Policy.Intent, frozen at BuildPolicy time. Reading it
// back out of Policy.Control would be wrong: those fields are what enforcement
// derives from, and a test (or a hot-reload path) that mutates them would move both
// sides at once and the comparison would always agree.
func AttestPolicy(p Policy) PolicyAttestation {
	ctrl := p.NormalizeControl()
	var intentApproval, intentBlocked []string
	mode := string(ctrl.Mode)
	if p.Intent != nil {
		intentApproval = dedupeSorted(p.Intent.ApprovalTools)
		intentBlocked = dedupeSorted(p.Intent.BlockedTools)
		mode = p.Intent.Mode
	}
	actualApproval := dedupeSorted(p.effectiveApprovalSet())
	actualBlocked := dedupeSorted(p.BlockedTools)

	a := PolicyAttestation{
		Mode:            mode,
		IntentApproval:  intentApproval,
		ActualApproval:  actualApproval,
		IntentBlocked:   intentBlocked,
		ActualBlocked:   actualBlocked,
		MissingApproval: setMinus(intentApproval, actualApproval),
		ExtraApproval:   setMinus(actualApproval, intentApproval),
		MissingBlock:    setMinus(intentBlocked, actualBlocked),
		ExtraBlock:      setMinus(actualBlocked, intentBlocked),
	}
	a.Consistent = len(a.MissingApproval) == 0 && len(a.MissingBlock) == 0
	if p.Intent == nil {
		a.Notes = append(a.Notes, "this policy was not built by BuildPolicy, so it carries no frozen intent to compare against")
	}
	if len(a.ExtraApproval) > 0 {
		a.Notes = append(a.Notes,
			"extra holds come from the static risk table, the always-approve list and plugin declarations")
	}
	if len(a.MissingApproval) > 0 {
		a.Notes = append(a.Notes,
			"a tool the preset wanted held will run without asking; check for a renamed tool or a list that no longer matches")
	}
	if len(a.MissingBlock) > 0 {
		a.Notes = append(a.Notes,
			"a tool the preset blocked can now run; this is never expected")
	}
	return a
}

// effectiveApprovalSet is every tool this policy would hold for approval, by the
// same rules the runtime uses (RequiresApprovalFor with no pipeline contribution
// and an in-workspace path). It is the "actual" half of the attestation.
func (p Policy) effectiveApprovalSet() []string {
	names := map[string]bool{}
	add := func(name string) {
		if strings.TrimSpace(name) != "" {
			names[name] = true
		}
	}
	for _, n := range alwaysApproveTools {
		add(n)
	}
	for _, n := range toolMutationTools {
		add(n)
	}
	for _, n := range hostExecutionTools {
		add(n)
	}
	for _, n := range workspaceMutationTools {
		add(n)
	}
	for n, lvl := range p.ToolRiskLevels {
		if lvl == RiskHigh || lvl == RiskCritical {
			add(n)
		}
	}
	traitsMu.RLock()
	for n, t := range traits {
		if t.Mutating || t.Risk == RiskHigh || t.Risk == RiskCritical {
			add(n)
		}
	}
	traitsMu.RUnlock()
	// Blocked tools are deliberately NOT subtracted here. Approval and blocking are
	// independent axes: a blocked tool never reaches approval, but subtracting it
	// would make "the block disappeared" invisible, because the tool would then be
	// absent from both the blocked set and the approval set.
	return dedupeSorted(names)
}

// Snapshot renders the attestation as the flat map AuditEntry.PolicySnapshot takes,
// so it can be recorded next to the calls it describes.
func (a PolicyAttestation) Snapshot() map[string]string {
	if a.Mode == "" {
		return nil
	}
	out := map[string]string{
		"policy_mode":       a.Mode,
		"policy_consistent": strconv.FormatBool(a.Consistent),
		"approval_count":    strconv.Itoa(len(a.ActualApproval)),
	}
	put := func(key string, values []string) {
		if len(values) > 0 {
			out[key] = strings.Join(values, ",")
		}
	}
	put("missing_approval", a.MissingApproval)
	put("extra_approval", a.ExtraApproval)
	put("missing_block", a.MissingBlock)
	put("extra_block", a.ExtraBlock)
	return out
}

// dedupeSorted accepts either a []string or a map[string]bool and returns a sorted,
// duplicate-free list, so callers do not have to normalize first.
func dedupeSorted(in any) []string {
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		if s = strings.TrimSpace(s); s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	switch v := in.(type) {
	case []string:
		for _, s := range v {
			add(s)
		}
	case map[string]bool:
		for s := range v {
			add(s)
		}
	}
	sort.Strings(out)
	return out
}

func setMinus(a, b []string) []string {
	in := make(map[string]bool, len(b))
	for _, s := range b {
		in[s] = true
	}
	var out []string
	for _, s := range a {
		if !in[s] {
			out = append(out, s)
		}
	}
	return out
}
