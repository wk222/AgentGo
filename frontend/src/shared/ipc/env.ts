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
  /** localStorage 里的 agentgo:mock-runtime（只在开发服务器生效，'0' 关闭）。 */
  stored: string | null
}

/** `?mock=1` → true，`?mock=0` → false，没写 → null。 */
export function mockQueryFlag(query: string): boolean | null {
  let flag: string | null = null
  try { flag = new URLSearchParams(query || '').get('mock') } catch { return null }
  if (flag === null) return null
  return flag === '' || flag === '1' || flag === 'true'
}

/**
 * mock 是否开启：
 * - `?mock=1` / `?mock=0` 是显式开关，任何环境都生效；
 * - 开发服务器（npm run dev）默认开启，localStorage 可写 '0' 关掉；
 * - 生产构建只认 URL 上写出来的开关，忽略 localStorage——一次误存的开关
 *   不能让打包产物长期跑假数据；hostname 也不参与判断。
 */
export function mockRuntimeFrom(signals: MockSignals): boolean {
  const explicit = mockQueryFlag(signals.query)
  if (explicit !== null) return explicit
  if (!signals.dev) return false
  return signals.stored !== '0'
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
