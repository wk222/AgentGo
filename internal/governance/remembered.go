package governance

import (
	"fmt"
	"strings"
	"sync"
)

// "Always allow this" decisions (the idea comes from octo-agent's
// permission.Remembered). An approval the user already gave should not be asked
// again for the same thing within the same conversation.
//
// Scope is deliberately narrow:
//   - per session: a decision never leaks into another conversation;
//   - in memory: it dies with the process, so a restart re-asks;
//   - two grains: ScopeCall remembers one exact tool call (same arguments),
//     ScopeTool remembers every call of that tool.
//
// Some tools can never be remembered at tool grain because one approval would
// hand over too much (a shell, the elevated runner, computer control); they
// still allow ScopeCall. CRITICAL-risk calls and calls that grant access to
// folders outside the workspace are never short-circuited by this store (the
// check in InvokeWithPolicy skips it for them).

// RememberScope is how widely an approval is remembered.
type RememberScope string

const (
	ScopeCall RememberScope = "call"
	ScopeTool RememberScope = "tool"
)

// neverRememberToolWide lists tools whose approval must stay per call.
var neverRememberToolWide = map[string]bool{
	"execute_bash": true,
	"shell_start":  true,
	"execute_code": true,
	"run_elevated": true,
	"computer_use": true,
	// The code is the argument: approving one tool body must not approve every later one.
	"create_tool":               true,
	"create_tool_from_template": true,
}

func init() {
	neverRememberToolWide[ElevatedTool] = true
	// What these do depends entirely on their arguments: a call that sends a message to one group and a
	// call that sends it to another are the same tool. One approval for the tool would approve every send.
	neverRememberToolWide[StartProcessAppTool] = true
	neverRememberToolWide[invokeInnerAppTool] = true
	neverRememberToolWide[invokeAppCapabilityTool] = true
}

type rememberedStore struct {
	mu    sync.Mutex
	calls map[string]struct{} // session \x00 payload hash
	tools map[string]struct{} // session \x00 tool name
}

func newRememberedStore() *rememberedStore {
	return &rememberedStore{calls: map[string]struct{}{}, tools: map[string]struct{}{}}
}

func rememberKey(sessionID, part string) string { return sessionID + "\x00" + part }

// ParseRememberScope maps user input to a scope; "" means ScopeCall.
func ParseRememberScope(s string) (RememberScope, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "call", "once", "same":
		return ScopeCall, nil
	case "tool", "session", "always":
		return ScopeTool, nil
	}
	return "", fmt.Errorf("unknown scope %q (call or tool)", s)
}

// RememberApproval records that the user approved this call and wants the same
// kind of call let through without asking for the rest of the session. It reads
// the process-wide grants; an owner uses Grants.RememberApproval.
func RememberApproval(sessionID, toolName, argumentsJSON string, scope RememberScope) error {
	return defaultGrants.RememberApproval(sessionID, toolName, argumentsJSON, scope)
}

func (s *rememberedStore) remember(sessionID, toolName, argumentsJSON string, scope RememberScope) error {
	if strings.TrimSpace(sessionID) == "" {
		return fmt.Errorf("cannot remember an approval without a session")
	}
	if strings.TrimSpace(toolName) == "" {
		return fmt.Errorf("tool name is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch scope {
	case ScopeTool:
		if neverRememberToolWide[toolName] {
			return fmt.Errorf("%s cannot be allowed for every call: one approval would be too broad. Remember just this call instead", toolName)
		}
		s.tools[rememberKey(sessionID, toolName)] = struct{}{}
	case ScopeCall:
		s.calls[rememberKey(sessionID, ComputePayloadHash(toolName, argumentsJSON))] = struct{}{}
	default:
		return fmt.Errorf("unknown remember scope %q", scope)
	}
	return nil
}

// IsRemembered reports whether the user already approved this call.
func IsRemembered(sessionID, toolName, argumentsJSON string) bool {
	return defaultGrants.IsRemembered(sessionID, toolName, argumentsJSON)
}

func (s *rememberedStore) isRemembered(sessionID, toolName, argumentsJSON string) bool {
	if strings.TrimSpace(sessionID) == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.tools[rememberKey(sessionID, toolName)]; ok && !neverRememberToolWide[toolName] {
		return true
	}
	_, ok := s.calls[rememberKey(sessionID, ComputePayloadHash(toolName, argumentsJSON))]
	return ok
}

// ForgetRemembered drops everything remembered for a session (new chat,
// policy change, "revoke" in the UI).
func ForgetRemembered(sessionID string) { defaultGrants.ForgetRemembered(sessionID) }

func (s *rememberedStore) forget(sessionID string) {
	prefix := sessionID + "\x00"
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.calls {
		if strings.HasPrefix(k, prefix) {
			delete(s.calls, k)
		}
	}
	for k := range s.tools {
		if strings.HasPrefix(k, prefix) {
			delete(s.tools, k)
		}
	}
}

// RememberedTools lists the tools allowed session-wide (for a settings view).
func RememberedTools(sessionID string) []string { return defaultGrants.RememberedTools(sessionID) }

func (s *rememberedStore) toolNames(sessionID string) []string {
	prefix := sessionID + "\x00"
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for k := range s.tools {
		if strings.HasPrefix(k, prefix) {
			out = append(out, strings.TrimPrefix(k, prefix))
		}
	}
	return out
}
