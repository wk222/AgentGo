package agent

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// PromptSection contributes a dynamic ordered block to the system prompt of a run.
// Modeled after microkernel prompt seams: each extension/plugin registers sections with
// an idempotent dispose function so hot-reloading cleanly withdraws or updates them.
type PromptSection struct {
	ID       string
	Title    string
	Priority int // lower runs first; 0 defaults to 100
	Render   func(sessionID string) string
}

type registeredPromptSection struct {
	seq int64
	sec PromptSection
}

type promptSectionsCtxKey struct{}

func withPromptSectionsBlock(ctx context.Context, block string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, promptSectionsCtxKey{}, strings.TrimSpace(block))
}

func promptSectionsFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	s, _ := ctx.Value(promptSectionsCtxKey{}).(string)
	return s
}

// RegisterPromptSection registers a system prompt section on the Runner and returns an
// idempotent dispose function that removes that exact registration. If sec.ID is non-empty,
// any earlier registration with the same ID is replaced cleanly.
func (r *Runner) RegisterPromptSection(sec PromptSection) func() {
	if r == nil || sec.Render == nil {
		return func() {}
	}
	if sec.Priority == 0 {
		sec.Priority = 100
	}
	sec.ID = strings.TrimSpace(sec.ID)
	sec.Title = strings.TrimSpace(sec.Title)

	r.promptSecMu.Lock()
	r.promptSecSeq++
	seq := r.promptSecSeq
	if sec.ID != "" {
		filtered := r.promptSections[:0]
		for _, item := range r.promptSections {
			if item.sec.ID != sec.ID {
				filtered = append(filtered, item)
			}
		}
		r.promptSections = filtered
	}
	r.promptSections = append(r.promptSections, registeredPromptSection{seq: seq, sec: sec})
	r.promptSecMu.Unlock()

	return func() {
		r.promptSecMu.Lock()
		defer r.promptSecMu.Unlock()
		for i, item := range r.promptSections {
			if item.seq == seq {
				r.promptSections = append(r.promptSections[:i], r.promptSections[i+1:]...)
				break
			}
		}
	}
}

// PromptSectionsBlock renders all active registered prompt sections ordered by Priority.
func (r *Runner) PromptSectionsBlock(sessionID string) string {
	if r == nil {
		return ""
	}
	r.promptSecMu.RLock()
	items := append([]registeredPromptSection(nil), r.promptSections...)
	r.promptSecMu.RUnlock()
	if len(items) == 0 {
		return ""
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].sec.Priority != items[j].sec.Priority {
			return items[i].sec.Priority < items[j].sec.Priority
		}
		return items[i].seq < items[j].seq
	})

	var blocks []string
	for _, item := range items {
		body := strings.TrimSpace(renderSectionSafe(item.sec.Render, sessionID))
		if body == "" {
			continue
		}
		if item.sec.Title != "" {
			blocks = append(blocks, fmt.Sprintf("## %s\n%s", item.sec.Title, body))
		} else {
			blocks = append(blocks, body)
		}
	}
	return strings.Join(blocks, "\n\n")
}

func renderSectionSafe(fn func(string) string, sessionID string) (out string) {
	defer func() {
		if recover() != nil {
			out = ""
		}
	}()
	return fn(sessionID)
}
