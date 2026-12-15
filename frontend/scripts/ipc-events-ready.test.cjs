// P0 复核：事件订阅不再靠 mockEvents 兜底，runtime 先 unavailable 后 ready 必须自动恢复订阅。
const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const ts = require('typescript')

const file = path.resolve(__dirname, '../src/shared/ipc/events-ready.ts')
const compiled = ts.transpileModule(fs.readFileSync(file, 'utf8'), { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 } }).outputText
const load = () => {
  const m = { exports: {} }
  new Function('module', 'exports', compiled)(m, m.exports)
  return m.exports
}
const flush = () => new Promise(resolve => setImmediate(resolve))
const channel = { On: () => () => {} }

test('先 unavailable 后 ready：自动重跑 setup，并退订状态监听', async () => {
  const { setupEventsWhenReady } = load()
  let listener = null
  let unsubscribed = 0
  let waits = 0
  let unavailable = 0
  const setups = []
  const handle = setupEventsWhenReady({
    wait: async () => {
      waits++
      return waits === 1 ? null : channel
    },
    watch: fn => {
      listener = fn
      return () => { unsubscribed++ }
    },
    setup: events => setups.push(events),
    onUnavailable: () => unavailable++,
  })
  await handle.ready
  assert.equal(setups.length, 0, '第一次拿不到事件通道时不能订阅')
  assert.equal(unavailable, 1)
  assert.equal(typeof listener, 'function')

  // 其它状态不触发重试
  listener({ mode: 'unavailable', detail: 'runtime.js 404' })
  listener({ mode: 'mock', detail: '' })
  await flush()
  assert.equal(setups.length, 0)

  // runtime 变 ready：重跑 setup，并解除状态监听
  listener({ mode: 'ready', detail: '' })
  await flush()
  assert.equal(waits, 2)
  assert.equal(setups.length, 1)
  assert.equal(setups[0], channel)
  assert.equal(unsubscribed, 1)

  // 重复 ready 不会重复订阅
  listener({ mode: 'ready', detail: '' })
  await flush()
  assert.equal(setups.length, 1)
})

test('事件通道立即可用时只 setup 一次，不挂状态监听', async () => {
  const { setupEventsWhenReady } = load()
  let watched = 0
  const setups = []
  const handle = setupEventsWhenReady({
    wait: async () => channel,
    watch: () => { watched++; return () => {} },
    setup: events => setups.push(events),
  })
  await handle.ready
  assert.equal(setups.length, 1)
  assert.equal(watched, 0)
})

test('stop() 解除挂起：之后 ready 也不再订阅', async () => {
  const { setupEventsWhenReady } = load()
  let listener = null
  let unsubscribed = 0
  let setupCalls = 0
  const handle = setupEventsWhenReady({
    wait: async () => null,
    watch: fn => {
      listener = fn
      return () => { unsubscribed++ }
    },
    setup: () => { setupCalls++ },
  })
  await handle.ready
  handle.stop()
  assert.equal(unsubscribed, 1)
  listener({ mode: 'ready', detail: '' })
  await flush()
  assert.equal(setupCalls, 0)
})

test('stop() 发生在等待期间：稍后拿到通道也不订阅', async () => {
  const { setupEventsWhenReady } = load()
  let resolveWait
  let setupCalls = 0
  const handle = setupEventsWhenReady({
    wait: () => new Promise(resolve => { resolveWait = resolve }),
    watch: () => () => {},
    setup: () => { setupCalls++ },
  })
  const ready = handle.ready
  handle.stop()
  resolveWait(channel)
  await ready
  await flush()
  assert.equal(setupCalls, 0)
})

test('等待期间连续收到 ready 不会重复重试', async () => {
  const { setupEventsWhenReady } = load()
  let listener = null
  let waits = 0
  let resolveRetry
  const setups = []
  const handle = setupEventsWhenReady({
    wait: () => {
      waits++
      return waits === 1 ? Promise.resolve(null) : new Promise(resolve => { resolveRetry = resolve })
    },
    watch: fn => { listener = fn; return () => {} },
    setup: events => setups.push(events),
  })
  await handle.ready
  listener({ mode: 'ready', detail: '' })
  listener({ mode: 'ready', detail: '' })
  await flush()
  resolveRetry(channel)
  await flush()
  assert.equal(waits, 2)
  assert.equal(setups.length, 1)
})
