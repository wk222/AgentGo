// What the right panel's "进度" tab shows: the steps of the latest turn, in words a person
// reads ("读取文件 · 周报.docx"), derived from the transcript. Pure, so it is unit-tested.
import type { Message } from '@agentgo/stores/useChat'

export type StepStatus = 'running' | 'success' | 'error' | 'waiting'

export interface Step {
  key: string
  tool: string
  label: string
  detail: string
  status: StepStatus
}

export interface StepSummary {
  total: number
  done: number
  running: number
  failed: number
  waiting: number
}

// First match wins, so the specific office tools come before the generic file ones.
const LABELS: Array<[RegExp, string]> = [
  [/^create_docx$/i, '生成 Word 文档'],
  [/^create_xlsx$/i, '生成 Excel 表格'],
  [/^(edit|update)_xlsx$/i, '修改 Excel 表格'],
  [/^(read|analy[sz]e)_xlsx$/i, '读取 Excel 表格'],
  [/^create_pptx$/i, '生成 PPT'],
  [/^inspect_pptx$/i, '查看 PPT'],
  [/^deliver_file$/i, '交付文件'],
  [/^send_file$/i, '发送文件'],
  [/^ask_user$/i, '向你确认'],
  [/^tool_search$/i, '查找所需能力'],
  [/^activate_skill$/i, '调用技能'],
  [/^search_documents$/i, '搜索文档'],
  [/^(read_document_neighbors|read_learned_neighbors)$/i, '读取文档片段'],
  [/^(learn_document|index_documents|list_indexed_documents)$/i, '整理文档资料'],
  [/^code_view$/i, '读取文件'],
  [/^code_write$/i, '写入文件'],
  [/^code_(edit|multiedit)$/i, '修改文件'],
  [/^code_glob$/i, '查找文件'],
  [/^code_grep$/i, '搜索文件内容'],
  [/^read_session_history$/i, '回看对话记录'],
  [/^(browse_memory|memory_learning_status)$/i, '查看记忆'],
  [/^(task_output|task_stop)$/i, '管理后台任务'],
  [/^fetch_spill_content$/i, '读取长输出'],
  [/^render_ui$/i, '展示内容'],
  [/^get_current_time$/i, '查看当前时间'],
  [/^mw_/i, '移动办公平台'],
  [/^(read_file|read_workspace|view|cat)/i, '读取文件'],
  [/^(write_file|create_file|write_workspace)/i, '写入文件'],
  [/^(edit_file|replace|apply_patch|patch|edit_workspace)/i, '修改文件'],
  [/^(delete|remove)/i, '删除文件'],
  [/^(list|ls|glob)/i, '浏览文件夹'],
  [/^(grep|search|find|query)/i, '搜索'],
  [/^(execute_bash|run_command|run_elevated|bash|shell|powershell)/i, '执行命令'],
  [/^(web_|fetch|browser|navigate|http)/i, '访问网页'],
  [/^computer_use/i, '操作电脑'],
  [/^(remember|memory|recall)/i, '记忆'],
  [/^(invoke_subagent|run_swarm|spawn|delegate)/i, '派发子任务'],
  [/^(run_workflow|workflow_)/i, '运行工作流'],
  [/^schedule/i, '安排定时任务'],
]

// These feed the to-do list rather than the step list.
const TODO_TOOLS = /^(TaskCreate|TaskUpdate|TaskList|write_todos|todo_write)$/

// Handing the plan over is not a step of the work: the plan card is what it leaves, and the wait for the answer is
// the "waiting" step below.
const PLAN_TOOL = 'submit_plan'

// Arguments that say what a call is about, most telling first.
const DETAIL_KEYS = ['path', 'file_path', 'filepath', 'file', 'filename', 'command', 'cmd', 'url', 'query', 'pattern', 'title', 'name', 'prompt']

const DETAIL_MAX = 72

function humanize(tool: string): string {
  const words = tool.replace(/([a-z0-9])([A-Z])/g, '$1 $2').replace(/[_-]+/g, ' ').trim()
  return words || '执行操作'
}

export function toolLabel(tool: string): string {
  const name = String(tool || '').trim()
  for (const [re, label] of LABELS) if (re.test(name)) return label
  return humanize(name)
}

/** The one argument worth showing next to a step (a path, a command, a URL ...), or ''. */
export function toolDetail(rawArgs?: string): string {
  if (!rawArgs) return ''
  let args: unknown
  try {
    args = JSON.parse(rawArgs)
  } catch {
    return ''
  }
  if (!args || typeof args !== 'object') return ''
  const bag = args as Record<string, unknown>
  for (const key of DETAIL_KEYS) {
    const v = bag[key]
    if (typeof v === 'string' && v.trim()) {
      const one = v.trim().replace(/\s+/g, ' ')
      return one.length > DETAIL_MAX ? one.slice(0, DETAIL_MAX - 1) + '…' : one
    }
  }
  return ''
}

// A live tool call is 'running' until its result arrives ('success' or 'error'). Calls replayed from
// history can carry no status at all, and by then they are over.
function stepStatus(status?: string): StepStatus {
  const s = String(status || '').toLowerCase()
  if (s === 'running' || s === 'in_progress' || s === 'pending') return 'running'
  if (s === 'error' || s === 'failed') return 'error'
  return 'success'
}

/** An approval or question card still waiting for the user (answered ones turn 'approved'/'rejected'). */
function awaitsUser(m: Message): boolean {
  return (m.type === 'approval' || m.type === 'question') && !m.resolved && (!m.status || m.status === 'pending')
}

/** A question that is a plan waiting for approval: the engine marks it with kind "plan" (see planModel.ts). */
function isPlanQuestion(m: Message): boolean {
  return m.type === 'question' && (m.data as { kind?: unknown } | undefined)?.kind === 'plan'
}

/** Index just after the last thing the user typed: the current turn starts there. */
function turnStart(messages: Message[]): number {
  for (let i = messages.length - 1; i >= 0; i--) {
    const m = messages[i]
    if (m.role === 'user' && (!m.type || m.type === 'text')) return i + 1
  }
  return 0
}

export function buildSteps(messages: Message[]): Step[] {
  const out: Step[] = []
  for (let i = turnStart(messages); i < messages.length; i++) {
    const m = messages[i]
    const key = String(m._key || `step-${i}`)
    if (m.type === 'tool_call') {
      const tool = String(m.toolName || '').trim() || 'tool'
      if (TODO_TOOLS.test(tool) || tool === PLAN_TOOL) continue
      out.push({ key, tool, label: toolLabel(tool), detail: toolDetail(m.arguments), status: stepStatus(m.status) })
    } else if (awaitsUser(m)) {
      const asking = m.type === 'question'
      out.push({
        key,
        tool: String(m.toolName || m.type),
        label: isPlanQuestion(m) ? '等待你批准计划' : asking ? '等待你的回答' : '等待你确认',
        detail: asking ? '' : toolLabel(String(m.toolName || '')),
        status: 'waiting',
      })
    }
  }
  return out
}

/** The newest approval/question still waiting for the user, so the task page can point at it. */
export function pendingInteraction(messages: Message[]): { index: number; asking: boolean; plan: boolean } | null {
  for (let i = messages.length - 1; i >= 0; i--) {
    if (awaitsUser(messages[i])) return { index: i, asking: messages[i].type === 'question', plan: isPlanQuestion(messages[i]) }
  }
  return null
}

/**
 * Where a multi-step plan stands, in one line for the task page ("第 2/3 步 · 提炼结论"). Empty when there is
 * no plan worth a line (fewer than two steps) or nothing is left to do.
 */
export function planLine(tasks: Array<{ subject: string; status: string }>): string {
  if (tasks.length < 2) return ''
  let at = tasks.findIndex(t => t.status === 'in_progress')
  if (at < 0) at = tasks.findIndex(t => t.status !== 'completed')
  if (at < 0) return ''
  const subject = String(tasks[at].subject || '').trim()
  return `第 ${at + 1}/${tasks.length} 步${subject ? ` · ${subject}` : ''}`
}

export function summarizeSteps(steps: Step[]): StepSummary {
  const s: StepSummary = { total: steps.length, done: 0, running: 0, failed: 0, waiting: 0 }
  for (const step of steps) {
    if (step.status === 'success') s.done++
    else if (step.status === 'running') s.running++
    else if (step.status === 'error') s.failed++
    else s.waiting++
  }
  return s
}
