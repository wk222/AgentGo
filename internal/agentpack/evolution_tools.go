package agentpack

import (
	"context"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/components/tool/utils"

	"agentgo/internal/nodeforge"
	"agentgo/internal/tools"
)

// VersionRequest is the input of manage_extension_versions.
type VersionRequest struct {
	Action    string   `json:"action" jsonschema:"description=list, snapshot, restore, or validate"`
	ID        string   `json:"id,omitempty"`
	Title     string   `json:"title,omitempty"`
	Workflows []string `json:"workflows,omitempty"`
	Tools     []string `json:"tools,omitempty"`
	InnerApps []string `json:"innerapps,omitempty"`
	Skills    []string `json:"skills,omitempty"`
}

// VersionCommand runs one manage_extension_versions action.
func (e *Engine) VersionCommand(ctx context.Context, in VersionRequest) map[string]any {
	result := map[string]any{"success": true}
	var err error
	switch strings.ToLower(in.Action) {
	case "list":
		result["versions"], err = e.Versions()
	case "snapshot":
		result["version"], err = e.Snapshot(ctx, ExportRequest{Title: in.Title, Workflows: in.Workflows, Tools: in.Tools, InnerApps: in.InnerApps, Skills: in.Skills, IncludeDependencies: true})
	case "restore":
		result["result"], err = e.Restore(ctx, in.ID)
	case "validate":
		var p string
		p, err = e.versionPath(in.ID)
		if err == nil {
			report := Validate(p)
			result["validation"] = report
			result["success"] = report.OK
		}
	default:
		err = fmt.Errorf("unknown action; use list, snapshot, restore or validate")
	}
	if err != nil {
		result["success"] = false
		result["error"] = err.Error()
	}
	return result
}

// RegisterEvolutionTools registers the tools with which the agent extends AgentGo: versions, workflow saving, custom nodes and the catalog.
func RegisterEvolutionTools(reg *tools.Registry, e *Engine) error {
	versionTool, err := utils.InferTool("manage_extension_versions",
		"Manage local versions of generated tools, workflows, inner apps (including UI pages and agent profiles), and skills. Snapshot EXISTING artifacts before changing them, snapshot a verified result after completion. restore creates a backup before replacing current contents. validate checks structure, not runtime behavior.",
		func(ctx context.Context, in VersionRequest) (map[string]any, error) {
			return e.VersionCommand(ctx, in), nil
		})
	if err != nil {
		return err
	}
	reg.AddTool(versionTool)
	if err := registerSaveWorkflowTool(reg, e); err != nil {
		return err
	}
	if err := nodeforge.RegisterTools(reg, e.nodeDeps); err != nil {
		return err
	}
	return registerCatalogTool(reg, e)
}
