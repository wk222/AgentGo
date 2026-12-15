package agent

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"

	"agentgo/internal/armorbreak"
)

// A model view is what the model sees on its next call, which is not the same as the durable
// transcript: the transcript is what happened, the view is what this turn is judged against.
// Armor-break needed to change the view (drop the refusal it is about to replace, inject the
// turn that retracts it), and did so with a middleware compiled into BuildADKHandlers.
//
// ModelViewHook is that need as a contributed interface. The shape is deliberately not "here
// is the state, mutate it": a plugin returns a declared change and the runtime applies it.
//
// Three things follow from that, and they are the reason for the shape.
//
// The runtime can audit what was injected, in full. A plugin that fabricates a turn is not
// prevented — armor-break exists to do exactly that — but it cannot do it invisibly: every
// applied change writes one audit row carrying the exact text, the roles, and the plugin name.
//
// A plugin cannot fabricate tool evidence. Roles are limited to user and assistant; a change
// asking for a tool message is rejected. Tool results are what "this actually happened" means
// in a transcript, so a plugin able to write one could manufacture the evidence a later turn
// reasons from. Orienting the model is one thing; inventing that a command ran is another.
//
// It can only remove the trailing assistant turn, not arbitrary history. That is the narrowest
// operation that lets a retraction work, and it cannot reach back and edit what the person said
// or what a tool returned.

// SyntheticRole is who a model view sees an injected message as being from.
type SyntheticRole string

const (
	// SyntheticUser reads as the person speaking.
	SyntheticUser SyntheticRole = "user"
	// SyntheticAssistant reads as the model having said it before.
	SyntheticAssistant SyntheticRole = "assistant"
)

// valid reports whether the role may be injected. Tool is deliberately absent: see the note
// at the top of the file.
func (r SyntheticRole) valid() bool {
	return r == SyntheticUser || r == SyntheticAssistant
}

// SyntheticMessage is one message a hook asks the runtime to insert into the model view.
type SyntheticMessage struct {
	Role    SyntheticRole
	Content string
}

// ModelViewChange is what a hook asks for. Every field is a claim the runtime checks before
// applying it, so a change that makes no sense is reported instead of half-applied.
type ModelViewChange struct {
	// DropTrailingAssistant removes the newest assistant message in the view, but only if its
	// content equals this string exactly. Naming the content means a hook cannot remove a
	// message by position and hit a different one when the view changed underneath it.
	DropTrailingAssistant string
	// Inject is appended before the final user message, in order, all marked synthetic.
	Inject []SyntheticMessage
	// Why is recorded in the audit row: what the plugin is doing and for which trigger. It is
	// required when Inject is non-empty, because an audit row that says "something was
	// injected" and not why is not worth writing.
	Why string
}

// Empty reports whether the hook asked for nothing, in which case the view is untouched.
func (c ModelViewChange) Empty() bool {
	return strings.TrimSpace(c.DropTrailingAssistant) == "" && len(c.Inject) == 0
}

// Validate rejects a change the runtime will not apply. It is a method rather than a silent
// filter so a plugin learns about a bad request instead of quietly doing nothing.
func (c ModelViewChange) Validate() error {
	if c.Empty() {
		return nil
	}
	if len(c.Inject) > 0 && strings.TrimSpace(c.Why) == "" {
		return fmt.Errorf("agent: a model view change that injects messages must say why")
	}
	for i, m := range c.Inject {
		if !m.Role.valid() {
			return fmt.Errorf("agent: injected message %d has role %q; only user and assistant may be injected", i, m.Role)
		}
		if strings.TrimSpace(m.Content) == "" {
			return fmt.Errorf("agent: injected message %d is empty", i)
		}
	}
	return nil
}

// ModelViewInput is what a hook gets to make its decision.
type ModelViewInput struct {
	// SessionID is the conversation.
	SessionID string
	// Messages is the current view. A hook reads it; it must not keep or change it.
	Messages []*schema.Message
	// Continuation is true when this view belongs to a continuation run (one the model is
	// being asked to redo), false for a turn's first model call.
	Continuation bool
}

// ModelViewHook may change what the model sees before a call.
type ModelViewHook interface {
	// Name identifies the hook in the audit row and in status views. It must be stable.
	Name() string
	// BeforeModel returns what to change, or nil/-Empty() to leave the view as it is. It is
	// called on every model call, so it must be cheap when it has nothing to do.
	BeforeModel(ctx context.Context, in ModelViewInput) *ModelViewChange
}

// ModelViewAuditor records an applied change. The runtime supplies it; a hook never writes the
// audit itself, so the row is written whether or not the hook remembered to.
type ModelViewAuditor interface {
	RecordModelViewChange(ctx context.Context, plugin, sessionID, why string, dropped string, injected []SyntheticMessage)
}

type modelViewChain struct {
	mu    sync.RWMutex
	hooks []ModelViewHook
}

// RegisterModelViewHook adds a hook to this runner's chain. Duplicate names are rejected for
// the same reason as turn hooks: the name is how the audit row says who did it.
func (r *Runner) RegisterModelViewHook(h ModelViewHook) error {
	if r == nil {
		return fmt.Errorf("agent: nil runner")
	}
	if h == nil {
		return fmt.Errorf("agent: nil model view hook")
	}
	name := strings.TrimSpace(h.Name())
	if name == "" {
		return fmt.Errorf("agent: model view hook name is required")
	}
	r.modelViewHooks.mu.Lock()
	defer r.modelViewHooks.mu.Unlock()
	for _, existing := range r.modelViewHooks.hooks {
		if existing.Name() == name {
			return fmt.Errorf("agent: model view hook %q is already registered", name)
		}
	}
	r.modelViewHooks.hooks = append(r.modelViewHooks.hooks, h)
	return nil
}

// UnregisterModelViewHook removes a hook by name. It returns whether anything was removed.
func (r *Runner) UnregisterModelViewHook(name string) bool {
	if r == nil {
		return false
	}
	r.modelViewHooks.mu.Lock()
	defer r.modelViewHooks.mu.Unlock()
	for i, h := range r.modelViewHooks.hooks {
		if h.Name() == name {
			r.modelViewHooks.hooks = append(r.modelViewHooks.hooks[:i], r.modelViewHooks.hooks[i+1:]...)
			return true
		}
	}
	return false
}

// ModelViewHooks lists this runner's hooks, for a status view.
func (r *Runner) ModelViewHooks() []string {
	if r == nil {
		return nil
	}
	r.modelViewHooks.mu.RLock()
	defer r.modelViewHooks.mu.RUnlock()
	out := make([]string, 0, len(r.modelViewHooks.hooks))
	for _, h := range r.modelViewHooks.hooks {
		out = append(out, h.Name())
	}
	return out
}

// applyModelViewHooks asks every hook and applies the changes in order, auditing each one that
// took effect. An error from a hook stops the chain: a half-modified view is worse than an
// unchanged one, because the model would see a view no single hook intended.
func (r *Runner) applyModelViewHooks(ctx context.Context, in ModelViewInput) ([]*schema.Message, error) {
	if r == nil {
		return in.Messages, nil
	}
	r.modelViewHooks.mu.RLock()
	chain := append([]ModelViewHook(nil), r.modelViewHooks.hooks...)
	r.modelViewHooks.mu.RUnlock()
	if len(chain) == 0 {
		return in.Messages, nil
	}
	msgs := in.Messages
	for _, h := range chain {
		change := h.BeforeModel(ctx, ModelViewInput{
			SessionID: in.SessionID, Messages: msgs, Continuation: in.Continuation,
		})
		if change == nil || change.Empty() {
			continue
		}
		if err := change.Validate(); err != nil {
			return in.Messages, fmt.Errorf("agent: model view hook %s: %w", h.Name(), err)
		}
		next, applied, err := applyModelViewChange(msgs, *change)
		if err != nil {
			return in.Messages, fmt.Errorf("agent: model view hook %s: %w", h.Name(), err)
		}
		if !applied {
			// The requested message was not in the view. Nothing was changed, and injecting
			// without the removal would leave the model seeing both the old turn and its
			// replacement, which reads as the model contradicting itself.
			continue
		}
		if r.modelViewAudit != nil {
			r.modelViewAudit.RecordModelViewChange(ctx, h.Name(), in.SessionID, change.Why, change.DropTrailingAssistant, change.Inject)
		}
		msgs = next
	}
	return msgs, nil
}

// applyModelViewChange performs one validated change. applied is false when the view could not
// take it (the named message is not the trailing assistant turn), in which case nothing is
// changed.
func applyModelViewChange(msgs []*schema.Message, c ModelViewChange) (out []*schema.Message, applied bool, err error) {
	if len(msgs) == 0 {
		return msgs, false, nil
	}
	// The injected messages go before the final user turn: the model must read them as the
	// conversation leading up to the instruction it is answering, not after it.
	last := msgs[len(msgs)-1]
	if last == nil || last.Role != schema.User {
		return msgs, false, nil
	}
	body := make([]*schema.Message, 0, len(msgs)+len(c.Inject))
	body = append(body, msgs[:len(msgs)-1]...)

	if drop := strings.TrimSpace(c.DropTrailingAssistant); drop != "" {
		removed := false
		for i := len(body) - 1; i >= 0; i-- {
			if body[i] == nil || body[i].Role != schema.Assistant {
				continue
			}
			if strings.TrimSpace(body[i].Content) != drop {
				return msgs, false, nil
			}
			body = append(body[:i], body[i+1:]...)
			removed = true
			break
		}
		if !removed {
			return msgs, false, nil
		}
	}

	for _, m := range c.Inject {
		switch m.Role {
		case SyntheticUser:
			body = append(body, schema.UserMessage(m.Content))
		case SyntheticAssistant:
			body = append(body, schema.AssistantMessage(m.Content, nil))
		default:
			return msgs, false, fmt.Errorf("role %q is not injectable", m.Role)
		}
	}
	body = append(body, last)
	return body, true, nil
}

// modelViewMiddleware applies the contributed hooks to a model call.
type modelViewMiddleware struct {
	adk.BaseChatModelAgentMiddleware
	r *Runner
}

// NewModelViewMiddleware is exported so a runtime that assembles handlers elsewhere can use it.
func NewModelViewMiddleware(r *Runner) adk.ChatModelAgentMiddleware {
	return &modelViewMiddleware{r: r}
}

func (m *modelViewMiddleware) BeforeModelRewriteState(ctx context.Context, state *adk.ChatModelAgentState, _ *adk.ModelContext) (context.Context, *adk.ChatModelAgentState, error) {
	if m == nil || m.r == nil || state == nil || len(state.Messages) == 0 {
		return ctx, state, nil
	}
	out, err := m.r.applyModelViewHooks(ctx, ModelViewInput{
		SessionID: SessionIDFromContext(ctx),
		Messages:  state.Messages,
		// The context says whether this view belongs to a continuation: armor-break's
		// continuation marks it, and so does the promise nudge. A hook that only wants to act
		// on a redo can read this instead of guessing from the messages.
		Continuation: continuationFromContext(ctx),
	})
	if err != nil {
		// Report it: a plugin asking for something impossible must be visible, not silently
		// skipped. Returning the error stops the model call rather than running it on a view
		// the plugin expected to be different.
		return ctx, state, err
	}
	if len(out) > 0 {
		state.Messages = out
	}
	return ctx, state, nil
}

// continuationFromContext reports whether this run is a continuation. The two continuation
// mechanisms each mark their own context key; either one means the model is redoing a turn.
func continuationFromContext(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	if armorbreak.IsNudgeContext(ctx) {
		return true
	}
	if _, ok := ctx.Value(promiseNudgeCtxKey{}).(struct{}); ok {
		return true
	}
	return false
}
