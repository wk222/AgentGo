// 由 wails.ts 机械拆分而来（见 docs/plan.md F6）。
import { loopbackHost, mockRuntimeEnabled } from './env'
import { mockEvents } from './mock/events'

export const SVC = 'agentgo/internal/bridge.AppService'
export const WAILS_RUNTIME_PATH = '/wails/runtime.js'
export const importRuntime = new Function('path', 'return import(path)') as (path: string) => Promise<any>

export type WailsRuntime = { Call: any; Events: any }

export let _rt: WailsRuntime | null = null
export let _rtPromise: Promise<WailsRuntime | null> | null = null

/**
 * unknown=还没试过；ready=真运行时；mock=显式开启的模拟数据；unavailable=加载失败。
 * 状态一变化就通知 UI（状态栏显示"模拟数据 / 运行时不可用"），失败不再静默。
 */
export type RuntimeMode = 'unknown' | 'ready' | 'mock' | 'unavailable'
export interface RuntimeStatus { mode: RuntimeMode; detail: string }

let status: RuntimeStatus = { mode: 'unknown', detail: '' }
const statusListeners = new Set<(s: RuntimeStatus) => void>()
let previewLogged = false

export function runtimeStatus(): RuntimeStatus { return status }

export function onRuntimeStatus(fn: (s: RuntimeStatus) => void): () => void {
  statusListeners.add(fn)
  return () => { statusListeners.delete(fn) }
}

export function setRuntimeStatus(mode: RuntimeMode, detail = '') {
  if (status.mode === mode && status.detail === detail) return
  status = { mode, detail }
  for (const fn of Array.from(statusListeners)) {
    try { fn(status) } catch (e) { console.error('[AgentGo] runtime status listener:', e) }
  }
}

export function logPreviewOnce() {
  setRuntimeStatus('mock', 'mock runtime：当前显示的是模拟数据')
  if (previewLogged) return
  previewLogged = true
  console.info('[AgentGo] 使用模拟数据（?mock=1 或 Vite 开发服务器）；桌面版与 agentgo-web 会连真实 runtime。')
}

/** 绝对地址：避免 new Function 里的 import() 按创建它的脚本（而不是当前页面）去解析相对路径。 */
function runtimeURL(): string {
  try {
    return new URL(WAILS_RUNTIME_PATH, document.baseURI || window.location.href).href
  } catch {
    return WAILS_RUNTIME_PATH
  }
}

/**
 * 只问"这个地址有没有提供 runtime"，不问 hostname 是不是 127.0.0.1：
 * 网页版本身也监听 127.0.0.1:8788，把回环地址当预览正是"看起来一切正常、其实全是假数据"的来源。
 */
async function probeRuntime(): Promise<{ served: boolean; detail: string }> {
  if (!loopbackHost) return { served: true, detail: '' }
  try {
    const r = await fetch(runtimeURL(), { cache: 'no-store' })
    const type = r.headers.get('content-type') || ''
    if (r.ok && /javascript/i.test(type)) return { served: true, detail: '' }
    return { served: false, detail: WAILS_RUNTIME_PATH + ' 不可用（HTTP ' + r.status + (type ? '，' + type : '') + '）' }
  } catch (e) {
    return { served: false, detail: '无法请求 ' + WAILS_RUNTIME_PATH + '：' + (e instanceof Error ? e.message : String(e)) }
  }
}

function markUnavailable(detail: string): null {
  // 明明该有 runtime 却没加载上：不要把失败缓存一辈子，下次调用再试。
  _rtPromise = null
  setRuntimeStatus('unavailable', detail)
  return null
}

export function loadRuntime(maxMs = 2500): Promise<WailsRuntime | null> {
  if (_rt) return Promise.resolve(_rt)
  if (mockRuntimeEnabled) {
    logPreviewOnce()
    return Promise.resolve(null)
  }
  if (_rtPromise) return _rtPromise

  _rtPromise = (async () => {
    const probe = await probeRuntime()
    if (!probe.served) return markUnavailable(probe.detail)
    const deadline = Date.now() + maxMs
    const url = runtimeURL()
    let lastError = ''
    while (Date.now() < deadline) {
      try {
        const mod = await importRuntime(url)
        if (mod?.Call?.ByName) {
          _rt = mod as WailsRuntime
          setRuntimeStatus('ready')
          return _rt
        }
        lastError = WAILS_RUNTIME_PATH + ' 已加载，但没有 Call.ByName'
      } catch (e) {
        lastError = '加载 ' + WAILS_RUNTIME_PATH + ' 失败：' + (e instanceof Error ? e.message : String(e))
      }
      await new Promise(r => setTimeout(r, 120))
    }
    return markUnavailable(lastError || '加载 ' + WAILS_RUNTIME_PATH + ' 超时')
  })()

  return _rtPromise
}

/** runtime 不可用时 invoke 抛出的错误：说清哪个方法没执行、为什么，以及 mock 的开启方式。 */
export function runtimeUnavailableError(method: string): Error {
  const detail = status.mode === 'unavailable' && status.detail ? status.detail : '没有加载到 ' + WAILS_RUNTIME_PATH
  return new Error(
    'AgentGo 运行时不可用，' + method + ' 未执行（' + detail + '）。' +
    '请改用桌面版或 agentgo-web 打开；只有在本地预览时才用 ?mock=1 显式开启模拟数据。',
  )
}

export function wailsEvents(): { On: (...a: any[]) => any } | null {
  if (_rt?.Events?.On) return _rt.Events
  if (mockRuntimeEnabled) {
    logPreviewOnce()
    return mockEvents
  }
  return null
}

export async function waitForWailsEvents(maxMs = 3000) {
  if (mockRuntimeEnabled) {
    logPreviewOnce()
    return mockEvents
  }
  const rt = await loadRuntime(maxMs)
  if (rt?.Events?.On) return rt.Events
  // 运行时确实不可用：返回 null 让调用方跳过订阅；UI 通过 runtimeStatus() 展示降级原因。
  return null
}
