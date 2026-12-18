//go:build !no_geminiweb

package mate

import (
	"agentgo/internal/extension"
	"agentgo/products/mate/extensions/geminiweb"
)

// Only Mate installs this adapter. The stock AgentGo frontend/runtime is unchanged.
func init() { extension.Register(&geminiweb.Extension{}) }
