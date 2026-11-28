// 「我授权过什么」的纯展示逻辑：本会话记住的工具、工作区级规则、工作区外目录。
//
// 这是审批摩擦的另一半。摩擦面板告诉你有多少次被打断；这里告诉你有多少权限
// 已经悄悄留下来了。两者必须能放在一起看，否则"我说过一次同意"就变成一条
// 再也看不见的永久许可。
//
// 数据形状照后端实际返回（不要凭想象）：
//   - ListRememberedTools(sessionID) -> []string           本会话里"这个工具不再问"的工具名
//   - ListPatternRules()             -> {tool,prefix,workspace,created_at}  工作区级"这类命令可以"
//   - ListPathGrants(root)           -> {grants:[{workspace,path}],count,note} 工作区外目录
//
// 纯函数，不碰 DOM，方便单测。

/** Go: governance.PatternRule。工作区级规则，"这类命令可以"。 */
export interface PatternRule {
  tool: string
  prefix: string
  workspace?: string
  created_at?: string
}

/** Go: bridge.ListPathGrants 里的一条。 */
export interface PathGrant {
  workspace: string
  path: string
}

/**
 * 权限的持久程度。这是本面板最重要的一条信息：
 * 会话级的明天就没了，磁盘上的重启后还在。
 */
export type Persistence = 'session' | 'workspace' | 'disk'

export function persistenceOf(kind: 'tool' | 'pattern' | 'path'): Persistence {
  if (kind === 'tool') return 'session'
  if (kind === 'pattern') return 'workspace'
  return 'disk'
}

export function persistenceLabel(p: Persistence): string {
  switch (p) {
    case 'session': return '本会话有效'
    case 'workspace': return '这个工作区有效'
    case 'disk': return '重启后依然有效'
  }
}

/** 本会话记住的工具：按名字排序，去重。 */
export function sortRememberedTools(list: string[] | null | undefined): string[] {
  if (!Array.isArray(list)) return []
  return Array.from(new Set(list.map(t => String(t || '').trim()).filter(Boolean))).sort()
}

/**
 * 规则排序：先按工具，再按前缀。同一工具下的几条规则放在一起看，
 * 用户才知道"这个工具我到底放开了多少"。
 */
export function sortPatternRules(list: PatternRule[] | null | undefined): PatternRule[] {
  if (!Array.isArray(list)) return []
  return list.slice().sort((a, b) => {
    const t = (a.tool || '').localeCompare(b.tool || '')
    if (t !== 0) return t
    return (a.prefix || '').localeCompare(b.prefix || '')
  })
}

/** 按工作区分组目录授权。设置页要按工作区显示，否则看不出这是哪个项目下点的。 */
export function groupGrantsByWorkspace(grants: PathGrant[] | null | undefined): Array<{ workspace: string; paths: string[] }> {
  const all = Array.isArray(grants) ? grants : []
  const map = new Map<string, string[]>()
  for (const g of all) {
    const ws = g?.workspace || ''
    const p = g?.path || ''
    if (!p) continue
    const list = map.get(ws)
    if (list) list.push(p)
    else map.set(ws, [p])
  }
  const out = Array.from(map.entries()).map(([workspace, paths]) => ({
    workspace,
    paths: paths.slice().sort(),
  }))
  out.sort((a, b) => a.workspace.localeCompare(b.workspace))
  return out
}

/**
 * 一句话结论。分别说清楚三类各有多少，其中最该注意的是目录授权——
 * 它跨重启，而且用户往往不记得自己点过。
 */
export function grantsHeadline(
  tools: string[] | null | undefined,
  rules: PatternRule[] | null | undefined,
  grants: PathGrant[] | null | undefined,
): string {
  const t = Array.isArray(tools) ? tools.length : 0
  const r = Array.isArray(rules) ? rules.length : 0
  const g = Array.isArray(grants) ? grants.length : 0
  if (t === 0 && r === 0 && g === 0) {
    return '没有任何记住的授权：每次都会问你，工作区外也一个目录都没放开。'
  }
  const parts: string[] = []
  if (t > 0) parts.push(`${t} 个工具在本会话不再问`)
  if (r > 0) parts.push(`${r} 条命令规则在这个工作区生效`)
  if (g > 0) parts.push(`${g} 个工作区外目录已放开（重启后仍有效）`)
  return parts.join('；') + '。'
}

/** 路径太长时只显示尾部两段，前面用省略号；悬停仍能看到完整路径。 */
export function shortenPath(p: string, keep = 2): string {
  const s = String(p || '')
  if (!s) return ''
  const sep = s.includes('\\') ? '\\' : '/'
  const parts = s.split(/[\\/]+/).filter(Boolean)
  if (parts.length <= keep) return s
  return '…' + sep + parts.slice(-keep).join(sep)
}

/** 创建时间：后端给的是字符串，能解析才显示日期，否则原样返回。 */
export function createdLabel(raw?: string): string {
  const s = String(raw || '').trim()
  if (!s) return ''
  const t = Date.parse(s)
  if (Number.isNaN(t)) return s
  const d = new Date(t)
  const mm = String(d.getMonth() + 1).padStart(2, '0')
  const dd = String(d.getDate()).padStart(2, '0')
  return `${d.getFullYear()}-${mm}-${dd}`
}
