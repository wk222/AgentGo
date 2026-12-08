// IPC 自愈：Wails 绑定层在执行 Go 方法之前，会把每个 JS 实参 json.Unmarshal 成对应的 Go 类型。
// 解析失败时报：
//   could not parse argument #3: json: cannot unmarshal string into Go value of type []string
// 这一步发生在方法体运行之前，所以“按报错把该实参转成 Go 想要的类型，再重试一次”没有副作用风险。
// 只处理这一种错误；方法已经跑起来之后的任何失败都不重试。

export type BindMismatch = { index: number; want: string }

const BIND_ERR = /could not parse argument #(\d+):[^\n]*?cannot unmarshal [^\n]*? into Go value of type ([^\s"]+(?: \{\})?)/

/** 从绑定层报错里取出出错实参下标（0 起）与 Go 期望类型；不是这类错误返回 null。 */
export function parseBindMismatch(err: unknown): BindMismatch | null {
  const raw = err instanceof Error ? err.message : typeof err === 'string' ? err : JSON.stringify(err ?? '')
  const m = BIND_ERR.exec(raw || '')
  if (!m) return null
  return { index: Number(m[1]), want: m[2] }
}

function parseJSON(s: string): unknown {
  try { return JSON.parse(s) } catch { return undefined }
}

/** 按 Go 类型把一个值转成它能接受的形态；无法安全转换返回 undefined（不重试）。 */
export function coerceArg(value: unknown, want: string): { value: unknown } | undefined {
  if (want === '[]uint8') return undefined // []byte 在 JSON 里是 base64 字符串，绝不包成数组
  if (want.startsWith('[]')) {
    if (Array.isArray(value)) return undefined
    if (value === null || value === undefined || value === '') return { value: [] }
    if (typeof value === 'string') {
      const parsed = parseJSON(value)
      if (Array.isArray(parsed)) return { value: parsed }
    }
    return { value: [value] }
  }
  if (want === 'string') {
    if (typeof value === 'number' || typeof value === 'boolean') return { value: String(value) }
    if (Array.isArray(value) && value.length <= 1) return { value: value.length ? String(value[0]) : '' }
    if (value && typeof value === 'object') return { value: JSON.stringify(value) }
    return undefined
  }
  if (want === 'bool') {
    if (value === 'true' || value === 'false') return { value: value === 'true' }
    if (Array.isArray(value) && value.length === 1 && typeof value[0] === 'boolean') return { value: value[0] }
    return undefined
  }
  if (/^(u?int(8|16|32|64)?|float(32|64))$/.test(want)) {
    if (typeof value === 'string' && value.trim() !== '' && Number.isFinite(Number(value))) return { value: Number(value) }
    if (Array.isArray(value) && value.length === 1 && typeof value[0] === 'number') return { value: value[0] }
    return undefined
  }
  if (want.startsWith('map[') || want === 'interface {}') {
    if (typeof value === 'string') {
      const parsed = parseJSON(value)
      if (parsed && typeof parsed === 'object') return { value: parsed }
    }
    return undefined
  }
  return undefined
}

export type HealRecord = { method: string; index: number; want: string; at: number }

// 自愈记录落盘：只写控制台的话，用户不开开发者工具就永远看不见，契约漂移会被长期掩盖。
// 存 localStorage（桌面 WebView 与浏览器版都可用），上限 100 条；读不到/写不进时静默降级为内存记录。
const HEAL_KEY = 'agentgo:ipc-heals:v1'
const HEAL_CAP = 100

function loadPersistedHeals(): HealRecord[] {
  try {
    const raw = globalThis.localStorage?.getItem(HEAL_KEY)
    const arr: unknown = raw ? JSON.parse(raw) : []
    if (!Array.isArray(arr)) return []
    return arr.filter(r => r && typeof r.method === 'string' && typeof r.at === 'number').slice(-HEAL_CAP)
  } catch { return [] }
}

function persistHeals() {
  try { globalThis.localStorage?.setItem(HEAL_KEY, JSON.stringify(healLog.slice(-HEAL_CAP))) } catch { /* 存储不可用就只留内存 */ }
}

const healLog: HealRecord[] = loadPersistedHeals()

function recordHeal(rec: HealRecord) {
  healLog.push(rec)
  while (healLog.length > HEAL_CAP) healLog.shift()
  persistHeals()
}

/** 最近发生过的自愈（契约漂移的证据，跨重启保留）；供诊断导出与测试使用。 */
export function recentHeals(): HealRecord[] { return healLog.slice() }
export function resetHeals() {
  healLog.length = 0
  try { globalThis.localStorage?.removeItem(HEAL_KEY) } catch { /* 同上 */ }
}

/**
 * 调用 call(params)；若因实参类型对不上而在方法执行前被拒绝，则修正那个实参重试一次。
 * 修不了、或重试仍失败，原样抛出（第二次的错误）。
 */
export async function callWithHeal(
  method: string,
  params: unknown[],
  call: (params: unknown[]) => Promise<unknown>,
): Promise<unknown> {
  try {
    return await call(params)
  } catch (err) {
    const mm = parseBindMismatch(err)
    if (!mm || mm.index < 0 || mm.index >= params.length) throw err
    const fixed = coerceArg(params[mm.index], mm.want)
    if (!fixed) throw err
    const next = params.slice()
    next[mm.index] = fixed.value
    recordHeal({ method, index: mm.index, want: mm.want, at: Date.now() })
    console.warn('[ipc] 契约漂移已自愈：' + method + ' 第 ' + (mm.index + 1) + ' 个参数按 ' + mm.want + ' 重试')
    return call(next)
  }
}
