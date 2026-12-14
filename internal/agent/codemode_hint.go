package agent

import (
	"context"

	einotool "github.com/cloudwego/eino/components/tool"

	"agentgo/internal/tools"
)

// offersTool reports whether name is among the tools the model is sent this turn.
func offersTool(list []einotool.BaseTool, name string) bool {
	for _, t := range list {
		if info, err := t.Info(context.Background()); err == nil && info != nil && info.Name == name {
			return true
		}
	}
	return false
}

// codeModeInstruction is the standing nudge to do a multi-step job in one script
// instead of one tool call per round trip. It says nothing unless the mode offers
// execute_code: an instruction to use a tool that is not there would only make
// the model try and fail.
func codeModeInstruction(list []einotool.BaseTool) string {
	if !offersTool(list, tools.CodeModeTool) {
		return ""
	}
	return " When a job needs several tool calls in a row (read many files, search and then open each hit, " +
		"collect and summarise), write ONE execute_code script that calls them as tools.<name>(...) and prints only " +
		"what matters, instead of one tool call per round trip: the intermediate results stay inside the script and " +
		"never fill the conversation. tools.list() shows what a script may call and tools.describe(name) gives one " +
		"tool's parameters. A tool that needs the user's approval cannot be called from a script; call that one directly."
}
