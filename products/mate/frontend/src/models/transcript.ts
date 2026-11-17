// What counts as part of a conversation, and what is worth showing in it. The shared chat store seeds an
// empty session with a "新会话已就绪" line; the product shows a home screen instead, so that line must not
// count. The agent's own to-do bookkeeping is shown as a checklist in the details panel, not as a card per call.
import type { Message } from '@agentgo/stores/useChat'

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

function plainApproval(m: Message): Message {
  if (m.type !== 'approval' || !RAW_APPROVAL_PROMPT.test(String(m.content || ''))) return m
  const content = m.status === 'rejected' ? '这一步没有执行' : m.status === 'approved' ? '已获批准' : ''
  return { ...m, content }
}

/** The messages to render: everything except the seeded welcome line and the to-do bookkeeping. */
export function visibleMessages(messages: Message[]): Message[] {
  return messages.filter(m => !isWelcome(m) && !isPlanningCall(m)).map(plainApproval)
}

/**
 * Whether the agent's last word is a plain text reply, something the person can answer with "go ahead":
 * not a tool card, an approval waiting for them, or an empty line. Used to offer "按计划执行" only when
 * there is a plan to follow.
 */
export function endsWithReply(messages: Message[]): boolean {
  const list = visibleMessages(messages)
  const last = list[list.length - 1]
  return !!last && last.role === 'assistant' && last.type === 'text' && String(last.content || '').trim() !== ''
}

/**
 * Whether the open conversation has anything in it. While a history load is under way the answer is
 * "yes" so the home screen does not flash up between two tasks.
 */
export function hasConversation(messages: Message[], loading: boolean): boolean {
  return loading || messages.some(m => !isWelcome(m))
}
