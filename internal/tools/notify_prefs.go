package tools

import (
	"context"
	"strings"

	"github.com/cloudwego/eino/components/tool/utils"

	"agentgo/internal/governance"
	"agentgo/internal/notifyprefs"
)

type notifyPrefsInput struct {
	Action     string `json:"action" jsonschema:"required,description=get (read the current preferences) | set (replace them with what is given here; leave out what the user did not ask for) | clear (remove all preferences)"`
	QuietStart string `json:"quiet_start,omitempty" jsonschema:"description=Start of the quiet hours as a 24-hour clock time such as 22:00. Give it together with quiet_end"`
	QuietEnd   string `json:"quiet_end,omitempty" jsonschema:"description=End of the quiet hours such as 07:00. The window may cross midnight"`
	Note       string `json:"note,omitempty" jsonschema:"description=In the user's own words what they do and do not want to be messaged about, for example: only weekly reports and error alerts, no weather. Keep it short"`
}

type notifyPrefsOutput struct {
	Success     bool              `json:"success"`
	Preferences notifyprefs.Prefs `json:"preferences"`
	Summary     string            `json:"summary,omitempty"`
	Error       string            `json:"error,omitempty"`
}

// RegisterNotifyPrefsTool registers `notify_preferences`: the person tells the assistant when not to
// disturb them and which pushes they want, and the assistant records it where scheduled runs look.
func RegisterNotifyPrefsTool(r *Registry, store *notifyprefs.Store) error {
	t, err := utils.InferTool("notify_preferences",
		"Read or change how the user wants to be messaged on their own: quiet hours and a short plain-words note about which pushes they want. "+
			"Use it when the user says things like 'don't message me at night', 'only send me the weekly report' or 'stop the daily weather'. "+
			"Quiet hours hold back scheduled tasks that would be delivered to an IM chat until the hours end; the note is shown to every scheduled run, "+
			"which must then skip what the user does not want. 'set' replaces everything, so call 'get' first when only one part changes.",
		func(ctx context.Context, in notifyPrefsInput) (notifyPrefsOutput, error) {
			switch strings.ToLower(strings.TrimSpace(in.Action)) {
			case "get":
				p := store.Get()
				return notifyPrefsOutput{Success: true, Preferences: p, Summary: describeOrNone(p)}, nil
			case "clear":
				p, err := store.Set(notifyprefs.Prefs{})
				if err != nil {
					return notifyPrefsOutput{Error: err.Error()}, nil
				}
				return notifyPrefsOutput{Success: true, Preferences: p, Summary: describeOrNone(p)}, nil
			case "set":
				p, err := store.Set(notifyprefs.Prefs{QuietStart: in.QuietStart, QuietEnd: in.QuietEnd, Note: in.Note})
				if err != nil {
					return notifyPrefsOutput{Error: err.Error()}, nil
				}
				return notifyPrefsOutput{Success: true, Preferences: p, Summary: describeOrNone(p)}, nil
			}
			return notifyPrefsOutput{Error: "action must be get, set or clear"}, nil
		})
	if err != nil {
		return err
	}
	// Static: "别在晚上打扰我" never names a tool. Medium: the note is added to every scheduled run's
	// prompt, so a change has to be seen and approved by the person (an injected one would persist).
	r.Declare(Spec{Name: "notify_preferences", Source: "builtin", Static: true, Mutating: true, Risk: governance.RiskMedium})
	r.AddTool(t)
	return nil
}

func describeOrNone(p notifyprefs.Prefs) string {
	if d := p.Describe(); d != "" {
		return d
	}
	return "没有设置推送偏好"
}
