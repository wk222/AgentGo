package bridge

import (
	"context"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"time"

	"agentgo/internal/artifact"
	"agentgo/internal/config"
	"agentgo/internal/governance"
	"agentgo/internal/officedoc"
	"agentgo/internal/officedoc/imagegen"
	"agentgo/internal/officedoc/render"
	"agentgo/internal/plugin"
	"agentgo/internal/tools"
)

// officedocEnv is what the plugin needs from the app.
type officedocEnv struct {
	WorkspaceRoot func() string    // current workspace, read on every call
	Endpoint      func() LLMConfig // model endpoint and key generate_image reuses, read on every call
}

func (s *AppService) officedocEnv() officedocEnv {
	if s.rt == nil {
		return officedocEnv{}
	}
	return officedocEnv{WorkspaceRoot: s.rt.WorkspaceRoot, Endpoint: s.rt.LLMConfig}
}

// officedocSpec is what the policy is told about an Office tool. The writers change a file in the workspace and are
// MEDIUM; the readers change nothing and are LOW. render_pptx leaves the deck alone but starts another program, so it
// stays MEDIUM; generate_image bills every new picture, so it is HIGH: it asks in every control mode, "open" included.
func officedocSpec(name string) tools.Spec {
	spec := tools.Spec{Name: name, Source: officedoc.Source, Deferred: true, Mutating: true, Risk: governance.RiskMedium}
	if officedoc.ReadOnly(name) {
		spec.Mutating, spec.Risk = false, governance.RiskLow
	}
	if name == officedoc.ToolRenderPptx {
		spec.Risk = governance.RiskMedium
	}
	if name == officedoc.ToolGenerateImage {
		spec.Risk = governance.RiskHigh
	}
	return spec
}

// officedocPlugin contributes native Office tools: create_docx, create_xlsx,
// read_xlsx, edit_xlsx, create_pptx and inspect_pptx. Everything runs in-process
// in Go: no Office install, no Python or Node and no sidecar, so it works on an
// intranet PC that cannot download anything. Files are read and written inside
// the current workspace only. The tools are held behind tool_search (their
// schemas are 24 000 bytes, and most conversations never touch an Office file;
// AGENTGO_EAGER_TOOLS=officedoc sends them on every request). The
// writers (create_*, edit_xlsx) are held back in the read-only canvas, go
// through approval like other file writes and are MEDIUM risk; the readers
// (read_xlsx, inspect_pptx) change nothing, stay available in the read-only
// canvas and are LOW risk.
//
//	AGENTGO_OFFICEDOC=0  disable the plugin
func officedocPlugin(env officedocEnv) (plugin.Plugin, bool) {
	if env.WorkspaceRoot == nil || !config.OfficeDoc.On() {
		return plugin.Plugin{}, false
	}
	return plugin.Plugin{
		Name:   "officedoc",
		Inject: []string{svcTools},
		Apply: func(c *plugin.Context) error {
			reg, err := plugin.Use[*tools.Registry](c, svcTools)
			if err != nil {
				return err
			}
			// Resolved per call: a workspace switch needs no rebinding.
			resolve := func(rel string) (string, error) {
				root := strings.TrimSpace(env.WorkspaceRoot())
				if root == "" {
					return "", fmt.Errorf("no workspace selected")
				}
				return tools.ResolveWorkspaceFile(root, rel)
			}
			// Writing a document hands it over on its own. Delivering a finished file
			// used to be a separate tool (deliver_file) the model had to remember to call after create_docx: measured with
			// qwen3.7-max it wrote the .docx, said "文件路径为 …" and stopped, so the 产物 panel stayed empty. The title is
			// the same one deliver_file would use: the file's own name.
			deliver := func(ctx context.Context, abs, rel string) {
				if _, err := artifact.Deliver(ctx, abs, ""); err != nil {
					log.Printf("[officedoc] %s was written but not recorded as a deliverable: %v", rel, err)
				}
			}
			oenv := officedoc.Env{Resolve: resolve, Deliver: deliver}
			if config.PptxRender.On() {
				// The pictures live in the workspace, not the data folder: the model reads them with vision_advisor, and
				// governance keeps its tools out of anything beyond the workspace.
				m := &render.Manager{
					Dir: func() string {
						root := strings.TrimSpace(env.WorkspaceRoot())
						if root == "" {
							return ""
						}
						return filepath.Join(root, ".agentgo", "render")
					},
					Backends: render.DefaultBackends(),
				}
				if m.Available() {
					oenv.Render = m
					oenv.RenderTimeout = time.Duration(max(10, min(600, config.PptxRenderSec.Get()))) * time.Second
				}
			}
			if config.ImageGen.On() && env.Endpoint != nil {
				// The endpoint and key are the chat model's, read on every call: a key set later needs no restart.
				oenv.Images = &imagegen.Client{
					Endpoint: func() (string, string) {
						cfg := env.Endpoint()
						return cfg.APIBase, cfg.APIKey
					},
					Model: config.ImageModel.Get,
				}
				oenv.ImageSize = config.ImageSize.Get
				oenv.ImageTimeout = time.Duration(max(10, min(600, config.ImageTimeoutSec.Get()))) * time.Second
				// Each new picture is billed: the approval says to whom and what, and a picture that already exists is not asked about again.
				c.Contribute("approval-aid", officedoc.ToolGenerateImage, governance.RegisterApprovalAid(officedoc.ToolGenerateImage,
					governance.ApprovalAid{
						Note: oenv.ImageApprovalNote,
						Waive: func(_ context.Context, args string) (bool, string) {
							return oenv.ImageAlreadyMade(args)
						},
					}))
			}
			ts, err := officedoc.Tools(oenv)
			if err != nil {
				return err
			}
			for _, t := range ts {
				info, err := t.Info(context.Background())
				if err != nil {
					return err
				}
				name := info.Name
				if (name == officedoc.ToolRenderPptx || name == officedoc.ToolExportPptxPdf) && oenv.Render == nil {
					continue // no WPS or PowerPoint here: do not offer a tool that can only fail
				}
				if name == officedoc.ToolGenerateImage && oenv.Images == nil {
					continue // switched off: a paid tool is only offered when the user turned it on
				}
				c.Effect("declare:"+name, reg.Declare(officedocSpec(name)))
				reg.AddTool(t)
				c.Contribute("tool", name, func() { reg.RemoveTool(name) })
			}
			log.Printf("[officedoc] %d tools", len(ts))
			return nil
		},
	}, true
}
