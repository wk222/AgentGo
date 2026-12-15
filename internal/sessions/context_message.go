package sessions

import "github.com/cloudwego/eino/schema"

// ExtraContextKind identifies host-created context. User text is never a type tag.
const ExtraContextKind = "agentgo.context_kind.v1"

// ExtraAgentKind names the narrower family of a host line on the wire and in the
// event log (see SystemNoteMessage).
const ExtraAgentKind = "agentgo_kind"

// ContextSystemNote is the context kind of a runtime record the person sees as a
// system line and the model must read as system-level context, never as a user
// instruction.
const ContextSystemNote = "system_note"

func ContextMessage(kind, content string) *schema.Message {
	m := schema.UserMessage(content)
	m.Extra = map[string]any{ExtraContextKind: kind}
	return m
}

// SystemNoteMessage is one 【系统记录】 line (a rollback, a watchdog report, a
// background task notice) in the form the model's projection understands: it is
// carried as context, not as something the person said, so the spine renders it
// into the system block and no endpoint mistakes it for a new user instruction.
func SystemNoteMessage(content string) *schema.Message {
	m := ContextMessage(ContextSystemNote, content)
	m.Extra[ExtraAgentKind] = ContextSystemNote
	return m
}

func ContextKind(m *schema.Message) string {
	if m == nil || m.Extra == nil {
		return ""
	}
	kind, _ := m.Extra[ExtraContextKind].(string)
	return kind
}

func IsContextMessage(m *schema.Message) bool { return ContextKind(m) != "" }
