package tools

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"agentgo/internal/governance"
)

// A team member runs in a conversation of its own, "<manager session>:sub[:<name>][~<n>]". A tool created from
// such a conversation is marked with the member that made it (DynamicToolDef.CreatedBy); that mark is what the
// person may delete from the UI. Tools the person or the manager made, and every built-in, carry no mark and are
// never deletable through DeleteMemberTool.

var memberSession = regexp.MustCompile(`:sub(?::([^~]*))?(?:~\d+)?$`)

const unnamedMember = "成员"

// MemberOfSession names the member whose conversation sessionID is, or "" when it is not a member's.
func MemberOfSession(sessionID string) string {
	m := memberSession.FindStringSubmatch(sessionID)
	if m == nil {
		return ""
	}
	if name := strings.TrimSpace(m[1]); name != "" {
		return name
	}
	return unnamedMember
}

// creatorOf is the mark for a tool created by the call running in ctx.
func creatorOf(ctx context.Context) string {
	return MemberOfSession(governance.SessionIDFromContext(ctx))
}

// ListMemberTools returns the tools members made, newest first.
func ListMemberTools(store *DynamicStore) ([]DynamicToolDef, error) {
	if store == nil {
		return nil, nil
	}
	all, err := store.List()
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, d := range all {
		if d.CreatedBy != "" {
			out = append(out, d)
		}
	}
	return out, nil
}

// DeleteMemberTool removes a tool a member made: the registration first (so nothing can call it any more), then
// the stored definition. It refuses a tool without a member's mark, and one that is not in the store.
func DeleteMemberTool(store *DynamicStore, reg *Registry, name string) error {
	name = strings.TrimSpace(name)
	if store == nil || reg == nil {
		return fmt.Errorf("工具库不可用")
	}
	def, err := store.Get(name)
	if err != nil {
		return fmt.Errorf("没有找到工具「%s」", name)
	}
	if def.CreatedBy == "" {
		return fmt.Errorf("「%s」不是成员自制的工具，不能在这里删除", name)
	}
	reg.RemoveDynamicTool(name)
	return store.Delete(name)
}
