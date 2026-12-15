// What counts as part of a conversation, and what is worth showing in it. The shared chat store seeds an
// empty session with a "新会话已就绪" line; the product shows a home screen instead, so that line must not
// count. The agent's own to-do bookkeeping is shown as a checklist in the details panel, not as a card per call.
import type { Message } from '@agentgo/stores/useChat'
import { approvalPhrase } from './approvalPhrase'
import { splitFailure } from './errorModel'

const WELCOME_TEXT = '新会话已就绪'

// The tools the agent keeps its to-do list with. progressModel.ts leaves the same ones out of the step list.
const PLANNING_TOOLS = /^(TaskCreate|TaskUpdate|TaskList|write_todos|todo_write)$/

export function isWelcome(m: Message): boolean {
  if (String(m._key || '').startsWith('welcome_')) return true
  return m.role === 'assistant' && m.type === 'text' && String(m.content || '').startsWith(WELCOME_TEXT)
}

/** A call to one of the to-do tools. */
export function isPlanningCall(m: Message): boolean {
  return m.type === 'tool_call' && PLANNING_TOOLS.test(String(m.toolName || '').trim())
}

// The engine words an approval's prompt "等待审批: <tool name>". The card already names the tool in words, so the
// raw line goes: a pending card falls back to its own plain wording, an answered one says what was decided.
const RAW_APPROVAL_PROMPT = /^等待审批[:：]\s*[\w.-]+\s*$/

// The engine's English default ("[HIGH RISK] Tool call detected: execute_bash with arguments {...}. Review required.")
// is raw too. Where the call is one approvalPhrase.ts can put in words, the card says that sentence instead.
const RAW_ENGLISH_PROMPT = /^\[\w+ RISK\] Tool call detected:/i

function plainApproval(m: Message): Message {
  if (m.type !== 'approval') return m
  const said = String(m.content || '')
  if (!RAW_APPROVAL_PROMPT.test(said) && !RAW_ENGLISH_PROMPT.test(said)) return m
  if (m.status === 'rejected') return { ...m, content: '这一步没有执行' }
  const phrase = approvalPhrase(m.toolName, m.arguments)
  if (phrase) return { ...m, content: phrase }
  return { ...m, content: m.status === 'approved' ? '已获批准' : '' }
}

// The call that hands a plan over: the plan card is what it leaves in the conversation (see planModel.ts).
const PLAN_TOOL = 'submit_plan'

function isPlanHandover(m: Message): boolean {
  return m.type === 'tool_call' && String(m.toolName || '').trim() === PLAN_TOOL
}

// The message that starts the work after a plan is approved carries the plan itself for the agent (planModel.ts has
// it: executeMessage). The plan is on its card just above, so the conversation shows that message's first line only.
// The same sentence as planModel.ts's APPROVE_MESSAGE; the transcript test holds the two together.
const GO_AHEAD = '计划已批准，请按这份计划开始执行。'

function shortGoAhead(m: Message): Message {
  if (m.role !== 'user' || (m.type && m.type !== 'text')) return m
  return String(m.content || '').startsWith(GO_AHEAD + '\n') ? { ...m, content: GO_AHEAD } : m
}

/**
 * The messages to render: everything except the seeded welcome line, the to-do bookkeeping and the plan hand-over
 * call; the raw approval prompts and the plan carried by the go-ahead message are put in plain words, and a reply
 * that carries a failure is split into its own words and a row for the failure (errorModel.ts).
 */
export function visibleMessages(messages: Message[]): Message[] {
  return messages
    .filter(m => !isWelcome(m) && !isPlanningCall(m) && !isPlanHandover(m))
    .map(plainApproval)
    .map(shortGoAhead)
    .flatMap(splitFailure)
}

/**
 * Whether the open conversation has anything in it. While a history load is under way the answer is
 * "yes" so the home screen does not flash up between two tasks.
 */
export function hasConversation(messages: Message[], loading: boolean): boolean {
  return loading || messages.some(m => !isWelcome(m))
}
