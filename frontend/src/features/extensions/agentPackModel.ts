// 「分享包」(.agentpack) 的纯展示逻辑。
//
// 一个 .agentpack 是若干工作流 / 动态工具 / 内部应用的打包，用来在机器之间搬运。
// 后端 ExportAgentPack / InspectAgentPack / ImportAgentPack 都实现了，前端没有任何入口：
// 用户只能在对话里让模型去调工具，自己没法打包。
//
// 这个模块只做判断和措辞，不碰 DOM、不发请求。
//
// 安全上有一条硬规则：包里带可执行代码（动态工具）时，导入必须先预览再确认。
// 后端用 need_confirm 表达这件事，界面不能把它当成普通错误跳过。

/** Go: agentpack.ManifestItem。 */
export interface PackItem {
  type: string
  name: string
  description?: string
  path?: string
  executable?: boolean
  notes?: string
}

/** Go: agentpack.Manifest。 */
export interface PackManifest {
  format_version?: number
  producer?: string
  title?: string
  created_at?: number
  items?: PackItem[]
}

/** Go: agentpack.ImportResult。 */
export interface PackImportResult {
  installed?: PackItem[]
  skipped?: Array<PackItem & { reason?: string }>
  need_confirm?: boolean
  has_executable?: boolean
  message?: string
}

/** 要打包的东西。三类各自独立的名单。 */
export interface PackSelection {
  workflows: string[]
  tools: string[]
  innerapps: string[]
}

/** 空的选包。 */
export function emptySelection(): PackSelection {
  return { workflows: [], tools: [], innerapps: [] }
}

/** 有没有选了东西。空的包不该导出——后端会产出一个没人要的文件。 */
export function hasSelection(s: PackSelection | null | undefined): boolean {
  if (!s) return false
  return s.workflows.length + s.tools.length + s.innerapps.length > 0
}

/** 选了几项。 */
export function selectionCount(s: PackSelection | null | undefined): number {
  if (!s) return 0
  return s.workflows.length + s.tools.length + s.innerapps.length
}

/**
 * 从名单里选或取消一项，返回新对象（不改原对象）。
 * 用 Set 去重：同一个 id 被点两次不该变成两条。
 */
export function toggleItem(list: string[], name: string): string[] {
  const v = String(name || '').trim()
  if (!v) return list.slice()
  return list.includes(v) ? list.filter(x => x !== v) : [...list, v]
}

/** 类别的人话名。 */
export function kindLabel(kind: string): string {
  switch ((kind || '').toLowerCase()) {
    case 'workflow': return '工作流'
    case 'tool': return '动态工具'
    case 'innerapp': return '内部应用'
    case 'skill': return '技能'
    default: return '其它'
  }
}

/** 按类别分组，顺序固定为 工作流 → 工具 → 内部应用 → 其它。 */
export function groupItems(items: PackItem[] | null | undefined): Array<{ kind: string; label: string; items: PackItem[] }> {
  const all = Array.isArray(items) ? items : []
  const order = ['workflow', 'tool', 'innerapp', 'skill']
  const buckets = new Map<string, PackItem[]>()
  for (const it of all) {
    const k = String(it?.type || '').toLowerCase()
    const list = buckets.get(k)
    if (list) list.push(it)
    else buckets.set(k, [it])
  }
  const keys = Array.from(buckets.keys()).sort((a, b) => {
    const ia = order.indexOf(a)
    const ib = order.indexOf(b)
    return (ia < 0 ? 99 : ia) - (ib < 0 ? 99 : ib)
  })
  return keys.map(k => ({ kind: k, label: kindLabel(k), items: buckets.get(k)!.slice() }))
}

/**
 * 一个包里有没有可执行代码。这是导入时最要紧的一条：
 * 有代码就不是"装个配置"，而是在这台机器上运行别人写的东西。
 */
export function hasExecutable(items: PackItem[] | null | undefined): boolean {
  const all = Array.isArray(items) ? items : []
  return all.some(it => it?.executable === true || String(it?.type || '').toLowerCase() === 'tool')
}

/** 导出成功后的说法：路径和条数。 */
export function exportSummary(path: string, items: PackItem[] | null | undefined): string {
  const n = Array.isArray(items) ? items.length : 0
  const p = String(path || '').trim()
  if (!p) return n > 0 ? `已导出 ${n} 项，但没有拿到文件路径。` : '没有可导出的内容。'
  return `已导出 ${n} 项到 ${p}。`
}

/**
 * 导入前的风险提示。这是这个模块存在的核心理由：
 * 带可执行代码的包必须让人先看清要装什么，才能点确认。
 */
export function importRiskText(man: PackManifest | null | undefined, hasExec: boolean): string {
  const items = Array.isArray(man?.items) ? man!.items! : []
  if (items.length === 0) return '这个包是空的。'
  const exe = items.filter(it => it.executable === true).map(it => it.name)
  if (hasExec || exe.length > 0) {
    const names = exe.length > 0 ? exe.join('、') : '其中的工具'
    return `这个包含可执行代码（${names}）。安装后它们会在这台机器上运行。确认来源可信再继续。`
  }
  return `这个包只有配置和数据（${items.length} 项），不含可执行代码。`
}

/** 导入结果的总结：装了几项、跳过几项、是否还在等确认。 */
export function importSummary(res: PackImportResult | null | undefined): string {
  if (!res) return ''
  const ok = Array.isArray(res.installed) ? res.installed.length : 0
  const skip = Array.isArray(res.skipped) ? res.skipped.length : 0
  if (res.need_confirm) {
    return res.message || '这个包需要你确认后才能安装。'
  }
  if (ok === 0 && skip === 0) return res.message || '没有安装任何内容。'
  const parts: string[] = []
  if (ok > 0) parts.push(`安装了 ${ok} 项`)
  if (skip > 0) parts.push(`跳过 ${skip} 项`)
  return parts.join('，') + '。'
}

/** 默认的包标题：日期 + 条目数，用户不填时用。 */
export function defaultTitle(count: number, now = new Date()): string {
  const mm = String(now.getMonth() + 1).padStart(2, '0')
  const dd = String(now.getDate()).padStart(2, '0')
  return `agentgo 分享包 ${now.getFullYear()}-${mm}-${dd}（${count} 项）`
}
