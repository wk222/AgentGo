package agentpack

import (
	"context"

	"github.com/cloudwego/eino/components/tool/utils"

	"agentgo/internal/nodeforge"
	"agentgo/internal/tools"
	"agentgo/internal/workflow"
)

// registerSaveWorkflowTool registers save_workflow_definition: lint, snapshot the previous definition, save, reload.
func registerSaveWorkflowTool(reg *tools.Registry, e *Engine) error {
	save, err := utils.InferTool("save_workflow_definition",
		"Save and hot-register a complete workflow definition with explicit id, name, nodes and edges. Preserves arbitrary node ids and branches. Automatically snapshots an existing definition before replacement. "+
			"Checks graph structure AND references before saving: node types, tool names, sub-workflows, custom nodes (type custom:<id>, see list_workflow_nodes and define_workflow_node), and workflows that would run themselves; problems are listed and nothing is saved. Saving does not run the workflow; the result's run_with says how to run it.",
		func(ctx context.Context, in struct {
			Definition workflow.Definition `json:"definition"`
		}) (map[string]any, error) {
			d := in.Definition
			if err := ValidateWorkflow(d); err != nil {
				return map[string]any{"success": false, "error": err.Error()}, nil
			}
			if e.WF == nil {
				return map[string]any{"success": false, "error": "workflow store unavailable"}, nil
			}
			issues := workflow.Lint(d, nodeforge.New(e.nodeDeps()).LintEnv())
			if len(workflow.LintErrors(issues)) > 0 {
				return map[string]any{
					"success": false,
					"error":   "the workflow has problems; nothing was saved:\n" + workflow.FormatLint(issues),
					"issues":  issues,
				}, nil
			}
			if _, err := e.WF.Get(d.ID); err == nil {
				if _, err := e.Snapshot(ctx, ExportRequest{Title: "修改前：" + d.Name, Workflows: []string{d.ID}}); err != nil {
					return map[string]any{"success": false, "error": err.Error()}, nil
				}
			}
			if err := e.WF.Save(d); err != nil {
				return map[string]any{"success": false, "error": err.Error()}, nil
			}
			if e.OnReload != nil {
				if err := e.OnReload(); err != nil {
					return map[string]any{"success": false, "error": "saved but reload failed: " + err.Error()}, nil
				}
			}
			out := map[string]any{
				"success":    true,
				"id":         d.ID,
				"validation": "structure and references checked; nothing has been run yet",
				// The run tool is registered now, but tool_search builds its index when a turn starts,
				// so it is only listed from the next turn on.
				"run_with": "workflow_" + workflow.SafeToolName(d.Name, d.ID) + " (found with tool_search from the next turn), or run_workflow with this id where your toolset has it",
			}
			if len(issues) > 0 {
				out["warnings"] = issues
			}
			return out, nil
		})
	if err != nil {
		return err
	}
	reg.AddTool(save)
	return nil
}
