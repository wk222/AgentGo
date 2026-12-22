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

// SubagentKindTool marks a team member that is one tool of the host (a tool an extension registered, say). It runs
// the same way an app member does, only the call it makes is that tool's: Tool names it and Args are its default
// arguments. The tool is called as itself, so whatever it records (the evidence a report is checked against, the
// audit trail) is recorded exactly as when an agent calls it.
const SubagentKindTool = "tool"

const (
	appMemberTool    = "invoke_app_capability"
	appMemberMarker  = "[应用成员调用] "
	toolMemberMarker = "[工具成员调用] "
)

// Scripted is true for a member that runs no model: it makes one fixed call and hands back what came back.
func (d SubagentDef) Scripted() bool { return d.Kind == SubagentKindApp || d.Kind == SubagentKindTool }

// normalizeAppMember checks the fields of a scripted member (an app's action or a tool) and gives it the one-line
// description every member needs.
func normalizeAppMember(d *SubagentDef) error {
	d.Kind = strings.TrimSpace(d.Kind)
	switch d.Kind {
	case "":
		d.App, d.Action, d.Tool, d.Args = "", "", "", ""
		return nil
	case SubagentKindApp:
		d.Tool = ""
		d.App, d.Action = strings.TrimSpace(d.App), strings.TrimSpace(d.Action)
		if d.App == "" || d.Action == "" {
			return errors.New("subagent: an app member needs both app and action")
		}
		if d.SystemPrompt == "" {
			d.SystemPrompt = "应用成员：不经过模型，直接调用应用「" + d.App + "」的动作 " + d.Action + "。"
		}
	case SubagentKindTool:
		d.App, d.Action = "", ""
		d.Tool = strings.TrimSpace(d.Tool)
		if d.Tool == "" {
			return errors.New("subagent: a tool member needs the tool's name")
		}
		if d.SystemPrompt == "" {
			d.SystemPrompt = "工具成员：不经过模型，直接调用工具 " + d.Tool + "。"
		}
	default:
		return fmt.Errorf("subagent: unknown kind %q", d.Kind)
	}
	args, err := compactObject(d.Args)
	if err != nil {
		return fmt.Errorf("subagent: args: %w", err)
	}
	d.Args = args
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
		return nil, errors.New("task 必须是一个 JSON 对象（这个成员是应用或工具，task 就是请求内容，例如 {\"字段\":\"值\"}）")
	}
	return m, nil
}

// scriptedMemberPrompt is the one message a scripted member's run starts from: the arguments of the tool call it will
// make, the member's default fields underneath the task's own.
func scriptedMemberPrompt(d SubagentDef, task string) (string, error) {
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
	if len(fields) == 0 {
		fields = nil
	}
	body, err := json.Marshal(fields)
	if err != nil {
		return "", err
	}
	if d.Kind == SubagentKindTool {
		// The tool's own arguments are the fields; an object with none is still an object.
		if fields == nil {
			body = []byte("{}")
		}
		raw, err := json.Marshal(toolMemberCall{Tool: d.Tool, Arguments: body})
		if err != nil {
			return "", err
		}
		return toolMemberMarker + string(raw), nil
	}
	call := struct {
		AppName     string `json:"app_name"`
		Capability  string `json:"capability"`
		PayloadJSON string `json:"payload_json,omitempty"`
	}{AppName: d.App, Capability: d.Action}
	if fields != nil {
		call.PayloadJSON = string(body)
	}
	raw, err := json.Marshal(call)
	if err != nil {
		return "", err
	}
	return appMemberMarker + string(raw), nil
}

// toolMemberCall is the call a tool member makes, as the prompt of its run carries it.
type toolMemberCall struct {
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments"`
}

// scriptedCall reads the call to make from a user message of a scripted run, when it is one.
func scriptedCall(msg string) (name, args string, ok bool, err error) {
	switch {
	case strings.HasPrefix(msg, appMemberMarker):
		return appMemberTool, strings.TrimPrefix(msg, appMemberMarker), true, nil
	case strings.HasPrefix(msg, toolMemberMarker):
		var c toolMemberCall
		if err := json.Unmarshal([]byte(strings.TrimPrefix(msg, toolMemberMarker)), &c); err != nil || c.Tool == "" {
			return "", "", true, errors.New("tool member: the call in the conversation is unreadable")
		}
		return c.Tool, string(c.Arguments), true, nil
	}
	return "", "", false, nil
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
		if in[i].Role != schema.User {
			continue
		}
		name, args, ok, err := scriptedCall(in[i].Content)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		return schema.AssistantMessage("", []schema.ToolCall{{
			ID: "app-member-call", Type: "function",
			Function: schema.FunctionCall{Name: name, Arguments: args},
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
	if err != nil || !found || !def.Scripted() {
		return nil, false
	}
	return appMemberModel{}, true
}
