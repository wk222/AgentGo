package bridge

import (
	"context"
	"time"

	"agentgo/internal/fastmodel"
)

// The small asks that run outside the agent loop read a lot before they write a
// little (a week of journals, a memory snapshot), so they need far more room
// than the channel default: time to first token grows with the prompt.
const (
	backgroundTaskTimeout    = 90 * time.Second
	backgroundFirstTokenWait = 20 * time.Second
)

// fastTask runs one background ask on the fast-model channel. The caller
// decides what an unavailable channel means: the memory stages want no caller
// at all, the automatic upkeep wants an empty answer.
func (rt *Runtime) fastTask(ctx context.Context, label, system, user string) (string, error) {
	res, err := rt.fastModel().Generate(ctx, fastmodel.Task{
		System:           system,
		User:             user,
		Label:            label,
		Timeout:          backgroundTaskTimeout,
		FirstTokenBudget: backgroundFirstTokenWait,
	})
	if err != nil {
		return "", err
	}
	return res.Text, nil
}
