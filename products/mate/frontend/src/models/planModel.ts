// The plan the agent hands over in plan mode (the submit_plan tool), and where each plan stands in the conversation.
// The plan reaches the page as a question the engine is waiting on (kind "plan"): the engine pauses the run there, keeps
// the pause across restarts and brings the card back when the task is opened again. Plain data in, plain data out: the
// card and the input box decide what to show from it.
import type { Message } from '@agentgo/stores/useChat'

export const PLAN_KIND = 'plan'
export const PLAN_TOOL = 'submit_plan'

/** The answer that approves a plan. The engine reads exactly this (tools.PlanApprovedAnswer); anything else is feedback. */
export const APPROVE_ANSWER = 'approve'

/** What starts the work after the approval. It is also how an approved plan is told apart when the task is opened again. */
export const APPROVE_MESSAGE = '计划已批准，请按这份计划开始执行。'

export interface Plan {
  title: string
  body: string
  files: string[]
}

/**
 * Where a plan stands: waiting for the person; approved (the work started); revised (they answered with something
 * else and did not approve); superseded (the agent has handed over a newer one).
 */
export type PlanStatus = 'pending' | 'approved' | 'revised' | 'superseded'

/** The tool row of the hand-over call itself. The plan card says all of it, so the row stays out of the conversation. */
export function isPlanToolRow(m: Message): boolean {
  return m.type === 'tool_call' && String(m.toolName || '').trim() === PLAN_TOOL
}

// The fields the engine put on the question: parsed into `data`, and still JSON in `arguments` before that.
function dataOf(m: Message): Record<string, any> {
  const out: Record<string, any> = {}
  const raw = typeof m.arguments === 'string' ? m.arguments.trim() : ''
  if (raw.startsWith('{')) {
    try {
      const parsed = JSON.parse(raw)
      if (parsed && typeof parsed === 'object') Object.assign(out, parsed)
    } catch { /* plain text: not a question's fields */ }
  }
  if (m.data && typeof m.data === 'object') Object.assign(out, m.data)
  return out
}

function firstLine(text: string): string {
  const line = text.split(/\r?\n/).map(l => l.replace(/^[#>*\-\s]+/, '').trim()).find(l => l !== '')
  return line ? line.slice(0, 40) : '计划'
}

/** The plan in a question of kind "plan"; null for any other message, or when the question carried no plan text. */
export function planOf(m: Message): Plan | null {
  if (m.type !== 'question') return null
  const data = dataOf(m)
  if (data.kind !== PLAN_KIND) return null
  const body = String(data.prompt ?? m.content ?? '').trim()
  if (body === '') return null
  const title = String(data.title ?? '').trim() || firstLine(body)
  const files = Array.isArray(data.files) ? data.files.map((f: unknown) => String(f).trim()).filter(Boolean) : []
  return { title, body, files }
}

function saidByPerson(m: Message): boolean {
  return m.role === 'user' && (!m.type || m.type === 'text')
}

/**
 * Where the plan at `index` stands. A newer plan replaces it whatever came between. An unanswered one is pending.
 * Once answered, the go-ahead message after it means approved; anything else means the person did not approve.
 */
export function planStatus(messages: Message[], index: number): PlanStatus {
  let reply: Message | undefined
  for (let i = index + 1; i < messages.length; i++) {
    const m = messages[i]
    if (planOf(m)) return 'superseded'
    if (!reply && saidByPerson(m)) reply = m
  }
  if (!messages[index].resolved) return 'pending'
  return reply && String(reply.content || '').includes(APPROVE_MESSAGE) ? 'approved' : 'revised'
}

/** The newest plan, if it is still waiting for the person. */
export function pendingPlan(messages: Message[]): { message: Message; index: number } | null {
  for (let i = messages.length - 1; i >= 0; i--) {
    if (planOf(messages[i])) return planStatus(messages, i) === 'pending' ? { message: messages[i], index: i } : null
  }
  return null
}

/** The message that starts the work: the approval, and the plan itself so the doing turn has it word for word. */
export function executeMessage(plan: Plan): string {
  return `${APPROVE_MESSAGE}\n\n${plan.body}`
}
