package agentpack

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/cloudwego/eino/components/tool/utils"

	"agentgo/internal/skills"
	"agentgo/internal/tools"
	"agentgo/internal/workflow"
)

// registerCatalogTool registers extension_catalog, the agent's index of what it has generated so far.
func registerCatalogTool(reg *tools.Registry, e *Engine) error {
	catalog, err := utils.InferTool("extension_catalog",
		"List generated capabilities and the tools available for extending AgentGo without modifying its Eino runtime. Use create_tool, scaffold_inner_app/update_inner_app_file/verify_inner_app, save_workflow_definition, define_workflow_node (reusable workflow nodes with typed inputs/outputs), evolve_skill, and manage_extension_versions. Native Go changes require rebuilding."+processAppCatalogHint(),
		func(ctx context.Context, in struct{}) (string, error) {
			data, err := e.Catalog(ctx)
			if err != nil {
				return "", err
			}
			b, _ := json.Marshal(data)
			return string(b), nil
		})
	if err != nil {
		return err
	}
	reg.AddTool(catalog)
	return nil
}

// Catalog lists the generated tools, workflows, custom nodes, inner apps and skills.
func (e *Engine) Catalog(ctx context.Context) (map[string]any, error) {
	out := map[string]any{}
	if e.Dyn != nil {
		items, err := e.Dyn.List()
		if err != nil {
			return nil, err
		}
		list := []map[string]string{}
		for _, d := range items {
			list = append(list, map[string]string{"name": d.Name, "description": d.Description})
		}
		out["tools"] = list
	}
	if e.WF != nil {
		items, err := e.WF.List()
		if err != nil {
			return nil, err
		}
		list := []map[string]string{}
		for _, d := range items {
			list = append(list, map[string]string{"id": d.ID, "name": d.Name, "description": d.Description})
		}
		out["workflows"] = list
		if nodes, err := e.WF.ListNodes(false); err == nil && len(nodes) > 0 {
			nodeList := []map[string]string{}
			for _, n := range nodes {
				nodeList = append(nodeList, map[string]string{"id": n.ID, "description": n.Description, "use_as": "type " + workflow.CustomNodePrefix + n.ID})
			}
			out["workflow_nodes"] = nodeList
		}
	}
	if e.Apps != nil {
		items, err := e.Apps.List(ctx, 1000)
		if err != nil {
			return nil, err
		}
		list := []map[string]string{}
		for _, d := range items {
			entry := map[string]string{"name": d.Name, "kind": d.Kind, "description": d.Description}
			if strings.EqualFold(strings.TrimSpace(d.Kind), "process") && len(d.Exports) > 0 {
				entry["actions"] = strings.Join(d.Exports, ", ")
			}
			list = append(list, entry)
		}
		out["apps"] = list
		if guide := processAppCatalogGuide(); guide != "" {
			out["process_apps"] = guide
		}
	}
	loader := skills.NewLoader(e.Workspace)
	skillItems := []map[string]string{}
	for _, d := range loader.Reload() {
		skillItems = append(skillItems, map[string]string{"name": d.Name, "description": d.Description})
	}
	out["skills"] = skillItems
	out["runtime_boundary"] = "Generated Python tools, UI apps, agent apps, workflows and skills are hot-loaded. Eino and native Go code require a rebuild."
	return out, nil
}
