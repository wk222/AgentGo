// 一顿回合里"到底做了什么"的计数：跑了几条命令、改了几个文件、增删了多少行。
//
// Replit 的每个回合底下有一行 "Ran 2 commands, edited 2 files +32, and used 1 tool"，
// agentgo 之前只有按天的用量页，看不到单轮做了什么。这里只做纯计算，不碰 DOM，
// 方便单测：输入是聊天记录里的工具调用消息，输出是一个可以拼成一句话的结构。
//
// 计数一律从消息本身算，不从后端另取一份：用户能在屏幕上看到的调用，才能被数进去，
// 否则会出现"摘要说跑了 7 条命令、屏幕上只有 3 条"这种对不上的情况。

export interface TurnActions {
  /** execute_bash 这类命令调用 */
  commands: number
  /** 改文件的调用（edit / multiedit / write） */
  edits: number
  /** 其中新建文件的次数（write 到原本不存在的文件） */
  filesCreated: number
  /** 读文件、搜索这类只读调用 */
  reads: number
  /** 其它工具（浏览器、电脑操作、文档等） */
  other: number
  /** 所有工具调用加起来 */
  total: number
  /** 编辑带来的新增行数；工具没报 diff 时保持 0 */
  added: number
  removed: number
}

export interface CountableCall {
  toolName?: string
  arguments?: string
  status?: string
}

const COMMAND_RE = /^(execute_bash|bash|shell|run_command|terminal|execute_command)$/i
const EDIT_RE = /^(edit|multiedit|write|apply_patch|replace_in_file|str_replace|edit_file|write_file|create_file)$/i
const READ_RE = /^(view|code_view|read_file|read|grep|search_files|glob|list_dir|code_search)$/i
// write 到一个已经存在的路径是覆盖，新路径才是新建；只有工具明确说了"created"
// 或者路径不在之前的读取里才算，宁少不多。
const CREATE_HINT_RE = /\bcreated\b|\bnew file\b/i

export const EMPTY_ACTIONS: TurnActions = {
  commands: 0, edits: 0, filesCreated: 0, reads: 0, other: 0, total: 0, added: 0, removed: 0,
}

function parseArgs(raw?: string): Record<string, any> | null {
  if (!raw) return null
  try {
    const p = JSON.parse(raw)
    return p && typeof p === 'object' ? p : null
  } catch {
    return null
  }
}

/** 一次编辑改了多少行。只看工具参数里成对的 old/new，不去读文件系统。 */
export function editLineCount(raw?: string): { added: number; removed: number } {
  const p = parseArgs(raw)
  if (!p) return { added: 0, removed: 0 }
  let added = 0
  let removed = 0
  const one = (oldStr: unknown, newStr: unknown) => {
    const o = typeof oldStr === 'string' ? oldStr : ''
    const n = typeof newStr === 'string' ? newStr : ''
    if (o) removed += o.split(/\r?\n/).length
    if (n) added += n.split(/\r?\n/).length
  }
  if (Array.isArray(p.edits)) {
    for (const e of p.edits) {
      if (e && typeof e === 'object') one(e.old_string ?? e.old_text ?? e.search, e.new_string ?? e.new_text ?? e.replace)
    }
  } else {
    one(p.old_string ?? p.old_text ?? p.search, p.new_string ?? p.new_text ?? p.replace ?? p.content)
  }
  return { added, removed }
}

/** 把一轮里的工具调用数成一句话要用的结构。 */
export function countTurnActions(calls: CountableCall[]): TurnActions {
  const out: TurnActions = { ...EMPTY_ACTIONS }
  for (const c of calls) {
    const name = String(c.toolName || '').trim()
    if (!name) continue
    // 失败/被拒的调用不算"做了什么"：用户看到的是一个没发生的动作。
    const status = String(c.status || '').toLowerCase()
    if (status === 'error' || status === 'failed' || status === 'denied' || status === 'rejected') continue
    out.total++
    if (COMMAND_RE.test(name)) {
      out.commands++
    } else if (EDIT_RE.test(name)) {
      out.edits++
      const diff = editLineCount(c.arguments)
      out.added += diff.added
      out.removed += diff.removed
      if (/^write$/i.test(name) && CREATE_HINT_RE.test(String(c.arguments || ''))) out.filesCreated++
    } else if (READ_RE.test(name)) {
      out.reads++
    } else {
      out.other++
    }
  }
  return out
}

/** 回合底下的那一行：只说有的部分，什么都没有时返回空串（不显示空摘要）。 */
export function summarizeActions(a: TurnActions): string {
  const parts: string[] = []
  if (a.commands > 0) parts.push(`跑了 ${a.commands} 条命令`)
  if (a.edits > 0) {
    const lines = a.added || a.removed ? ` +${a.added} −${a.removed}` : ''
    parts.push(`改了 ${a.edits} 处${lines}`)
  }
  if (a.filesCreated > 0) parts.push(`新建 ${a.filesCreated} 个文件`)
  if (a.reads > 0) parts.push(`读了 ${a.reads} 次`)
  if (a.other > 0) parts.push(`用了 ${a.other} 个其它工具`)
  return parts.join('，')
}

/** 用时：不足一分钟只给秒，超过一分钟给分秒；没有数据返回空串。 */
export function formatElapsed(ms?: number): string {
  if (!ms || !Number.isFinite(ms) || ms <= 0) return ''
  const total = Math.round(ms / 1000)
  if (total < 60) return `${total} 秒`
  const min = Math.floor(total / 60)
  const sec = total % 60
  return sec === 0 ? `${min} 分` : `${min} 分 ${sec} 秒`
}

/** 拼成 Replit 那样的一行：动作 + 用时。两者都空时返回空串。 */
export function turnFooterLine(a: TurnActions, elapsedMs?: number): string {
  const actions = summarizeActions(a)
  const elapsed = formatElapsed(elapsedMs)
  if (actions && elapsed) return `${actions} · 用时 ${elapsed}`
  if (actions) return actions
  if (elapsed) return `用时 ${elapsed}`
  return ''
}
