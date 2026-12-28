// 茶水间可用性共享探测：茶水间是扩展贡献的功能，不装扩展时面板不该露出永远报错的 tab。
// 三态：null = 尚未探测（先显示，避免闪烁）；true = 扩展在；false = 明确未启用（隐藏 tab）。
// 扩展可运行时启停，所以探测是慢速轮询而非一次性。
//
// 公共层不出现任何具体扩展的名字：哪个扩展提供茶水间由能力令牌发现——
// 扩展在 manifest 的 contributes 里声明 "lounge"，这里找正在运行且声明了
// 该令牌的那个。没有声明者就是没有茶水间，与具体部署无关。
import { ref } from 'vue'
import { extensionCall, registerDirectMethod } from '@agentgo/shared/wails'

export const loungeAvailable = ref<boolean | null>(null)

let probing = false
let timer: ReturnType<typeof setInterval> | null = null
let cachedId: string | null = null

// resolveLoungeExtension 在已安装扩展里找茶水间能力的承担者。
// 结果按实例缓存；探测失败时清缓存，下一轮重新发现（扩展可启停）。
export async function resolveLoungeExtension(): Promise<string | null> {
  if (cachedId) return cachedId
  try {
    registerDirectMethod('ListExtensions', 15000)
    const entries = await extensionCall<Array<{ id: string; running: boolean; contributes?: string[] }>>('ListExtensions', 15000)
    const hit = (entries || []).find(e => e.running && (e.contributes || []).includes('lounge'))
    cachedId = hit ? hit.id : null
  } catch {
    cachedId = null
  }
  return cachedId
}

// 与 TeamLoungeTab 同一条通道：lounge_state 是最轻的只读动作。
export async function probeLounge(): Promise<void> {
  if (probing) return
  probing = true
  try {
    const id = await resolveLoungeExtension()
    if (!id) {
      loungeAvailable.value = false
      return
    }
    registerDirectMethod('ExtensionCall', 120000)
    const res = await extensionCall<Record<string, any>>('ExtensionCall', 120000, id, 'lounge_state', JSON.stringify({ room: '全部' }))
    if (res && res.ok) {
      loungeAvailable.value = true
    } else if (String(res?.error || '').includes('未启用该扩展')) {
      loungeAvailable.value = false
      cachedId = null
    }
    // 其它错误（超时、忙）不定论：保持现状，下一轮再看
  } catch {
    // 桥还没起好等瞬态也不定论
  } finally {
    probing = false
  }
}

// ensureLoungeProbe 启动慢速轮询（幂等）；60s 一次，本地 IPC 成本可忽略。
export function ensureLoungeProbe(): void {
  if (timer) return
  void probeLounge()
  timer = setInterval(() => { void probeLounge() }, 60000)
}
