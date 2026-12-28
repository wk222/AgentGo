// 茶水间可用性共享探测：茶水间是扩展贡献的功能，不装扩展时面板不该露出永远报错的 tab。
// 三态：null = 尚未探测（先显示，避免闪烁）；true = 扩展在；false = 明确未启用（隐藏 tab）。
// 扩展可运行时启停，所以探测是慢速轮询而非一次性。
import { ref } from 'vue'
import { extensionCall, registerDirectMethod } from '@agentgo/shared/wails'

export const loungeAvailable = ref<boolean | null>(null)

let probing = false
let timer: ReturnType<typeof setInterval> | null = null

// 与 TeamLoungeTab 同一条通道：lounge_state 是最轻的只读动作。
export async function probeLounge(): Promise<void> {
  if (probing) return
  probing = true
  try {
    registerDirectMethod('ExtensionCall', 120000)
    const res = await extensionCall<Record<string, any>>('ExtensionCall', 120000, 'demo', 'lounge_state', JSON.stringify({ room: '全部' }))
    if (res && res.ok) {
      loungeAvailable.value = true
    } else if (String(res?.error || '').includes('未启用该扩展')) {
      loungeAvailable.value = false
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
