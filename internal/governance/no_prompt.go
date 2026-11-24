package governance

import (
	"context"
	"errors"
)

// A call made on the model's behalf from inside a running script (execute_code) cannot stop and wait for the person:
// the script is mid-run, and a pause would leave an approval card for something that has no place to resume. Such a
// call goes through the whole policy pipeline like any other, but when it would need an approval it fails with
// ErrNeedsApproval instead of asking. The model then makes that call directly, where the usual approval card applies.

// ErrNeedsApproval is returned to a call that would have asked the person.
var ErrNeedsApproval = errors.New("this tool needs the user's approval; call it directly (outside execute_code) so they can approve it")

type noPromptKey struct{}

// WithNoPrompt marks ctx so that calls which would ask for approval fail with ErrNeedsApproval instead.
func WithNoPrompt(ctx context.Context) context.Context {
	return context.WithValue(ctx, noPromptKey{}, true)
}

func noPrompt(ctx context.Context) bool {
	v, _ := ctx.Value(noPromptKey{}).(bool)
	return v
}
