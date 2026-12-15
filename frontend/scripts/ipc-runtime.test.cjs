// P0 回归：runtime 加载失败不得静默落到 mock；mock 只能显式开启。
const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const ts = require('typescript')

const src = f => path.resolve(__dirname, '../src/shared/ipc', f)
const compile = f => ts.transpileModule(fs.readFileSync(f, 'utf8'), { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 } }).outputText

/** 在可控的全局变量下加载 env.ts（它是模块级求值，所以每次都要重新加载）。 */
function loadEnv({ window: win, devServer = false } = {}) {
  const saved = new Map()
  if (win !== undefined) {
    saved.set('window', Object.prototype.hasOwnProperty.call(globalThis, 'window') ? globalThis.window : undefined)
    globalThis.window = win
  }
  try {
    const m = { exports: {} }
    const req = id => {
      if (id === './dev') return { devServer }
      throw new Error('unexpected require: ' + id)
    }
    new Function('require', 'module', 'exports', compile(src('env.ts')))(req, m, m.exports)
    return m.exports
  } finally {
    for (const [k, v] of saved) {
      if (v === undefined) delete globalThis[k]
      else globalThis[k] = v
    }
  }
}

const browserAt = (hostname, search = '', stored = null) => ({
  location: { hostname, search },
  localStorage: { getItem: () => stored },
})

test('env: 监听 127.0.0.1 的打包网页版不再被当成预览', () => {
  for (const host of ['127.0.0.1', 'localhost', '::1']) {
    const env = loadEnv({ window: browserAt(host), devServer: false })
    assert.equal(env.loopbackHost, true, host + ' 仍应识别为回环地址')
    assert.equal(env.mockRuntimeEnabled, false, host + ' 不能因为没有 runtime 就默认 mock')
  }
  // 旧的 previewHost 是这次回归的根因，不允许再作为"是否 mock"的判断依据。
  assert.equal('previewHost' in loadEnv({ window: browserAt('127.0.0.1'), devServer: false }), false)
})

test('env: mock 只由显式开关或 Vite 开发服务器开启', () => {
  assert.equal(loadEnv({ window: browserAt('127.0.0.1', '?mock=1'), devServer: false }).mockRuntimeEnabled, true)
  assert.equal(loadEnv({ window: browserAt('localhost', '?mock=true'), devServer: false }).mockRuntimeEnabled, true)
  assert.equal(loadEnv({ window: browserAt('127.0.0.1', '?mock'), devServer: false }).mockRuntimeEnabled, true)
  // 显式关闭优先于开发服务器默认值
  assert.equal(loadEnv({ window: browserAt('127.0.0.1', '?mock=0'), devServer: true }).mockRuntimeEnabled, false)
  assert.equal(loadEnv({ window: browserAt('127.0.0.1', '?t=token'), devServer: false }).mockRuntimeEnabled, false)
  // 生产环境：localStorage 的开关不算数（避免一次误存让打包产物长期跑假数据）
  assert.equal(loadEnv({ window: browserAt('127.0.0.1', '', '1'), devServer: false }).mockRuntimeEnabled, false)
  // Vite 开发服务器（npm run dev）没有 runtime.js，默认 mock；localStorage 可关掉
  assert.equal(loadEnv({ window: browserAt('127.0.0.1'), devServer: true }).mockRuntimeEnabled, true)
  assert.equal(loadEnv({ window: browserAt('127.0.0.1', '', '0'), devServer: true }).mockRuntimeEnabled, false)
  assert.equal(loadEnv({ window: browserAt('127.0.0.1', '', '1'), devServer: true }).mockRuntimeEnabled, true)
})

test('env: mockRuntimeFrom 的输入里根本没有 hostname', () => {
  const { mockRuntimeFrom } = loadEnv()
  assert.equal(mockRuntimeFrom({ dev: false, query: '', stored: null }), false)
  assert.equal(mockRuntimeFrom({ dev: true, query: '', stored: null }), true)
  assert.equal(mockRuntimeFrom({ dev: true, query: '?mock=0', stored: null }), false)
  assert.equal(mockRuntimeFrom({ dev: false, query: '?mock=1', stored: null }), true)
  // 生产忽略 localStorage；开发服务器里它只能显式关闭
  assert.equal(mockRuntimeFrom({ dev: false, query: '', stored: '1' }), false)
  assert.equal(mockRuntimeFrom({ dev: true, query: '', stored: '0' }), false)
  assert.equal(mockRuntimeFrom({ dev: true, query: '', stored: '1' }), true)
})

/** runtime.ts 用 require('./env')/require('./event-bus') 和全局 fetch/setTimeout。 */
function loadRuntime({ mock = false, fetchImpl = async () => { throw new Error('no fetch') } } = {}) {
  const m = { exports: {} }
  const events = { On: () => () => {} }
  const req = id => {
    if (id === './env') return { loopbackHost: true, mockRuntimeEnabled: mock }
    if (id === './event-bus') return { mockEvents: events }
    throw new Error('unexpected require: ' + id)
  }
  new Function('require', 'module', 'exports', 'fetch', compile(src('runtime.ts')))(req, m, m.exports, fetchImpl)
  return { mod: m.exports, events }
}

const html = () => ({ ok: true, status: 200, headers: { get: () => 'text/html; charset=utf-8' } })

test('runtime: mock 开启时返回 mock 事件并标记状态', async () => {
  const { mod, events } = loadRuntime({ mock: true })
  assert.equal(mod.runtimeStatus().mode, 'unknown')
  assert.equal(await mod.loadRuntime(10), null)
  assert.equal(mod.runtimeStatus().mode, 'mock')
  assert.equal(await mod.waitForWailsEvents(10), events)
  assert.equal(mod.wailsEvents(), events)
})

test('runtime: 服务端没有 runtime.js 时明确进入 unavailable，不返回 mock', async () => {
  const { mod, events } = loadRuntime({ mock: false, fetchImpl: async () => html() })
  const seen = []
  const off = mod.onRuntimeStatus(s => seen.push(s.mode + ':' + s.detail))
  assert.equal(await mod.loadRuntime(50), null)
  assert.equal(mod.runtimeStatus().mode, 'unavailable')
  assert.match(mod.runtimeStatus().detail, /\/wails\/runtime\.js/)
  assert.deepEqual(seen, ['unavailable:' + mod.runtimeStatus().detail])
  off()
  assert.equal(await mod.waitForWailsEvents(50), null)
  assert.equal(mod.wailsEvents(), null)
  assert.notEqual(await mod.loadRuntime(50), events)
  // 不能把"没有 runtime"伪装成 mock 事件
  assert.equal(mod.wailsEvents(), null)
})

test('runtime: runtime.js 存在但加载失败时也报 unavailable（不再静默）', async () => {
  const { mod } = loadRuntime({ mock: false, fetchImpl: async () => ({ ok: true, status: 200, headers: { get: () => 'text/javascript' } }) })
  assert.equal(await mod.loadRuntime(10), null)
  assert.equal(mod.runtimeStatus().mode, 'unavailable')
  assert.match(mod.runtimeStatus().detail, /runtime\.js/)
})

test('runtime: 不可用错误说清方法名、原因和 mock 开关', () => {
  const { mod } = loadRuntime({ mock: false })
  const err = mod.runtimeUnavailableError('ListSessions')
  assert.match(err.message, /AgentGo 运行时不可用/)
  assert.match(err.message, /ListSessions/)
  assert.match(err.message, /mock=1/)
})

/** call.ts：rt 可为 null；mockCall 只允许在显式 mock 时被调用。 */
function loadCall({ rt, mock = false }) {
  const m = { exports: {} }
  const state = { dispatch: 0, mock: 0, mockModules: 0 }
  const req = id => {
    if (id === './runtime') {
      return {
        SVC: 'svc',
        loadRuntime: async () => rt,
        runtimeUnavailableError: method => new Error('AgentGo 运行时不可用，' + method + ' 未执行（没有 runtime）'),
      }
    }
    if (id === './env') return { mockRuntimeEnabled: mock }
    if (id === './heal') return { callWithHeal: (_method, params, call) => call(params) }
    if (id === './mock/call') {
      state.mockModules++
      return { mockCall: () => { state.mock++; return Promise.resolve({ success: true, preview: true }) } }
    }
    throw new Error('unexpected require: ' + id)
  }
  new Function('require', 'module', 'exports', compile(src('call.ts')))(req, m, m.exports)
  return { ipc: m.exports, state }
}

test('call: runtime 为空且未开启 mock 时抛错，绝不返回假数据', async () => {
  const { ipc, state } = loadCall({ rt: null, mock: false })
  await assert.rejects(ipc.wailsCallRaw('ListSessions'), /AgentGo 运行时不可用.*ListSessions/)
  await assert.rejects(ipc.wailsCallRaw('NewSession', 'x'), /AgentGo 运行时不可用.*NewSession/)
  assert.equal(state.mock, 0)
  // 动态 import：没开 mock 时连假后端模块都不加载
  assert.equal(state.mockModules, 0)
})

test('call: 显式开启 mock 时才走 mockCall', async () => {
  const { ipc, state } = loadCall({ rt: null, mock: true })
  assert.deepEqual(await ipc.wailsCallRaw('ListSessions'), { success: true, preview: true })
  assert.equal(state.mock, 1)
})

test('call: 有 runtime 时永远走真实绑定，不碰 mock', async () => {
  const seen = []
  const { ipc, state } = loadCall({ rt: { Call: { ByName: (name, ...args) => { seen.push([name, args]); return Promise.resolve('real') } } }, mock: true })
  assert.equal(await ipc.wailsCallRaw('ListSessions'), 'real')
  assert.deepEqual(seen, [['svc.ListSessions', []]])
  assert.equal(state.mock, 0)
})
