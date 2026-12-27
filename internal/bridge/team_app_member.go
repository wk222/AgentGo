package bridge

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"agentgo/internal/agent"
)

// appMemberTag opens the roster line of an app member, so the management agent can tell it from an agent without
// reading the rules again: what it is handed is a request body, not a briefing.
const appMemberTag = "【应用 · task 只写 JSON 请求】"

// toolMemberTag is the same for a member that is one tool.
const toolMemberTag = "【工具 · task 只写 JSON 参数】"

// rosterRole is how one member reads in the management agent's roster.
func rosterRole(d agent.SubagentDef) string {
	blurb := memberBlurb(d.Role, d.SystemPrompt)
	switch d.Kind {
	case agent.SubagentKindApp:
		return appMemberTag + blurb
	case agent.SubagentKindTool:
		return toolMemberTag + blurb
	}
	return blurb
}

type appMemberReceipt struct {
	Member   string `json:"member"`
	ID       string `json:"id"`
	App      string `json:"app"`
	Action   string `json:"action"`
	Args     string `json:"default_args,omitempty"`
	Verified string `json:"verified"`
}

type toolMemberReceipt struct {
	Member   string `json:"member"`
	ID       string `json:"id"`
	Tool     string `json:"tool"`
	Args     string `json:"default_args,omitempty"`
	Verified string `json:"verified"`
}

// toolMemberRefused are the tools that hand work on or rewrite the team: as the fixed call of a member they would let
// a roster entry delegate again or change the roster behind the management agent's back.
var toolMemberRefused = map[string]bool{"invoke_subagent": true, "run_task_graph": true, "task_template": true, "team_profile": true}

// AddTeamAppMember implements tools.TeamProfileHandler: it makes one action of a registered app a member of the
// project's team. The app and the action must exist now, so a member cannot be bound to a name the model made up.
// What the member does when it is called is decided by the app's own declaration (an action that changes something
// still asks the person); adding it only puts it on the roster.
func (r *Runtime) AddTeamAppMember(ctx context.Context, sessionID, name, role, app, action, args string) (any, error) {
	name, app, action = strings.TrimSpace(name), strings.TrimSpace(app), strings.TrimSpace(action)
	if name == "" || app == "" || action == "" {
		return nil, errors.New("name、app、action 都要写")
	}
	if err := r.checkAppAction(ctx, app, action); err != nil {
		return nil, err
	}
	return r.addScriptedMember(ctx, sessionID, agent.SubagentKindApp, name, role,
		func(d *agent.SubagentDef) { d.App, d.Action, d.Args = app, action, args },
		func(d agent.SubagentDef) any {
			return appMemberReceipt{Member: d.Name, ID: d.ID, App: d.App, Action: d.Action, Args: d.Args,
				Verified: "已从库里读回，成员在名册里；派活时 task 只写 JSON 请求"}
		})
}

// AddTeamToolMember implements tools.TeamProfileHandler: it makes one tool of the host a member of the project's team.
// The tool must be registered now (a member cannot be bound to a name the model made up) and must not be one that
// delegates or rewrites the team. The member calls the tool as itself, so a tool that changes something still asks
// the person at the time of the call; adding it only puts it on the roster.
func (r *Runtime) AddTeamToolMember(ctx context.Context, sessionID, name, role, tool, args string) (any, error) {
	name, tool = strings.TrimSpace(name), strings.TrimSpace(tool)
	if name == "" || tool == "" {
		return nil, errors.New("name、tool 都要写")
	}
	if toolMemberRefused[tool] {
		return nil, fmt.Errorf("工具「%s」不能做成员：它会再派活或改团队名册", tool)
	}
	if r.toolReg == nil {
		return nil, errors.New("工具库不可用")
	}
	if _, ok := r.toolReg.Get(tool); !ok {
		return nil, fmt.Errorf("没有叫「%s」的已注册工具：用 tool_search 确认名字", tool)
	}
	return r.addScriptedMember(ctx, sessionID, agent.SubagentKindTool, name, role,
		func(d *agent.SubagentDef) { d.Tool, d.Args = tool, args },
		func(d agent.SubagentDef) any {
			return toolMemberReceipt{Member: d.Name, ID: d.ID, Tool: d.Tool, Args: d.Args,
				Verified: "已从库里读回，成员在名册里；派活时 task 只写这个工具的 JSON 参数"}
		})
}

// addScriptedMember saves a member that makes one fixed call and puts it on the project's roster. bind fills the
// fields that say what it calls; a member of the same name and kind is updated, one of another kind is refused so
// a kind never changes silently.
func (r *Runtime) addScriptedMember(ctx context.Context, sessionID, kind, name, role string, bind func(*agent.SubagentDef), receipt func(agent.SubagentDef) any) (any, error) {
	reg := r.agentRunner.SubagentRegistry()
	if reg == nil {
		return nil, errors.New("成员库不可用")
	}
	var def agent.SubagentDef
	res, err := r.editTeamProfile(ctx, sessionID, profileEdit{
		apply: func(p *agent.TeamProfile) error {
			if have, ok, _ := reg.Get(ctx, name); ok {
				if have.Kind != kind {
					return fmt.Errorf("已经有叫「%s」的成员（类型不同），换个名字", name)
				}
				def = have
			}
			def.Name, def.Role, def.Enabled, def.Kind = name, strings.TrimSpace(role), true, kind
			bind(&def)
			saved, err := reg.Upsert(ctx, def)
			if err != nil {
				return err
			}
			def = saved
			for _, id := range p.MemberIDs {
				if id == def.ID {
					return nil
				}
			}
			p.MemberIDs = append(p.MemberIDs, def.ID)
			return nil
		},
		verify: func(got *agent.TeamProfile) error {
			for _, id := range got.MemberIDs {
				if id == def.ID {
					return nil
				}
			}
			return fmt.Errorf("名册里没有「%s」", name)
		},
		report: func(*agent.TeamProfile) any { return receipt(def) },
	})
	if err == nil {
		// The management agent reads its roster from its expert file; the page rewrites it too, this does not wait for it.
		_, _, _ = r.SyncTeamExperts(ctx)
	}
	return res, err
}

// checkAppAction says why an app action cannot be bound as a member, or nil.
func (r *Runtime) checkAppAction(ctx context.Context, app, action string) error {
	if r.appStore == nil {
		return errors.New("应用库不可用")
	}
	found, err := r.appStore.GetByName(ctx, app)
	if err != nil || found.Name == "" {
		return fmt.Errorf("没有叫「%s」的应用：先建好并验证（scaffold_process_app、start_process_app、verify_process_app）", app)
	}
	if len(found.Exports) == 0 {
		return nil
	}
	for _, e := range found.Exports {
		if e == action {
			return nil
		}
	}
	return fmt.Errorf("应用「%s」没有声明动作「%s」，它声明的是：%s", app, action, strings.Join(found.Exports, "、"))
}
