package declaredtool

import (
	"context"
	"encoding/json"
	"fmt"

	"agentgo/internal/governance"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	jsonschema "github.com/eino-contrib/jsonschema"
)

// Tool is one declaration turned into a tool the runtime can register. It is the adapter that makes a
// file entry indistinguishable from a built-in once it is registered: same Info, same InvokableRun,
// same governance declaration.
type Tool struct {
	decl  DeclaredTool
	info  *schema.ToolInfo
	runFn func(ctx context.Context, argumentsInJSON string) (string, error)
}

// NewTool builds the adapter. It validates first: a declaration that cannot be trusted must not become
// a tool, because by the time the model sees it, it is already too late to refuse.
func NewTool(d DeclaredTool) (*Tool, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}

	info := &schema.ToolInfo{
		Name: d.Name,
		Desc: d.Description,
	}
	if d.Parameters != nil {
		raw, err := json.Marshal(d.Parameters)
		if err != nil {
			return nil, fmt.Errorf("tool %q parameters: %w", d.Name, err)
		}
		// The schema is passed through as written. A declared tool is not generic-inferred, so there is
		// no Go type to derive it from; what the author wrote is what the model sees.
		var js jsonschema.Schema
		if err := json.Unmarshal(raw, &js); err != nil {
			return nil, fmt.Errorf("tool %q parameters is not a JSON Schema: %w", d.Name, err)
		}
		info.ParamsOneOf = schema.NewParamsOneOfByJSONSchema(&js)
	}

	var runFn func(context.Context, string) (string, error)
	switch d.Backend {
	case BackendHTTP:
		runFn = func(ctx context.Context, in string) (string, error) { return runHTTP(ctx, d, in) }
	case BackendCommand:
		runFn = func(ctx context.Context, in string) (string, error) { return runCommand(ctx, d, in) }
	default:
		return nil, fmt.Errorf("tool %q has backend %q", d.Name, d.Backend)
	}

	return &Tool{decl: d, info: info, runFn: runFn}, nil
}

// Info reports the tool to the model.
func (t *Tool) Info(context.Context) (*schema.ToolInfo, error) {
	if t == nil || t.info == nil {
		return nil, fmt.Errorf("declared tool is not built")
	}
	return t.info, nil
}

// InvokableRun runs the declared backend. Arguments are the model's JSON, passed through unchanged to
// the backend: this adapter does not reinterpret them, so what the schema promises is what arrives.
func (t *Tool) InvokableRun(ctx context.Context, argumentsInJSON string, _ ...tool.Option) (string, error) {
	if t == nil || t.runFn == nil {
		return "", fmt.Errorf("declared tool is not built")
	}
	// A malformed argument string is the model's mistake and it can fix it, so the error says so
	// rather than being swallowed into a generic failure.
	if argumentsInJSON != "" && !json.Valid([]byte(argumentsInJSON)) {
		return "", fmt.Errorf("tool %q: arguments are not valid JSON", t.decl.Name)
	}
	return t.runFn(ctx, argumentsInJSON)
}

// Declaration is the source, for the governance declaration and for a dump.
func (t *Tool) Declaration() DeclaredTool {
	if t == nil {
		return DeclaredTool{}
	}
	return t.decl
}

// RiskLabel is the declaration's risk in governance's vocabulary, for tools.Declare.
func (t *Tool) RiskLabel() governance.RiskLevel {
	if t == nil {
		return governance.RiskLow
	}
	return t.decl.RiskOrLow()
}

var _ tool.InvokableTool = (*Tool)(nil)
