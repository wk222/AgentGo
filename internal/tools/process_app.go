package tools

import (
	"context"
	"encoding/json"

	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"

	"agentgo/internal/apps"
	"agentgo/internal/governance"
)

// ProcessAppSource names these tools in audit and in the plugin view.
const ProcessAppSource = "process-apps"

const (
	ScaffoldProcessAppTool = "scaffold_process_app"
	RegisterProcessAppTool = "register_process_app"
	StopProcessAppTool     = "stop_process_app"
	// start and verify are named in governance, which holds them for approval.
	StartProcessAppTool  = governance.StartProcessAppTool
	VerifyProcessAppTool = governance.VerifyProcessAppTool
)

// ProcessAppTool is one tool of the family, with what it declares about itself. The caller publishes the
// declaration before it adds the tool, so the grant that follows already sees the risk.
type ProcessAppTool struct {
	Tool einotool.BaseTool
	Spec Spec
}

// ProcessAppTools builds the tools with which an agent creates, runs and checks a process app: a local
// program that exposes an HTTP interface and describes itself in agentgo-app.json.
//
// What is visible without a search is decided by what the model would not think to look for. "Make me a
// service that sends the daily report" never names a tool, so creating, starting and verifying are
// always visible. Stopping and registering an existing folder are rare and are found when asked for.
//
// Failures come back as data ({"ok": false, "error": ...}) rather than as a Go error: the model has to
// read the reason and fix it, and a tool error would end the run instead.
func ProcessAppTools(svc *apps.ProcessAppService) ([]ProcessAppTool, error) {
	var out []ProcessAppTool
	add := func(t einotool.BaseTool, spec Spec) {
		spec.Source = ProcessAppSource
		out = append(out, ProcessAppTool{Tool: t, Spec: spec})
	}

	scaffold, err := utils.InferTool(ScaffoldProcessAppTool,
		`Create a process app: a local program that exposes an HTTP interface and describes itself in agentgo-app.json, so you and other agents can call it as an app. Use it when the user wants a service, bot, automation or tool of their own that keeps running and does things on request; for a one-off script use a script instead.
Writes <workspace>/.agentgo/apps/<name>/ with aap_kit.py (the aap/1 protocol, already done: discovery, field validation that reports every problem at once, dry_run previews, idempotency ids, an audit log), server.py (one handle_<action> stub per action), README.md and agentgo-app.json, then registers the app. Only the handlers are left to write.
Declare each action honestly: mutating=true when it changes something outside the app (sends a message, writes, deletes, pays) and risk=high when that cannot be taken back. A mutating action gets a dry_run preview and a required id automatically.
Next: edit server.py, start_process_app, verify_process_app until ok is true, then call it with invoke_app_capability.`,
		func(ctx context.Context, in scaffoldProcessAppIn) (string, error) {
			actions := make([]apps.ScaffoldAction, 0, len(in.Actions))
			for _, a := range in.Actions {
				fields := make([]apps.ScaffoldField, 0, len(a.Fields))
				for _, f := range a.Fields {
					fields = append(fields, apps.ScaffoldField{Name: f.Name, Type: f.Type, Required: f.Required, Description: f.Description})
				}
				actions = append(actions, apps.ScaffoldAction{Name: a.Name, Description: a.Description, Mutating: a.Mutating, Risk: a.Risk, Fields: fields})
			}
			res, err := svc.Scaffold(ctx, apps.ProcessScaffoldInput{
				Name: in.Name, Description: in.Description, Actions: actions, Dir: in.Dir, Port: in.Port, Overwrite: in.Overwrite,
			})
			return processAppReply(res, err)
		})
	if err != nil {
		return nil, err
	}
	add(scaffold, Spec{Name: ScaffoldProcessAppTool, Static: true, Mutating: true, Risk: governance.RiskMedium})

	start, err := utils.InferTool(StartProcessAppTool,
		`Start the program of a process app (the command in the start block of its agentgo-app.json) and wait until it answers. Always asks the user first: it runs code from disk. Returns the URL, the pid, the log file and, when the program does not come up, its last output - which is where the error is.
restart=true stops the copy started here and starts again: use it after editing server.py. A program that already answers but was not started here is reported and never replaced.
Before it starts the program it regenerates agentgo-app.json from the handlers in server.py, so after adding, renaming or removing an action there is nothing else to run (the note in the result says what changed). A server.py that does not load is reported with Python's own error and nothing is started. When another app holds the port, this app is moved to a free one and the note says so.`,
		func(ctx context.Context, in startProcessAppIn) (string, error) {
			res, err := svc.Start(ctx, in.Name, in.Restart)
			return processAppReply(res, err)
		})
	if err != nil {
		return nil, err
	}
	add(start, Spec{Name: StartProcessAppTool, Static: true, Mutating: true, Risk: governance.RiskHigh})

	verify, err := utils.InferTool(VerifyProcessAppTool,
		`Check a running process app against the aap/1 protocol and its own declaration: it answers, discover agrees with agentgo-app.json, a bad request gets every problem reported at once, changing actions can be previewed with dry_run without changing anything, a repeated id is replayed and not run again, reads work, every call is audited.
Returns pass/fail per check, and every failure says what to fix. Edit, restart with start_process_app, and verify again until ok is true. When a check fails for a reason it does not explain, read log_tail.`,
		func(ctx context.Context, in processAppNameIn) (string, error) {
			res, err := svc.Verify(ctx, in.Name)
			return processAppReply(res, err)
		})
	if err != nil {
		return nil, err
	}
	add(verify, Spec{Name: VerifyProcessAppTool, Static: true, Risk: governance.RiskLow})

	stop, err := utils.InferTool(StopProcessAppTool,
		"Stop the program of a process app that start_process_app started, with everything it started. The app stays registered and can be started again.",
		func(_ context.Context, in processAppNameIn) (string, error) {
			return processAppReply(svc.Stop(in.Name), nil)
		})
	if err != nil {
		return nil, err
	}
	add(stop, Spec{Name: StopProcessAppTool, Risk: governance.RiskLow})

	register, err := utils.InferTool(RegisterProcessAppTool,
		"Register a process app that already exists: a folder holding agentgo-app.json, written earlier by hand or by another agent. Reads the declaration and nothing else; nothing is started. Then start_process_app (when it declares a start command) and verify_process_app.",
		func(ctx context.Context, in registerProcessAppIn) (string, error) {
			res, err := svc.Register(ctx, in.Dir)
			return processAppReply(res, err)
		})
	if err != nil {
		return nil, err
	}
	add(register, Spec{Name: RegisterProcessAppTool, Risk: governance.RiskMedium})

	return out, nil
}

// The property descriptions below carry no commas: the schema tag reads a comma as the end of an option.

type scaffoldProcessAppIn struct {
	Name        string                     `json:"name" jsonschema:"description=app name: lowercase letters/digits/hyphens (it becomes the folder name)"`
	Description string                     `json:"description" jsonschema:"description=what the app does in one or two sentences; the model reads this to decide when to use it"`
	Actions     []scaffoldProcessAppAction `json:"actions" jsonschema:"description=what the app can do; at least one"`
	Dir         string                     `json:"dir,omitempty" jsonschema:"description=folder to create (default <workspace>/.agentgo/apps/<name>)"`
	Port        int                        `json:"port,omitempty" jsonschema:"description=loopback port (default: a free one in 17900-17999)"`
	Overwrite   bool                       `json:"overwrite,omitempty" jsonschema:"description=replace server.py and the declaration of an existing app of this name"`
}

type scaffoldProcessAppAction struct {
	Name        string                    `json:"name" jsonschema:"description=snake_case; not ping or discover or info"`
	Description string                    `json:"description" jsonschema:"description=what it does and when to use it"`
	Mutating    bool                      `json:"mutating,omitempty" jsonschema:"description=true when it changes something outside the app (sends or writes or deletes or pays)"`
	Risk        string                    `json:"risk,omitempty" jsonschema:"description=low or medium or high or critical; high means it cannot be taken back (a message sent to a real group)"`
	Fields      []scaffoldProcessAppField `json:"fields,omitempty" jsonschema:"description=what a request carries; never list id or dry_run here (the protocol adds them itself) and name the id of a record like task_id"`
}

type scaffoldProcessAppField struct {
	Name        string `json:"name"`
	Type        string `json:"type,omitempty" jsonschema:"description=string or integer or number or boolean or array or object (default string)"`
	Required    bool   `json:"required,omitempty"`
	Description string `json:"description,omitempty"`
}

type startProcessAppIn struct {
	Name    string `json:"name" jsonschema:"description=the app name"`
	Restart bool   `json:"restart,omitempty" jsonschema:"description=stop the running copy first (use after editing server.py)"`
}

type processAppNameIn struct {
	Name string `json:"name" jsonschema:"description=the app name"`
}

type registerProcessAppIn struct {
	Dir string `json:"dir" jsonschema:"description=the folder holding agentgo-app.json (or the file itself)"`
}

// processAppReply renders a result for the model. An error becomes data so that the model reads it.
func processAppReply(v any, err error) (string, error) {
	if err != nil {
		raw, _ := json.Marshal(map[string]any{"ok": false, "error": err.Error()})
		return string(raw), nil
	}
	raw, mErr := json.Marshal(v)
	if mErr != nil {
		return "", mErr
	}
	return string(raw), nil
}
