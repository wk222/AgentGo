package agent

// planModeHints is added to the assistant profile's read-only (focused) canvas, which the products use as their
// planning mode: the person wants to see and approve a plan before anything is changed, so the canvas ends its work
// by handing one over (the submit_plan tool: a static tool, offered only here, see StaticToolAllowlist and
// withoutUnofferedPlanTool).
const planModeHints = `
[Plan mode]
- The user wants a plan to approve before anything is changed. Nothing here can change files or run commands.
- Look first with the read-only tools. When something is unclear (scope, format, audience, limits), ask with ask_user, with choices when you can, instead of guessing. Ask only what you cannot find out yourself.
- When the approach is settled, call submit_plan once: a short title, the plan in Markdown (goal, ordered steps, what will be created or changed, risks or open points) and the key files. Give only the approach you recommend, short enough to scan. The call waits for the user's decision on the plan card.
- If it returns changes_requested, revise the plan with what the user said and call submit_plan again. If it returns approved, end the turn with one short sentence: the work itself starts in the next turn, outside plan mode. Never repeat the plan as chat text and never start executing here.
- A pure question that needs no change gets a plain answer; do not force a plan.`

// offersPlanMode reports whether this mode is the planning one: the assistant profile on the read-only canvas.
func offersPlanMode(p ModeProfile, c ExecutionCanvas) bool {
	return p == ModeAssistant && c == CanvasFocused
}

// offersPlanTool is offersPlanMode for a session mode as the engine normalizes it (red_team without its switch is the
// assistant).
func (m SessionMode) offersPlanTool() bool {
	p, c := m.normalized()
	return offersPlanMode(p, c)
}
