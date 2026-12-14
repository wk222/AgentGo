package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"

	"agentgo/internal/tools"
)

// A model sometimes calls a tool that is not there: a name from another product's toolset, a name it made
// up, or a tool it registered a moment ago that this turn's tool node was built without. The tool node's own
// answer to that is an error that ends the whole turn, so an invented name cost the user the entire run, and
// what followed was a chat with no tools that described the work in prose as if it had been done. Seen live:
// "tool todo not found in toolsNode indexes", "tool debug_args not found in toolsNode indexes".
//
// Answered as a tool result instead, the model reads what happened and carries on. A tool that has been
// registered since the node was built is simply run: the registry, filtered for the session's mode exactly
// as the node's own list was, is asked again at the moment of the call.

// toolsNodeConfig is the tool node configuration every agent build starts from.
func (r *Runner) toolsNodeConfig(tools []tool.BaseTool) compose.ToolsNodeConfig {
	return compose.ToolsNodeConfig{Tools: tools, UnknownToolsHandler: r.unknownToolHandler()}
}

// unknownToolHandler answers a call to a tool the node was built without.
func (r *Runner) unknownToolHandler() func(ctx context.Context, name, input string) (string, error) {
	return func(ctx context.Context, name, input string) (string, error) {
		if name == runtimeCheckTool {
			if notice, ok := runtimeCheckReply(input); ok {
				return notice, nil // the completion gate's own call: its result is the notice
			}
		}
		var others []string
		for _, t := range toolsCallableInMode(r.toolReg, SessionModeFromContext(ctx)) {
			info, err := t.Info(ctx)
			if err != nil || info == nil {
				continue
			}
			if inv, ok := t.(tool.InvokableTool); ok && info.Name == name {
				return inv.InvokableRun(ctx, input)
			}
			others = append(others, info.Name)
		}
		return unknownToolReply(name, others), nil
	}
}

// toolsCallableInMode is every tool the session's mode lets the model call: the ones it sees from the first
// turn and the ones it finds through tool_search. RegistryToolsForMode is only the first of the two, because the
// second kind is added to the tool node by the toolsearch middleware when the agent is built, which is exactly
// the step a tool registered later has missed. The mode's filters are the same ones: a tool that would have
// been left out of the node is left out here too, so a read-only canvas does not gain a way to call a tool
// that writes.
func toolsCallableInMode(reg *tools.Registry, sm SessionMode) []tool.BaseTool {
	if reg == nil {
		return nil
	}
	decl := reg.Declarations()
	all := append(reg.GetStaticToolsForMode(sm.StaticToolAllowlistIn(decl)),
		reg.GetDynamicToolsForMode(func(name string) bool { return sm.AllowsDynamicToolIn(name, decl) })...)
	return filterByAccess(all, sm.toolAccessIn(true, decl))
}

// unknownToolReply tells the model that nothing ran, and which tools are closest to what it asked for.
func unknownToolReply(name string, available []string) string {
	msg := fmt.Sprintf("There is no tool named %q in this session, so nothing ran.", name)
	if near := nearestToolNames(name, available, 5); len(near) > 0 {
		msg += " The closest tools are: " + strings.Join(near, ", ") + "."
	}
	msg += " Choose from the tools in your tool definitions, and do not call this name again."
	out, _ := json.Marshal(map[string]string{"error": "unknown_tool", "message": msg})
	return string(out)
}

// nearestToolNames picks up to n names that look like the one asked for: it contains the name, is contained
// in it, or shares a word with it. Names that share nothing are not offered, because a wrong suggestion is
// worse than none.
func nearestToolNames(name string, available []string, n int) []string {
	want := strings.ToLower(strings.TrimSpace(name))
	if want == "" {
		return nil
	}
	type scored struct {
		name  string
		score int
	}
	var found []scored
	seen := map[string]bool{}
	for _, have := range available {
		if seen[have] {
			continue // a tool can be in both of the lists the caller put together
		}
		seen[have] = true
		low := strings.ToLower(have)
		score := 0
		if len(want) >= 4 && strings.Contains(low, want) {
			score += 3
		}
		if len(low) >= 4 && strings.Contains(want, low) {
			score += 3
		}
		for _, word := range strings.FieldsFunc(low, func(r rune) bool { return r == '_' || r == '-' || r == '.' || r == ' ' }) {
			if len(word) >= 4 && strings.Contains(want, word) {
				score += 2
			}
		}
		if score > 0 {
			found = append(found, scored{have, score})
		}
	}
	if len(found) == 0 {
		return nil
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].score != found[j].score {
			return found[i].score > found[j].score
		}
		return found[i].name < found[j].name
	})
	if len(found) > n {
		found = found[:n]
	}
	out := make([]string, len(found))
	for i, f := range found {
		out[i] = f.name
	}
	return out
}
