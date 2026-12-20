package agent

import (
	"context"
	"slices"
	"sort"
	"strings"
	"sync"

	einotool "github.com/cloudwego/eino/components/tool"
)

// A run can be told to go without some tools whatever its profile allows: a conversation the app starts on
// behalf of an extension (a group-chat reaction, say) reads text written by people the user does not control, so
// it must not hold a shell, a script runner or a git push even though the same profile would give them to the user.
// The tools are hidden through the one visibility rule (toolAccess), so the first-turn list, tool_search, the
// code-mode host, the late-tool pass and the unknown-tool fallback all lose them together.

type deniedToolsKey struct{}

// WithDeniedTools makes every run under ctx go without the named tools. Names add up across calls.
func WithDeniedTools(ctx context.Context, names ...string) context.Context {
	if len(names) == 0 {
		return ctx
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, deniedToolsKey{}, append(deniedToolsFromContext(ctx), names...))
}

func deniedToolsFromContext(ctx context.Context) []string {
	if ctx == nil {
		return nil
	}
	names, _ := ctx.Value(deniedToolsKey{}).([]string)
	return names
}

// sessionDenials remembers, per conversation, the tools it was started without. A run that picks the conversation up
// again later (an approval answered in the UI, an interrupt resumed) starts from a fresh context that no longer
// carries the list, so the list has to live with the session (and, through the sessions store, across restarts).
// The zero value is ready to use.
type sessionDenials struct {
	mu   sync.Mutex
	byID map[string][]string
}

// remember adds names to the session's list and returns the whole list plus the names that were new.
func (d *sessionDenials) remember(sessionID string, names []string) (all, added []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, n := range names {
		if !slices.Contains(d.byID[sessionID], n) {
			if d.byID == nil {
				d.byID = map[string][]string{}
			}
			d.byID[sessionID] = append(d.byID[sessionID], n)
			added = append(added, n)
		}
	}
	return append([]string(nil), d.byID[sessionID]...), added
}

// deniedFor is the list a run in sessionID goes without: what its context says plus what the session was started without.
func (r *Runner) deniedFor(ctx context.Context, sessionID string) []string {
	names := deniedToolsFromContext(ctx)
	sessionID = strings.TrimSpace(sessionID)
	if r == nil || sessionID == "" {
		return names
	}
	all, added := r.denials.remember(sessionID, names)
	r.persistDenials(sessionID, added)
	return all
}

// WithDenied returns the mode with names added to the tools it hides.
func (m SessionMode) WithDenied(names ...string) SessionMode {
	set := m.deniedSet()
	for _, n := range names {
		if n = strings.ToLower(strings.TrimSpace(n)); n != "" {
			if set == nil {
				set = map[string]bool{}
			}
			set[n] = true
		}
	}
	list := make([]string, 0, len(set))
	for n := range set {
		list = append(list, n)
	}
	sort.Strings(list)
	m.Deny = strings.Join(list, ",")
	return m
}

// Denies reports whether the mode hides the tool.
func (m SessionMode) Denies(name string) bool {
	return m.deniedSet()[strings.ToLower(strings.TrimSpace(name))]
}

func (m SessionMode) deniedSet() map[string]bool {
	if m.Deny == "" {
		return nil
	}
	parts := strings.Split(m.Deny, ",")
	set := make(map[string]bool, len(parts))
	for _, n := range parts {
		set[n] = true
	}
	return set
}

// withoutDeniedTools drops the tools the run must not see from an already assembled list.
func withoutDeniedTools(list []einotool.BaseTool, a toolAccess) []einotool.BaseTool {
	if len(a.denied) == 0 {
		return list
	}
	out := make([]einotool.BaseTool, 0, len(list))
	for _, t := range list {
		if info, err := t.Info(context.Background()); err == nil && info != nil && a.denied[strings.ToLower(info.Name)] {
			continue
		}
		out = append(out, t)
	}
	return out
}
