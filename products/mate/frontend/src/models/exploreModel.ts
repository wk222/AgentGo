// A run of reads in a task is folded into one line ("读取了 3 份资料") so the thing that was made is not pushed out of
// view by the looking-around before it. What counts as a read, and what the line says, is decided here; the shared
// transcript (frontend/src/features/chat/FlowChatTranscript.tsx) only lays it out.
//
// Why mate has its own rule instead of the shared one: the shared rule recognises a read by the start of the tool's
// name (read…, grep…, list…). The tools a task reads files with are code_view / code_glob / code_grep, which start with
// "code_", so the shared rule never folded the most common reads. Here the set is the real one.
//
// What is never folded matters more than what is: a step that writes, runs something, hands a file over or asks the
// person must stay on a line of its own, so "this one changed something" or "this one is waiting for you" can be seen
// at a glance. So the rule is an allow-list of read-only tools; an unknown tool is not folded.
import type { Message } from '@agentgo/stores/useChat'

export type ExploreKind = 'read' | 'search' | 'list' | 'other'

// Read-only tools by what they do. Anything not named here is treated as one that may change something.
const KINDS: Array<[RegExp, ExploreKind]> = [
  [/^code_grep$/i, 'search'],
  [/^(search_documents|web_search)$/i, 'search'],
  [/^(code_glob|list_workspace_dir|list_dir|list_indexed_documents)$/i, 'list'],
  [/^(code_view|read_file|read_xlsx|analyze_xlsx|inspect_pptx|read_document_neighbors|read_learned_neighbors|read_session_history|fetch_spill_content|web_fetch)$/i, 'read'],
  [/^(browse_memory|memory_learning_status|tool_search|get_current_time)$/i, 'other'],
]

function kindOfTool(tool: string): ExploreKind | null {
  const name = String(tool || '').trim()
  for (const [re, kind] of KINDS) if (re.test(name)) return kind
  return null
}

/** What sort of looking a read-only tool does; 'other' for one that is not reading, searching or listing. */
export function exploreKind(tool: string): ExploreKind {
  return kindOfTool(tool) ?? 'other'
}

/**
 * Whether a message is a read-only call that can be folded into a group. A call that failed stays on its own line, so
 * the failure is not folded away; a call still running is kept in, so the group can show it is not finished.
 */
export function isReadOnlyCall(m: Message): boolean {
  if (m.type !== 'tool_call') return false
  const status = String(m.status || '').toLowerCase()
  if (status === 'error' || status === 'failed') return false
  return kindOfTool(String(m.toolName || '')) !== null
}

const TARGET_MAX = 40
// Where a call keeps what it looks at: a file by path, a search by its words.
const PATH_KEYS = ['path', 'file_path', 'filepath', 'file', 'filename']
const QUERY_KEYS = ['query', 'pattern', 'keyword', 'q']

function cut(s: string): string {
  return s.length > TARGET_MAX ? s.slice(0, TARGET_MAX - 1) + '…' : s
}

/** The last part of a path: "季度报告.docx", not the folders it sits in. */
function fileNameOf(p: string): string {
  const parts = p.replace(/\\/g, '/').split('/').filter(Boolean)
  return parts.length ? parts[parts.length - 1] : p
}

/**
 * What a call looked at, from its arguments: a file's name or the words searched for. Empty when the arguments say
 * nothing worth showing. It comes from what the agent asked for, so it is always true to show; the result is not
 * read, because a tool's reply is free text and a number guessed out of it can be wrong.
 */
export function exploreTarget(m: Message): string {
  if (!m.arguments) return ''
  let args: unknown
  try {
    args = JSON.parse(m.arguments)
  } catch {
    return ''
  }
  if (!args || typeof args !== 'object') return ''
  const bag = args as Record<string, unknown>
  const first = (keys: string[]): string => {
    for (const k of keys) {
      const v = bag[k]
      if (typeof v === 'string' && v.trim()) return v.trim().replace(/\s+/g, ' ')
    }
    return ''
  }
  const kind = exploreKind(String(m.toolName || ''))
  // A file is named by its file name; a search or a listing by what it looked for.
  if (kind === 'read') {
    const p = first(PATH_KEYS)
    return p ? cut(fileNameOf(p)) : ''
  }
  const q = first(QUERY_KEYS)
  if (q) return cut(q)
  const p = first(PATH_KEYS)
  return p ? cut(fileNameOf(p)) : ''
}

/** The names of the files a group read, each once, in the order they were first read. Searches are not reads. */
export function exploreNames(items: Message[]): string[] {
  const seen = new Set<string>()
  for (const m of items) {
    if (exploreKind(String(m.toolName || '')) !== 'read') continue
    const name = exploreTarget(m)
    if (name) seen.add(name)
  }
  return [...seen]
}

// How many names the line carries before it says "等": more than that and the line stops being a line.
const NAMES_SHOWN = 2

function namesNote(items: Message[], reads: number): string {
  const names = exploreNames(items)
  if (!names.length) return ''
  const shown = names.slice(0, NAMES_SHOWN).join('、')
  return reads > NAMES_SHOWN && names.length > NAMES_SHOWN ? `（${shown} 等）` : `（${shown}）`
}

function running(m: Message): boolean {
  const s = String(m.status || '').toLowerCase()
  return s === 'running' || s === 'in_progress' || s === 'pending'
}

/**
 * The line a folded group shows. Each kind has its own wording because they are different things to the person:
 * "读取了 3 份资料" for a search would say something that did not happen.
 */
export function exploreTitle(items: Message[]): string {
  const n: Record<ExploreKind, number> = { read: 0, search: 0, list: 0, other: 0 }
  let live = false
  for (const m of items) {
    n[exploreKind(String(m.toolName || ''))]++
    if (running(m)) live = true
  }
  // A group still going says what is being read; the kinds after it are not worth a line until it is done.
  if (live) return n.read > 0 ? `正在读取 ${n.read} 份资料` : n.search > 0 ? `正在搜索 ${n.search} 次` : '正在查看资料'

  const parts: string[] = []
  if (n.read) parts.push(`读取了 ${n.read} 份资料${namesNote(items, n.read)}`)
  if (n.search) parts.push(`搜索了 ${n.search} 次`)
  if (n.list) parts.push(`查看了 ${n.list} 处文件夹`)
  if (n.other) parts.push(`查询了 ${n.other} 项信息`)
  return parts.join('，')
}
