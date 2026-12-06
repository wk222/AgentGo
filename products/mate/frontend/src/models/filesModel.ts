// Pure helpers for Mate's Workspace File Browser: normalizing directory entries,
// hiding technical clutter unless requested, breadcrumbs, and preview records.
import type { ArtifactRecord } from '@agentgo/shared/ipc/types'

export interface FileEntry {
  name: string
  path: string
  relPath: string
  isDir: boolean
  size: number
  hidden: boolean
}

export const IGNORED_DIRS = new Set(['.git', 'node_modules', '.vite', '.agentgo_tmp', '.task'])

function str(v: unknown): string {
  return typeof v === 'string' ? v : v == null ? '' : String(v)
}

function joinRel(parentRel: string, name: string): string {
  const clean = parentRel.replace(/^[\\/]+|[\\/]+$/g, '')
  return clean ? `${clean}/${name}` : name
}

function joinFull(root: string, relPath: string): string {
  const cleanRoot = root.replace(/[\\/]+$/, '')
  if (!cleanRoot) return relPath
  const sep = cleanRoot.includes('\\') ? '\\' : '/'
  return `${cleanRoot}${sep}${relPath.split('/').join(sep)}`
}

export function normalizeWorkspaceEntries(raw: unknown, parentRel = '', workspaceRoot = ''): FileEntry[] {
  if (!Array.isArray(raw)) return []
  const out: FileEntry[] = []
  for (const r of raw) {
    if (!r || typeof r !== 'object') continue
    const o = r as Record<string, unknown>
    const name = str(o.name).trim()
    if (!name) continue
    const isDir = Boolean(o.is_dir ?? o.isDir)
    const rawPath = str(o.path).trim().replace(/\\/g, '/')
    const relPath = rawPath && !rawPath.includes(':') && !rawPath.startsWith('/')
      ? rawPath
      : joinRel(parentRel, name)
    const fullPath = rawPath && (rawPath.includes(':') || rawPath.startsWith('/'))
      ? str(o.path).trim()
      : workspaceRoot
        ? joinFull(workspaceRoot, relPath)
        : relPath
    const size = Math.max(0, Number(o.size) || 0)
    const hidden = name.startsWith('.') || (isDir && IGNORED_DIRS.has(name))
    out.push({ name, path: fullPath, relPath, isDir, size, hidden })
  }
  out.sort((a, b) => {
    if (a.isDir !== b.isDir) return a.isDir ? -1 : 1
    return a.name.localeCompare(b.name, 'zh-CN', { sensitivity: 'base' })
  })
  return out
}

export function visibleEntries(entries: ReadonlyArray<FileEntry>, query: string, showHidden = false): FileEntry[] {
  const q = query.trim().toLowerCase()
  return entries.filter(e => {
    if (!showHidden && e.hidden) return false
    if (!q) return true
    return e.name.toLowerCase().includes(q)
  })
}

export function breadcrumbsOf(relPath: string): Array<{ label: string; relPath: string }> {
  const crumbs = [{ label: '根目录', relPath: '' }]
  const parts = relPath.split('/').map(s => s.trim()).filter(Boolean)
  let acc = ''
  for (const part of parts) {
    acc = acc ? `${acc}/${part}` : part
    crumbs.push({ label: part, relPath: acc })
  }
  return crumbs
}

export function toWorkspacePreviewRecord(entry: FileEntry): ArtifactRecord {
  return {
    id: `ws:${entry.relPath}`,
    name: entry.name,
    title: entry.name,
    path: entry.path,
    size: entry.size,
    sha256: '',
    version: 1,
    status: 'unchanged',
    snapshot: '',
    url: `workspace:${entry.relPath}`,
    at: '',
    attached: false,
  }
}
