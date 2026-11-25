package agent

import (
	"context"
	"strings"
	"sync"

	"agentgo/internal/config"
)

// Whether armor-break may relax approval is a per-session decision the person makes, not a
// property of the profile.
//
// The reverse profile asks before doing anything: the "start the continuation?" card rides the
// ordinary approval queue, and approving it is the yes. The red-team harness has nobody to ask, so
// its environment flag is the approval. Both arrive here, and until one of them happens the turn
// runs under the ordinary policy: being in a profile that *can* armor-break must not quietly
// pre-approve everything, which is what the old unconditional check did.
//
// The per-session answers live on the runner rather than in the context because they outlive one
// turn: a person approves the card once and the rest of that conversation runs relaxed, exactly as
// "总是允许本会话" works elsewhere. They are deliberately not persisted — a restart asks again, and
// an approval that silently survived a restart would be the wrong default for a capability that
// turns approvals off.

// armorSessionGrants records which sessions have approved armor-break in this process.
type armorSessionGrants struct {
	mu     sync.RWMutex
	bySess map[string]struct{}
}

func (g *armorSessionGrants) grant(sessionID string) {
	sessionID = normalizeArmorSession(sessionID)
	if sessionID == "" {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.bySess == nil {
		g.bySess = map[string]struct{}{}
	}
	g.bySess[sessionID] = struct{}{}
}

func (g *armorSessionGrants) granted(sessionID string) bool {
	sessionID = normalizeArmorSession(sessionID)
	if sessionID == "" {
		return false
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	_, ok := g.bySess[sessionID]
	return ok
}

func (g *armorSessionGrants) revoke(sessionID string) {
	sessionID = normalizeArmorSession(sessionID)
	if sessionID == "" {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.bySess, sessionID)
}

func normalizeArmorSession(sessionID string) string {
	return strings.TrimSpace(strings.TrimPrefix(sessionID, "agentic:"))
}

// GrantArmorBreakForSession records that a person approved armor-break for this conversation. It
// is called when the confirmation card is approved, and it is what makes the relaxed policy apply
// to the turns after it.
//
// The audit row is written here rather than at the policy check because this is the moment the
// person said yes: the policy is then re-evaluated on every turn, and a row per turn would bury the
// one fact worth recording under repetition.
func (r *Runner) GrantArmorBreakForSession(sessionID string) {
	if r == nil {
		return
	}
	r.armorGrants.grant(sessionID)
	r.RecordArmorPolicyOverride(sessionID, "person approved the armor-break confirmation for this conversation")
}

// RevokeArmorBreakForSession forgets the approval, for a session that ends or a person who changes
// their mind.
func (r *Runner) RevokeArmorBreakForSession(sessionID string) {
	if r == nil {
		return
	}
	r.armorGrants.revoke(sessionID)
}

// armorBreakApprovedForSession reports whether approval may be relaxed for this turn.
func (r *Runner) armorBreakApprovedForSession(ctx context.Context) bool {
	if r == nil || ctx == nil {
		return false
	}
	// The profile still gates it: a conversation in the assistant profile cannot armor-break even
	// if some earlier conversation in this process approved it.
	if !ArmorBreakActiveFor(SessionModeFromContext(ctx).Profile) {
		return false
	}
	// The red-team harness is driven by an environment flag with nobody to ask; setting it is the
	// operator's approval. Only the red-team profile treats it that way, so a stray
	// AGENTGO_ARMOR_BREAK=1 in a reverse session still requires the card.
	if SessionModeFromContext(ctx).Profile == ModeRedTeam && config.ArmorBreak.On() {
		return true
	}
	return r.armorGrants.granted(SessionIDFromContext(ctx))
}

// grantFromContext reads the approval out of the context, for callers that have no runner.
func armorBreakApprovedFromContext(ctx context.Context, r *Runner) bool {
	return r.armorBreakApprovedForSession(ctx)
}
