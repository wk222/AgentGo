package agent

import (
	"context"
	"reflect"
	"strings"

	"github.com/cloudwego/eino/adk"
)

// ownRun makes ctx the start of a run of its own. A member runs inside the manager's tool call, so its context
// carries the manager's place in the graph (the address every interrupt is filed under) and the manager's run
// context. An interrupt raised there is saved under that longer address, and a later resume from the top — which is
// how the person's answer reaches it, long after the manager's turn ended — finds "no state" and panics. Dropping
// both makes the member's checkpoint the same as that of any top-level run, which is what resuming expects. Every
// other value (session, workspace, governance scope, observers) is kept.
func ownRun(ctx context.Context) context.Context {
	return adk.ClearRunCtx(withoutGraphAddress{ctx})
}

// withoutGraphAddress hides the graph address eino keeps in the context. Its key is private to eino, so it is
// recognised by type.
type withoutGraphAddress struct{ context.Context }

func (c withoutGraphAddress) Value(key any) any {
	if t := reflect.TypeOf(key); t != nil && t.Name() == "addrCtxKey" && strings.HasSuffix(t.PkgPath(), "/internal/core") {
		return nil
	}
	return c.Context.Value(key)
}
