// 网关状态与能力清单的纯逻辑。
//
// 后端形状（internal/bridge/gateway_ipc.go、app_ipc.go、internal/capability/inventory.go）：
//   - GetGatewayStatus() -> {enabled, addr, endpoints: string[], note}
//       只有设置了 AGENTGO_GATEWAY_ADDR 或 AGENTGO_GATEWAY_PORT 且网关真的起来了，enabled 才为 true；
//       默认只监听本机回环。
//   - GetCapabilityInventory('json') -> {success, counts: {tool, skill, workflow, app, agent, channel, memory}}
//       只描述有什么，不授权；每次调用仍由治理层裁决。

export interface GatewayStatus {
  enabled?: boolean
  addr?: string
  endpoints?: string[]
  note?: string
}

export interface GatewayView {
  enabled: boolean
  addr: string
  endpoints: Array<{ url: string; path: string; label: string }>
  /** 地址是否只在本机可达。不是回环时要提醒——这等于把接口开给了别的机器。 */
  loopbackOnly: boolean
}

const ENDPOINT_LABELS: Array<[RegExp, string]> = [
  [/\/health$/, '健康检查'],
  [/\/v1\/chat\/completions$/, 'OpenAI 兼容对话'],
  [/\/v1\/models$/, '模型列表'],
  [/\/api\/v1\/chat\/stream$/, '对话流（SSE）'],
  [/\/api\/v1\/tasks\//, '任务事件'],
  [/\/api\/v1\/workflows\/\{id\}\/flowgram$/, '工作流画布'],
  [/\/api\/v1\/workflows\/\{id\}\/run$/, '运行工作流'],
  [/\/api\/v1\/workflows$/, '工作流列表'],
  [/\/api\/v1\/inner-apps\/\{name\}\/invoke$/, '调用内置应用'],
  [/\/api\/v1\/inner-apps\/\{name\}\/assets\//, '内置应用资源'],
  [/\/api\/v1\/inner-apps$/, '内置应用列表'],
]

export function endpointLabel(url: string): string {
  const hit = ENDPOINT_LABELS.find(([re]) => re.test(url))
  return hit ? hit[1] : ''
}

export function isLoopbackAddr(addr: string): boolean {
  const s = String(addr || '').trim()
  let host = s
  if (s.startsWith('[')) {
    // [::1]:80 —— 方括号里就是主机，后面的 :端口 不能再按「冒号分隔」去剥。
    host = s.slice(1, Math.max(1, s.indexOf(']')))
  } else if ((s.match(/:/g) || []).length === 1) {
    host = s.replace(/:\d*$/, '') // 127.0.0.1:80；裸 IPv6（多个冒号）保持原样
  }
  return host === '127.0.0.1' || host === 'localhost' || host === '::1' || host === ''
}

export function normalizeGateway(raw: GatewayStatus | null | undefined): GatewayView {
  const addr = String(raw?.addr || '').trim()
  const enabled = !!raw?.enabled && addr !== ''
  const urls = Array.isArray(raw?.endpoints) ? raw!.endpoints!.filter(u => typeof u === 'string' && u) : []
  return {
    enabled,
    addr,
    loopbackOnly: isLoopbackAddr(addr),
    endpoints: urls.map(url => ({
      url,
      path: url.replace(/^https?:\/\/[^/]+/, ''),
      label: endpointLabel(url),
    })),
  }
}

/** 能力清单的几类，固定顺序和中文名；清单里多出来的类原样排在后面，不丢。 */
const KIND_ORDER: Array<[string, string]> = [
  ['tool', '工具'], ['skill', '技能'], ['workflow', '工作流'], ['app', '内置应用'],
  ['agent', '子智能体'], ['channel', '渠道'], ['memory', '记忆'],
]

export function inventoryChips(counts: Record<string, number> | null | undefined): Array<{ kind: string; label: string; count: number }> {
  const c = counts && typeof counts === 'object' ? counts : {}
  const known = new Set(KIND_ORDER.map(([k]) => k))
  const out = KIND_ORDER.map(([kind, label]) => ({ kind, label, count: Number(c[kind] || 0) }))
  for (const kind of Object.keys(c).sort()) {
    if (!known.has(kind)) out.push({ kind, label: kind, count: Number(c[kind] || 0) })
  }
  return out
}

export function gatewayHeadline(v: GatewayView): string {
  if (!v.enabled) return '网关没有开启：外部程序（脚本、其他应用）现在连不到 AgentGo。'
  if (!v.loopbackOnly) return `网关已开启，监听 ${v.addr}——不只是本机，同一网络里的其他机器也能连。`
  return `网关已开启，只在本机可达：${v.addr}。`
}

/** 启用说明：照实说是环境变量，界面里没有开关。 */
export const GATEWAY_ENABLE_HINT =
  '在启动 AgentGo 前设置环境变量 AGENTGO_GATEWAY_PORT=端口（只监听本机），' +
  '或 AGENTGO_GATEWAY_ADDR=地址:端口，然后重启。'
