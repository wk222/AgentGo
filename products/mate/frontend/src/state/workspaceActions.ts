// Choosing the working folder: the one place the agent reads and writes. Shared by the composer's
// folder chip and the overview tab so both behave the same.
import { wailsCall } from '@agentgo/shared/wails'
import { notify } from '@agentgo/shared/ui/notify'
import { useWorkspace } from '@agentgo/stores/useWorkspace'

/** Open the folder picker and switch to the chosen folder. Resolves true when the folder changed. */
export async function pickWorkspaceFolder(): Promise<boolean> {
  try {
    const r = await wailsCall('SelectWorkspaceDirectory')
    if (r?.cancelled) return false
    if (!r?.success || !r.path) {
      notify.info(r?.error ? String(r.error) : '这个环境不能打开文件夹选择窗口')
      return false
    }
    return switchWorkspace(r.path)
  } catch (e) {
    notify.error(`没能打开文件夹选择窗口：${(e as Error)?.message || e}`)
    return false
  }
}

/** Switch to a folder by path (a recent one, say). Failures are reported, never thrown. */
export async function switchWorkspace(path: string): Promise<boolean> {
  const ws = useWorkspace()
  if (ws.info.value?.root && ws.info.value.root.toLowerCase() === path.toLowerCase()) return false
  const ok = await ws.switchTo(path)
  if (!ok && ws.error.value) notify.error(ws.error.value)
  return ok
}
