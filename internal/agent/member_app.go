package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// SubagentKindApp marks a team member that is one action of an app. It is not an agent with a prompt: the manager's
// task is the request body, and the member makes the call and hands back what the app returned. The call is a
// real tool call of the member's own run, so it goes through the same approval and audit as any agent's call to
// that app, and a member that stops at an approval is filed and resumed like an agent member.
const SubagentKindApp = "app"

const (
	appMemberTool   = "invoke_app_capability"
	appMemberMarker = "[应用成员调用] "
)

// normalizeAppMember checks the fields of an app member and gives it the one-line description every member needs.
func normalizeAppMember(d *SubagentDef) error {
	d.Kind = strings.TrimSpace(d.Kind)
	switch d.Kind {
	case "":
		d.App, d.Action, d.Args = "", "", ""
		return nil
	case SubagentKindApp:
	default:
		return fmt.Errorf("subagent: unknown kind %q", d.Kind)
	}
	d.App, d.Action = strings.TrimSpace(d.App), strings.TrimSpace(d.Action)
	if d.App == "" || d.Action == "" {
		return errors.New("subagent: an app member needs both app and action")
	}
	args, err := compactObject(d.Args)
	if err != nil {
		return fmt.Errorf("subagent: args: %w", err)
	}
	d.Args = args
	if d.SystemPrompt == "" {
		d.SystemPrompt = "应用成员：不经过模型，直接调用应用「" + d.App + "」的动作 " + d.Action + "。"
	}
	return nil
}

// compactObject returns s as a one-line JSON object, "" when s is empty.
func compactObject(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		return "", errors.New("must be a JSON object")
	}
	out, err := json.Marshal(m)
	return string(out), err
}

// taskObject reads a task as the JSON object the manager was told to write, tolerating a code fence around it.
func taskObject(task string) (map[string]json.RawMessage, error) {
	s := strings.TrimSpace(task)
	if strings.HasPrefix(s, "```") {
		s = strings.TrimSpace(strings.TrimPrefix(s, "```"))
		if nl := strings.IndexByte(s, '\n'); nl >= 0 && !strings.HasPrefix(s, "{") {
			s = s[nl+1:]
		}
		s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "```"))
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &m); err != nil || m == nil {
		return nil, errors.New("task 必须是一个 JSON 对象（这个成员是应用，task 就是请求内容，例如 {\"字段\":\"值\"}）")
	}
	return m, nil
}

// appMemberPrompt is the one message an app member's run starts from: the arguments of the tool call it will
// make, the member's default fields underneath the task's own.
func appMemberPrompt(d SubagentDef, task string) (string, error) {
	fields := map[string]json.RawMessage{}
	if d.Args != "" {
		if err := json.Unmarshal([]byte(d.Args), &fields); err != nil {
			return "", fmt.Errorf("成员「%s」的默认参数不是 JSON 对象：%w", d.Name, err)
		}
	}
	given, err := taskObject(task)
	if err != nil {
		return "", fmt.Errorf("成员「%s」：%w", d.Name, err)
	}
	for k, v := range given {
		fields[k] = v
	}
	call := struct {
		AppName     string `json:"app_name"`
		Capability  string `json:"capability"`
		PayloadJSON string `json:"payload_json,omitempty"`
	}{AppName: d.App, Capability: d.Action}
	if len(fields) > 0 {
		body, err := json.Marshal(fields)
		if err != nil {
			return "", err
		}
		call.PayloadJSON = string(body)
	}
	raw, err := json.Marshal(call)
	if err != nil {
		return "", err
	}
	return appMemberMarker + string(raw), nil
}

// appMemberModel is the "model" an app member's run uses. It decides nothing: on its first turn it asks for the
// call written in the prompt, and once the call has come back it answers with exactly what came back. It reads
// everything from the messages, so a run resumed after an approval carries on the same way.
type appMemberModel struct{}

func (appMemberModel) Generate(_ context.Context, in []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	if len(in) == 0 {
		return nil, errors.New("app member: no input")
	}
	// The newest of the two decides: a tool result after the request means the call has come back, whatever the
	// middleware appended behind it (reminders, notes), so nothing is read from the last message alone.
	for i := len(in) - 1; i >= 0; i-- {
		if in[i].Role == schema.Tool {
			return schema.AssistantMessage(in[i].Content, nil), nil
		}
		if in[i].Role != schema.User || !strings.HasPrefix(in[i].Content, appMemberMarker) {
			continue
		}
		args := strings.TrimPrefix(in[i].Content, appMemberMarker)
		return schema.AssistantMessage("", []schema.ToolCall{{
			ID: "app-member-call", Type: "function",
			Function: schema.FunctionCall{Name: appMemberTool, Arguments: args},
		}}), nil
	}
	return nil, errors.New("app member: the call to make is missing from the conversation")
}

func (m appMemberModel) Stream(ctx context.Context, in []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	msg, err := m.Generate(ctx, in, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{msg}), nil
}

func (m appMemberModel) WithTools([]*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

// appMemberModelFor is the scripted model when ctx is the run of an app member, else false.
func (r *Runner) appMemberModelFor(ctx context.Context) (model.ToolCallingChatModel, bool) {
	id, ok := memberFrom(ctx)
	if !ok || r.subagentReg == nil {
		return nil, false
	}
	def, found, err := r.subagentReg.Get(ctx, id.ID)
	if err != nil || !found || def.Kind != SubagentKindApp {
		return nil, false
	}
	return appMemberModel{}, true
}
