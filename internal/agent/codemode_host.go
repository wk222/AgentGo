package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"agentgo/internal/governance"
	"agentgo/internal/tools"
)

// The tool calls of an execute_code script run under the same rules as the model's own: only tools the session's
// mode offers, through the governance pipeline (policy, validators, audit), and never past an approval — see
// governance.WithNoPrompt.
type codeModeHost struct{ r *Runner }

// RegisterCodeModeTool adds execute_code, wired to the runner's session modes and governance.
func RegisterCodeModeTool(reg *tools.Registry, runner *Runner, workspaceRoot func() string) error {
	if reg == nil || runner == nil {
		return nil
	}
	return tools.RegisterCodeModeTool(reg, codeModeHost{r: runner}, workspaceRoot)
}

// offered reports whether the session's mode lists the tool.
func (h codeModeHost) offered(ctx context.Context, name string) bool {
	sm := SessionModeFromContext(ctx)
	if name == tools.CodeModeTool || (name == tools.SubmitPlanTool && !sm.offersPlanTool()) {
		return false
	}
	allow := sm.StaticToolAllowlist()
	if allow != nil && allow[name] {
		return true
	}
	if tools.IsStaticTool(name) {
		return allow == nil
	}
	return sm.AllowsDynamicTool(name)
}

func (h codeModeHost) Call(ctx context.Context, name, argsJSON string) (string, error) {
	if h.r == nil || h.r.queue == nil || h.r.toolReg == nil {
		return "", fmt.Errorf("tool calls from scripts are not available here")
	}
	name = strings.TrimSpace(name)
	if !h.offered(ctx, name) {
		return "", fmt.Errorf("tool %q is not available in this mode", name)
	}
	gov := governance.NewGovernanceMiddleware(h.r.queue, h.r.effectivePolicyForCtx(ctx))
	return tools.GovernedInvokeJSON(governance.WithNoPrompt(ctx), h.r.toolReg, gov, name, argsJSON)
}

func (h codeModeHost) Catalog(ctx context.Context) []tools.CodeModeToolInfo {
	if h.r == nil || h.r.toolReg == nil {
		return nil
	}
	var out []tools.CodeModeToolInfo
	for _, t := range h.r.toolReg.GetAllTools() {
		info, err := t.Info(ctx)
		if err != nil || info == nil || !h.offered(ctx, info.Name) {
			continue
		}
		item := tools.CodeModeToolInfo{Name: info.Name, Description: info.Desc}
		if info.ParamsOneOf != nil {
			if js, err := info.ParamsOneOf.ToJSONSchema(); err == nil && js != nil {
				if b, err := json.Marshal(js); err == nil {
					item.Params = b
				}
			}
		}
		out = append(out, item)
	}
	return out
}
