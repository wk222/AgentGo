// 项目：AgentGo 记住的工作文件夹（后端 internal/projects）。
//
// 列表来自 ListProjects；切换走 OpenProject——后端会连工作区一起切，所以成功后必须让
// useWorkspace 同步并 bump version，其它面板才会重新加载。
import { ref } from 'vue'
import { wailsCall } from '../shared/wails'
import { useWorkspace } from './useWorkspace'

export interface ProjectRow {
  id: string
  root: string
  name: string
  created_at: number
  last_opened_at: number
}

function normalizeProject(raw: unknown): ProjectRow | null {
  if (!raw || typeof raw !== 'object') return null
  const x = raw as Record<string, unknown>
  const id = String(x.id || '')
  if (!id) return null
  return {
    id,
    root: String(x.root || ''),
    name: String(x.name || ''),
    created_at: Number(x.created_at) || 0,
    last_opened_at: Number(x.last_opened_at) || 0,
  }
}

/** 把 IPC 的 projects 变成能安全渲染的行：形状不对的丢掉。 */
export function normalizeProjects(raw: unknown): ProjectRow[] {
  if (!Array.isArray(raw)) return []
  const out: ProjectRow[] = []
  for (const p of raw) {
    const row = normalizeProject(p)
    if (row) out.push(row)
  }
  return out
}

const projects = ref<ProjectRow[]>([])
const activeId = ref('')
const loading = ref(false)
const switching = ref(false)
const error = ref('')

function fail(e: unknown, fallback: string): string {
  return (e as Error)?.message || fallback
}

async function refresh() {
  loading.value = true
  try {
    const raw = await wailsCall('ListProjects')
    projects.value = normalizeProjects(raw?.projects)
    activeId.value = String(raw?.active_id || '')
    error.value = ''
  } catch (e) {
    error.value = fail(e, '项目列表不可用')
  } finally {
    loading.value = false
  }
}

/** Switch to a project. False means the workspace stayed where it was (busy, missing project, a guard said no). */
async function open(id: string): Promise<boolean> {
  const target = String(id || '')
  if (!target || switching.value) return false
  if (target === activeId.value) return true
  error.value = ''
  // The same guards a plain workspace switch runs (unsaved tabs, for one).
  if (!(await useWorkspace().canSwitch())) return false
  switching.value = true
  try {
    const raw = await wailsCall('OpenProject', target)
    if (raw?.success === false || raw?.error) throw new Error(String(raw.error || '切换项目失败'))
    const ws = useWorkspace()
    ws.sync(raw?.workspace)
    ws.version.value++
    await refresh()
    return true
  } catch (e) {
    error.value = fail(e, '切换项目失败')
    return false
  } finally {
    switching.value = false
  }
}

/** Register a folder as a project without switching to it. */
async function add(path: string): Promise<ProjectRow | null> {
  error.value = ''
  try {
    const raw = await wailsCall('AddProject', String(path || ''))
    if (raw?.success === false || raw?.error) throw new Error(String(raw.error || '添加项目失败'))
    await refresh()
    return normalizeProject(raw?.project)
  } catch (e) {
    error.value = fail(e, '添加项目失败')
    return null
  }
}

async function rename(id: string, name: string): Promise<boolean> {
  error.value = ''
  try {
    const raw = await wailsCall('RenameProject', String(id || ''), String(name || ''))
    if (raw?.success === false || raw?.error) throw new Error(String(raw.error || '改名失败'))
    await refresh()
    return true
  } catch (e) {
    error.value = fail(e, '改名失败')
    return false
  }
}

/** Forget a project. The active one is refused by the backend. */
async function remove(id: string): Promise<boolean> {
  error.value = ''
  try {
    const raw = await wailsCall('RemoveProject', String(id || ''))
    if (raw?.success === false || raw?.error) throw new Error(String(raw.error || '移除失败'))
    await refresh()
    return true
  } catch (e) {
    error.value = fail(e, '移除失败')
    return false
  }
}

export function useProjects() {
  return { projects, activeId, loading, switching, error, refresh, open, add, rename, remove }
}
