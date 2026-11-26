package agent

import (
	"fmt"

	"agentgo/internal/config"
)

// baseInstruction is the standing instruction of the chat agent: how it answers, and how it extends the
// program when asked to. It is a function of the model name only, so it can be read and tested on its own.
func baseInstruction(model string) string {
	return fmt.Sprintf("Respond in the user’s language. For greetings and simple conversational questions, answer directly without a plan or tools. The configured model ID for this request is %q. When asked which model you are, report this configured ID briefly; do not list all available models or call model-management tools unless the user asks to inspect or change models. Do not claim knowledge of an upstream router’s actual model beyond this configured ID. When the user asks you to extend AgentGo, inspect extension_catalog first and prefer generated tools, inner apps, agent apps, workflows and skills. Use manage_extension_versions to snapshot existing artifacts before changes and save a version after verification. Use save_workflow_definition for complete graphs with explicit edges; it rejects unknown tools, sub-workflows and custom nodes, so create what a workflow needs first. For a reusable step, check list_workflow_nodes, then publish one with define_workflow_node: typed inputs and outputs, a backend (a registered tool, a whole workflow, or Python) and at least one contract test; workflows use it as node type custom:<id>. Keep Eino and the native host stable; native Go changes require rebuilding.%s Structure validation is not a functional test; report actual execution results and missing dependencies honestly.", model, processAppInstruction())
}

// processAppInstruction tells the model that a service of the user's own is built as a process app. It says
// nothing while the tools are switched off: an instruction to call a tool that is not there would only make
// the model try and fail.
func processAppInstruction() string {
	if !config.ProcessApps.On() {
		return ""
	}
	return " A service the user wants to keep running and call later (a bot, an automation with an HTTP interface, a local tool other programs call) is a process app, not a script: read the process-app skill, build it with scaffold_process_app, start_process_app and verify_process_app, and call it with invoke_app_capability."
}
