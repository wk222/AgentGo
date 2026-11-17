// The right panel's "产物" tab: files the agent delivered, taken from the transcript and the
// session's live record. Pure, so it is unit-tested; the parser comes in as an argument so this
// file needs no runtime imports.
import type { Message } from '@agentgo/stores/useChat'
import type { ArtifactRecord } from '@agentgo/shared/ipc/types'

/** Delivered files named in the transcript, newest first. A file delivered again keeps its latest record. */
export function collectArtifacts(messages: Message[], parse: (content: string) => ArtifactRecord | null): ArtifactRecord[] {
  const byId = new Map<string, ArtifactRecord>()
  for (const m of messages) {
    if (m.type !== 'tool_call' || m.toolName !== 'deliver_file' || m.status === 'error' || !m.content) continue
    const rec = parse(m.content)
    if (!rec) continue
    byId.delete(rec.id) // re-insert so Map order follows the last delivery of each file
    byId.set(rec.id, rec)
  }
  return Array.from(byId.values()).reverse()
}

function timeOf(r: ArtifactRecord): number {
  const t = Date.parse(r.at)
  return Number.isNaN(t) ? 0 : t
}

/**
 * The session's live list is the truth about each file's state (a user may have removed it
 * elsewhere); the transcript fills in anything the live list has not caught up with yet.
 */
export function mergeArtifacts(live: ArtifactRecord[], fromChat: ArtifactRecord[]): ArtifactRecord[] {
  const out = new Map<string, ArtifactRecord>()
  for (const r of fromChat) out.set(r.id, r)
  for (const r of live) out.set(r.id, { ...out.get(r.id), ...r })
  // Stable sort: records without a usable time keep the order they were gathered in.
  return Array.from(out.values()).sort((a, b) => timeOf(b) - timeOf(a))
}

export type FileKind = 'doc' | 'sheet' | 'slide' | 'pdf' | 'text' | 'image' | 'other'

const KINDS: Record<FileKind, string[]> = {
  doc: ['doc', 'docx', 'rtf', 'odt', 'wps'],
  sheet: ['xls', 'xlsx', 'xlsm', 'csv', 'tsv', 'ods'],
  slide: ['ppt', 'pptx', 'key', 'odp'],
  pdf: ['pdf'],
  text: ['txt', 'md', 'json', 'xml', 'html', 'htm', 'log', 'yaml', 'yml'],
  image: ['png', 'jpg', 'jpeg', 'gif', 'webp', 'bmp', 'svg'],
  other: [],
}

/** What kind of file a name is, and the short tag shown on its icon ("DOCX"). */
export function fileKind(name: string): { kind: FileKind; label: string } {
  const dot = name.lastIndexOf('.')
  const ext = dot > 0 && dot < name.length - 1 ? name.slice(dot + 1).toLowerCase() : ''
  const label = ext ? ext.toUpperCase().slice(0, 4) : 'FILE'
  for (const kind of Object.keys(KINDS) as FileKind[]) {
    if (KINDS[kind].includes(ext)) return { kind, label }
  }
  return { kind: 'other', label }
}
