// The sidebar's search of what was said inside conversations (the title filter is in sessionGroups.ts). Pure, so what
// triggers a search, how a hit is worded and where the match is marked can be tested without the sidebar.
//
// The backend (sessions.Store.SearchAll) returns one hit per conversation: the newest message that contains the
// words, cut around the match, and how many messages contain them.
import { dateLabel } from './memoryModel'

export interface ContentHit {
  session_id: string
  title: string
  role: string
  snippet: string
  matches: number
  created_at: number
}

/** How long to wait after the last keystroke before asking; also the answer to "is a search due" lives in shouldSearch. */
export const SEARCH_DELAY_MS = 300
export const SEARCH_LIMIT = 20

const HAN = /[\u3400-\u9fff]/

/** One Chinese character is a real search ("周"), one letter is noise ("a"): the rest need two. */
export function shouldSearch(query: string): boolean {
  const q = String(query || '').trim()
  if (!q) return false
  return Array.from(q).length >= 2 || HAN.test(q)
}

/** Hits made safe to render: junk dropped, a missing title or snippet tolerated. Order is the backend's (newest first). */
export function normalizeHits(raw: unknown): ContentHit[] {
  if (!Array.isArray(raw)) return []
  const out: ContentHit[] = []
  for (const r of raw) {
    if (!r || typeof r !== 'object') continue
    const o = r as Record<string, unknown>
    const id = String(o.session_id ?? '').trim()
    if (!id) continue
    out.push({
      session_id: id,
      title: String(o.title ?? '').trim(),
      role: String(o.role ?? ''),
      snippet: String(o.snippet ?? ''),
      matches: Math.max(1, Math.floor(Number(o.matches) || 1)),
      created_at: Number(o.created_at) || 0,
    })
  }
  return out
}

export function roleLabel(role: string): string {
  return role === 'user' ? '你' : role === 'assistant' ? '助理' : ''
}

export interface Piece { text: string; hit: boolean }

const escapeRe = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')

/** The snippet cut into pieces, the places that match the query marked. Case is ignored; every occurrence is marked. */
export function splitHighlight(snippet: string, query: string): Piece[] {
  const text = String(snippet || '')
  const q = String(query || '').trim()
  if (!text) return []
  if (!q) return [{ text, hit: false }]
  const pieces: Piece[] = []
  const re = new RegExp(escapeRe(q), 'gi')
  let last = 0
  for (let m = re.exec(text); m; m = re.exec(text)) {
    if (m[0] === '') { re.lastIndex++; continue }
    if (m.index > last) pieces.push({ text: text.slice(last, m.index), hit: false })
    pieces.push({ text: m[0], hit: true })
    last = m.index + m[0].length
  }
  if (last < text.length) pieces.push({ text: text.slice(last), hit: false })
  return pieces.length ? pieces : [{ text, hit: false }]
}

/** The line under a hit: who said it, how many messages mention the words, and when the newest one was. */
export function hitMeta(hit: ContentHit, now: Date = new Date()): string {
  const parts: string[] = []
  const who = roleLabel(hit.role)
  if (who) parts.push(`${who}说过`)
  if (hit.matches > 1) parts.push(`共 ${hit.matches} 条消息提到`)
  const when = dateLabel(hit.created_at, now)
  if (when) parts.push(when)
  return parts.join(' · ')
}

/** What the content section says when there is nothing to list; '' when the list is not empty or it is still looking. */
export function emptyNote(opts: { hits: number; titleMatches: number; loading: boolean; failed: boolean }): string {
  if (opts.loading || opts.failed || opts.hits > 0) return ''
  return opts.titleMatches > 0 ? '对话内容里没有更多匹配' : '没有找到相关任务或对话'
}
