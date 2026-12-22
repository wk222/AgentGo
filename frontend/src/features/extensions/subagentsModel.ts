// 子智能体管理的纯逻辑：草稿校验、保存载荷、排序、结论文字。
//
// 数据形状照后端（internal/agent/subagent_registry.go）：
//   - ListSubagents(limit) -> SubagentDef[]
//   - UpsertSubagent(json) -> {success, subagent}   name 和 system_prompt 必填；id 为空时后端生成
//   - DeleteSubagent(idOrName)                       注意：按 id「或」name 删，同名的会一起删
//   - SeedSubagents() -> {success, seeded}           按名字补齐内置，已有的不覆盖
//
// 同名必须在界面拦住：后端不要求名字唯一，但删除是按名字匹配的，
// 两个同名的子智能体点一次"删除"会一起消失。

export interface SubagentDef {
  id: string
  name: string
  role?: string
  system_prompt: string
  model_hint?: string
  enabled: boolean
  /** "app" = 应用成员、"tool" = 工具成员：都不经过模型，直接调用 app 的 action / 宿主的工具（internal/agent/member_app.go）；空 = 智能体。 */
  kind?: string
  app?: string
  action?: string
  tool?: string
  args?: string
  created_at?: number
  updated_at?: number
}

export interface SubagentDraft {
  /** 空 = 新建。 */
  id: string
  name: string
  role: string
  system_prompt: string
  model_hint: string
  enabled: boolean
}

/** SeedDefaults 补的那几个名字；界面上给它们一个"内置"标记，让人知道删了可以补回来。 */
export const BUILTIN_NAMES = ['researcher', 'critic', 'synthesizer', 'app_builder', 'rpa_orchestrator']

export function isBuiltin(name: string): boolean {
  return BUILTIN_NAMES.includes(String(name || '').trim())
}

export function emptyDraft(): SubagentDraft {
  return { id: '', name: '', role: '', system_prompt: '', model_hint: '', enabled: true }
}

export function draftFrom(d: SubagentDef): SubagentDraft {
  return {
    id: d.id,
    name: d.name || '',
    role: d.role || '',
    system_prompt: d.system_prompt || '',
    model_hint: d.model_hint || '',
    enabled: !!d.enabled,
  }
}

/** 返回错误文字；没有问题返回空串。existing 是当前全部子智能体，用来查重名。 */
export function validateDraft(draft: SubagentDraft, existing: SubagentDef[] | null | undefined): string {
  const name = draft.name.trim()
  if (!name) return '请填写名字'
  if (!draft.system_prompt.trim()) return '请填写系统提示：它决定这个子智能体怎么做事'
  const clash = (Array.isArray(existing) ? existing : []).find(
    e => e.id !== draft.id && String(e.name || '').trim().toLowerCase() === name.toLowerCase(),
  )
  if (clash) return `已经有叫「${clash.name}」的子智能体：删除是按名字匹配的，同名的会一起被删`
  return ''
}

/**
 * 保存载荷。更新时必须带上原来的 created_at，后端靠它保留创建时间；
 * enabled 一定要带（Go 里缺省是 false，漏了就等于悄悄停用）。
 */
export function toPayload(draft: SubagentDraft, original?: SubagentDef): string {
  const body: Record<string, unknown> = {
    id: draft.id,
    name: draft.name.trim(),
    role: draft.role.trim(),
    system_prompt: draft.system_prompt.trim(),
    model_hint: draft.model_hint.trim(),
    enabled: draft.enabled,
  }
  if (original?.created_at) body.created_at = original.created_at
  // 草稿里没有这几项：不带回去，保存就会把应用成员悄悄改回智能体。
  if (original?.kind) Object.assign(body, { kind: original.kind, app: original.app ?? '', action: original.action ?? '', tool: original.tool ?? '', args: original.args ?? '' })
  return JSON.stringify(body)
}

/** 启用的在前，其次按名字。 */
export function sortSubagents(list: SubagentDef[] | null | undefined): SubagentDef[] {
  if (!Array.isArray(list)) return []
  return list.filter(d => d && d.id).slice().sort((a, b) => {
    if (!!a.enabled !== !!b.enabled) return a.enabled ? -1 : 1
    return String(a.name || '').localeCompare(String(b.name || ''))
  })
}

/** 内置的几个里还缺哪些（被删了或没补过）。 */
export function missingBuiltins(list: SubagentDef[] | null | undefined): string[] {
  const have = new Set((Array.isArray(list) ? list : []).map(d => String(d?.name || '').trim()))
  return BUILTIN_NAMES.filter(n => !have.has(n))
}

export function subagentsHeadline(list: SubagentDef[] | null | undefined): string {
  const all = Array.isArray(list) ? list : []
  if (all.length === 0) return '还没有子智能体。可以新建，或补齐内置的几个。'
  const on = all.filter(d => d.enabled).length
  // 依据：swarm_compose.go 经 ResolveIDs 只选启用的；能力清单（runtime.go）不看启用状态，全部列出。
  return `共 ${all.length} 个，${on} 个启用。停用的不会被群体讨论（swarm）选用。`
}
