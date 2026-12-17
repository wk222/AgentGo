package bridge

import (
	"context"
	"testing"

	"agentgo/internal/governance"
	"agentgo/internal/officedoc"
)

// Every Office tool is declared with the risk its effect deserves; the paid one asks in every control mode.
func TestOfficeToolsAreDeclaredWithTheRiskOfTheirEffect(t *testing.T) {
	ts, err := officedoc.Tools(officedoc.Env{Resolve: func(string) (string, error) { return "", nil }})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]governance.RiskLevel{
		officedoc.ToolGenerateImage: governance.RiskHigh,
		officedoc.ToolRenderPptx:    governance.RiskMedium,
		officedoc.ToolExportPptxPdf: governance.RiskMedium,
		officedoc.ToolReadXlsx:      governance.RiskLow,
		officedoc.ToolInspectPptx:   governance.RiskLow,
		officedoc.ToolCreatePptx:    governance.RiskMedium,
		officedoc.ToolEditPptx:      governance.RiskMedium,
	}
	seen := map[string]bool{}
	for _, bt := range ts {
		info, _ := bt.Info(context.Background())
		spec := officedocSpec(info.Name)
		seen[info.Name] = true
		if level, ok := want[info.Name]; ok && spec.Risk != level {
			t.Errorf("%s is declared %s, want %s", info.Name, spec.Risk, level)
		}
		if spec.Mutating == officedoc.ReadOnly(info.Name) {
			t.Errorf("%s: Mutating=%v but ReadOnly=%v", info.Name, spec.Mutating, officedoc.ReadOnly(info.Name))
		}
		if spec.Risk == governance.RiskLow && spec.Mutating {
			t.Errorf("%s writes a file but is declared LOW", info.Name)
		}
	}
	for name := range want {
		if !seen[name] {
			t.Errorf("%s is not an Office tool any more: the table above is stale", name)
		}
	}

	// A HIGH declaration is what makes "open" mode ask: through the real policy, for every mode.
	traits := governance.NewTraitRegistry()
	spec := officedocSpec(officedoc.ToolGenerateImage)
	traits.Register(spec.Name, governance.ToolTraits{Source: spec.Source, Mutating: spec.Mutating, Risk: spec.Risk})
	for _, mode := range []string{"strict", "balanced", "open"} {
		p := governance.BuildPolicy(mode, "")
		p.Traits = traits
		if !p.RequiresApprovalFor(context.Background(), officedoc.ToolGenerateImage, governance.ToolControlDecision{Allowed: true}) {
			t.Errorf("%s mode does not ask before a paid picture", mode)
		}
	}
	medium := officedocSpec(officedoc.ToolRenderPptx)
	traits.Register(medium.Name, governance.ToolTraits{Source: medium.Source, Mutating: medium.Mutating, Risk: medium.Risk})
	open := governance.BuildPolicy("open", "")
	open.Traits = traits
	if open.RequiresApprovalFor(context.Background(), officedoc.ToolRenderPptx, governance.ToolControlDecision{Allowed: true}) {
		t.Error("the control: a MEDIUM tool is not asked about in open mode, so the HIGH declaration is what changes it")
	}
}
