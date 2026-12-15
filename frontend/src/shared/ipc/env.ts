// 由 wails.ts 机械拆分而来（见 docs/plan.md F6）。
import { devServer } from './dev'

export const isBrowser = typeof window !== 'undefined'

// 回环地址只说明服务可能跑在本机：网页版默认就监听 127.0.0.1:8788，
// `npm run dev` 的开发服务器也可能用同一个 hostname。因此它不能作为"这是 mock 预览"的依据。
export const loopbackHost = isBrowser && ['127.0.0.1', 'localhost', '::1', '[::1]'].includes(window.location.hostname)

export const MOCK_STORAGE_KEY = 'agentgo:mock-runtime'

export interface MockSignals {
  /** Vite 开发服务器（来自 ./dev 的 import.meta.env.DEV）。 */
  dev: boolean
  /** location.search，用来读 ?mock=1 / ?mock=0。 */
  query: string
  /** localStorage 里的 agentgo:mock-runtime。 */
  stored: string | null
}

/**
 * mock 是否开启：显式开关优先（?mock=1、?mock=0、localStorage），
 * 否则只在 Vite 开发服务器里默认开启（那里本来就没有 /wails/runtime.js）。
 * hostname 不参与判断——打包后的网页版监听 127.0.0.1 也必须是真运行时。
 */
export function mockRuntimeFrom(signals: MockSignals): boolean {
  let flag: string | null = null
  try { flag = new URLSearchParams(signals.query || '').get('mock') } catch { flag = null }
  if (flag === '' || flag === '1' || flag === 'true') return true
  if (flag === '0' || flag === 'false') return false
  if (signals.stored === '1') return true
  return signals.dev
}

function currentSignals(): MockSignals {
  if (!isBrowser) return { dev: false, query: '', stored: null }
  let stored: string | null = null
  try { stored = window.localStorage?.getItem(MOCK_STORAGE_KEY) ?? null } catch { stored = null }
  return {
    dev: devServer === true,
    query: window.location.search || '',
    stored,
  }
}

export const mockRuntimeEnabled = mockRuntimeFrom(currentSignals())
