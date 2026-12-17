package agent

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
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

// promptSectionSet is a Runner's registered sections; its zero value is empty and ready.
type promptSectionSet struct {
	mu    sync.RWMutex
	seq   int64
	items []registeredPromptSection
}

// add registers sec (replacing an earlier section with the same non-empty ID) and returns the
// dispose function that removes exactly this registration.
func (p *promptSectionSet) add(sec PromptSection) func() {
	p.mu.Lock()
	p.seq++
	seq := p.seq
	if sec.ID != "" {
		filtered := p.items[:0]
		for _, item := range p.items {
			if item.sec.ID != sec.ID {
				filtered = append(filtered, item)
			}
		}
		p.items = filtered
	}
	p.items = append(p.items, registeredPromptSection{seq: seq, sec: sec})
	p.mu.Unlock()

	return func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		for i, item := range p.items {
			if item.seq == seq {
				p.items = append(p.items[:i], p.items[i+1:]...)
				break
			}
		}
	}
}

func (p *promptSectionSet) snapshot() []registeredPromptSection {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return append([]registeredPromptSection(nil), p.items...)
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

	return r.promptSecs.add(sec)
}

// PromptSectionsBlock renders all active registered prompt sections ordered by Priority.
func (r *Runner) PromptSectionsBlock(sessionID string) string {
	if r == nil {
		return ""
	}
	items := r.promptSecs.snapshot()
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
