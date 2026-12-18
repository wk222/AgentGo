// 成员给自己造的工具：列表缓存、刷新、带二次确认的删除。审批卡和团队面板共用同一份，
// 删除后两处一起更新。
import { reactive } from 'vue'
import { wailsCall } from '../../shared/wails'
import { confirmDialog, notify } from '../../shared/ui/notify'
import type { MemberTool } from '../../shared/ipc/types'
import { memberToolDeleteWords } from './toolMakingModel'

export const memberTools = reactive({ list: [] as MemberTool[], loaded: false })

let inflight: Promise<void> | null = null

export function refreshMemberTools(): Promise<void> {
  inflight ??= (async () => {
    try {
      const r = await wailsCall('ListMemberTools')
      if (Array.isArray(r?.tools)) {
        memberTools.list = r.tools
        memberTools.loaded = true
      }
    } catch { /* 留着上次的列表 */ } finally {
      inflight = null
    }
  })()
  return inflight
}

/** 确认后删除；返回是否真的删了。失败会提示原因，列表以后端为准重新取一遍。 */
export async function deleteMemberTool(tool: MemberTool): Promise<boolean> {
  const ok = await confirmDialog(memberToolDeleteWords(tool), { title: '删除自制工具', okText: '删除', danger: true })
  if (!ok) return false
  try {
    const r = await wailsCall('DeleteUserCreatedTool', tool.name)
    if (r?.success === false) {
      notify.error(String(r.error || '删除失败'))
      return false
    }
    notify.success(`已删除工具「${tool.name}」`)
    return true
  } catch (e) {
    notify.error(e instanceof Error ? e.message : '删除失败')
    return false
  } finally {
    await refreshMemberTools()
  }
}
