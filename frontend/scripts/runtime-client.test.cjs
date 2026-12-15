// No additional test dependency: compile the shared client with installed TS.
const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const Module = require('node:module')
const ts = require('typescript')
const file = path.resolve(__dirname, '../src/shared/runtime-client.ts')
const compiled = ts.transpileModule(fs.readFileSync(file, 'utf8'), { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 } }).outputText
const mod = new Module(file)
mod._compile(compiled, file)
const { RuntimeClient, runLogToEvent } = mod.exports

const tick = () => new Promise(resolve => setImmediate(resolve))
const settle = async () => { for (let i = 0; i < 6; i++) await tick() }

/** 假 transport：记录 IPC 调用，把 on('engine:event') 的监听器暴露成 emit。 */
function harness(respond) {
  const calls = []
  let listener = null
  const transport = {
    call: async (method, ...args) => {
      calls.push([method, ...args])
      return respond ? respond(method, args) : { success: true, events: [] }
    },
    on: (name, fn) => { listener = fn; return () => { listener = null } },
  }
  const got = []
  const client = new RuntimeClient(transport)
  const stop = client.subscribe(null, ev => got.push(ev))
  const emit = (seq, type, payload = {}, run = 'r', session = 's') =>
    listener({ name: 'engine:event', data: { run_id: run, session_id: session, seq, type, payload } })
  return { calls, got, emit, stop }
}

test('session isolation, duplicates, late delivery and resumed segments', () => {
  let listener, sid = 'one', disposed = false
  const client = new RuntimeClient({ call: async () => {}, on: (_, fn) => { listener = fn; return () => { disposed = true } } })
  const got = []
  const stop = client.subscribe(() => sid, ev => got.push(ev.type))
  const emit = (seq, type, session_id = 'one', run_id = 'r') => listener({ run_id, session_id, seq, type })
  emit(1, 'token', 'other')
  emit(1, 'token'); emit(1, 'token'); emit(2, 'done'); emit(1, 'token')
  emit(3, 'status'); emit(4, 'token'); emit(5, 'done')
  sid = 'two'; emit(6, 'token'); emit(1, 'token', 'two', 'next')
  assert.deepEqual(got, ['token', 'done', 'status', 'token', 'done', 'token'])
  stop(); assert.equal(disposed, true)
})

test('subscribing without a session filter delivers every session once', () => {
  let listener
  const client = new RuntimeClient({ call: async () => {}, on: (_, fn) => { listener = fn; return () => {} } })
  const got = []
  client.subscribe(null, ev => got.push(`${ev.session_id}:${ev.type}`))
  const emit = (seq, type, session_id, run_id) => listener({ run_id, session_id, seq, type })
  emit(1, 'token', 'a', 'ra'); emit(1, 'token', 'b', 'rb'); emit(1, 'token', 'a', 'ra'); emit(2, 'done', 'b', 'rb')
  listener({ session_id: 'a', seq: 3, type: 'token' }) // no run id: dropped
  assert.deepEqual(got, ['a:token', 'b:token', 'b:done'])
})

test('failed starts reject and cancellation uses unified endpoint', async () => {
  const calls = []
  const client = new RuntimeClient({ call: async (...args) => { calls.push(args); return { success: false, error: 'offline' } }, on: () => () => {} })
  await assert.rejects(client.start('s', 'hello'), /offline/)
  await client.cancel('s')
  assert.deepEqual(calls, [['RunEngine', '', 's', 'hello', []], ['CancelEngineSession', 's']])
})

test('断线丢事件后按 GetRunEvents 补齐：排序、去重，回放先于缓冲的实时事件', async () => {
  const replay = {
    success: true,
    run: { seq: 4, status: 'completed' },
    // 故意乱序：客户端仍按 seq 升序补
    events: [
      { session_id: 's', seq: 4, run_id: 'r', kind: 'tool_result', call_id: 'b', name: 'grep', payload_json: '{"output":"ok","is_error":false}' },
      { session_id: 's', seq: 1, run_id: 'r', kind: 'status', payload_json: '{"state":"started"}' },
      { session_id: 's', seq: 3, run_id: 'r', kind: 'tool_call', call_id: 'b', name: 'grep', payload_json: '{"arguments":"{}"}' },
      { session_id: 's', seq: 2, run_id: 'r', kind: 'tool_call', call_id: 'a', name: 'read', payload_json: '{"arguments":"{}"}' },
    ],
  }
  const h = harness(() => replay)
  h.emit(1, 'status', { state: 'started' })
  h.emit(2, 'tool_call', { id: 'a', name: 'read', arguments: '{}' })
  h.emit(5, 'status', { state: 'running' }) // seq 3/4 丢失：触发补齐
  await settle()
  assert.deepEqual(h.calls, [['GetRunEvents', 's', 0, 1000]])
  assert.deepEqual(h.got.map(e => e.type + ':' + (e.payload?.id || e.payload?.state || '')), [
    'status:started',     // 实时
    'tool_call:a',        // 实时
    'tool_call:b',        // 回放补齐（seq 3）
    'tool_result:b',      // 回放补齐（seq 4）
    'status:running',     // 缓冲的实时事件，补齐后放行
  ])
  assert.equal(h.got[2].replayed, true)
  assert.equal(h.got[4].replayed, undefined)
})

test('回放游标随 run.seq 前进，下一次只取新增事件', async () => {
  const h = harness((_method, args) => (
    args[1] === 0
      ? { success: true, run: { seq: 4 }, events: [] }
      : { success: true, run: { seq: 9 }, events: [] }
  ))
  h.emit(1, 'status', { state: 'started' })
  h.emit(5, 'status', { state: 'running' }) // 第一次补齐：afterSeq=0，游标推进到 4
  await settle()
  h.emit(10, 'status', { state: 'thinking' }) // 第二次补齐：afterSeq=4
  await settle()
  assert.deepEqual(h.calls.map(c => c[2]), [0, 4])
})

test('回放进行中到达的实时事件先缓冲，完成后按序放行', async () => {
  let release
  const gate = new Promise(resolve => { release = resolve })
  const h = harness(() => gate)
  h.emit(1, 'tool_call', { id: 'a' })
  h.emit(3, 'tool_call', { id: 'c' }) // 缺口：补齐开始，自身进入缓冲
  h.emit(4, 'tool_result', { id: 'c', output: 'ok' }) // 补齐期间到达，也进入缓冲
  await tick()
  release({
    success: true,
    run: { seq: 2 },
    events: [{ session_id: 's', seq: 2, run_id: 'r', kind: 'tool_call', call_id: 'b', name: 'grep', payload_json: '{"arguments":"{}"}' }],
  })
  await settle()
  assert.deepEqual(h.got.map(e => e.type + ':' + (e.payload?.id || '')), [
    'tool_call:a', 'tool_call:b', 'tool_call:c', 'tool_result:c',
  ])
})

test('回放失败不吞掉已缓冲的实时事件', async () => {
  const warn = console.warn
  console.warn = () => {}
  try {
    const h = harness(() => { throw new Error('offline') })
    h.emit(1, 'status', { state: 'started' })
    h.emit(4, 'status', { state: 'running' })
    await settle()
    assert.deepEqual(h.got.map(e => e.seq), [1, 4])
  } finally {
    console.warn = warn
  }
})

test('实时重复与乱序（seq 回退）仍然按高水位丢弃', () => {
  const h = harness()
  h.emit(3, 'tool_call', { id: 'a' })
  h.emit(3, 'tool_call', { id: 'a' })
  h.emit(2, 'tool_call', { id: 'b' })
  assert.deepEqual(h.got.map(e => e.seq), [3])
})

test('回放只补本次订阅里跟踪过的 run，不重放订阅之前的历史', async () => {
  const h = harness(() => ({
    success: true,
    run: { seq: 3 },
    events: [
      { session_id: 's', seq: 2, run_id: 'old', kind: 'tool_call', call_id: 'x', name: 't', payload_json: '{}' },
      { session_id: 's', seq: 3, run_id: 'r', kind: 'tool_result', call_id: 'a', name: 'read', payload_json: '{"output":"ok"}' },
    ],
  }))
  h.emit(1, 'tool_call', { id: 'a', name: 'read' })
  h.emit(4, 'status', { state: 'running' })
  await settle()
  assert.deepEqual(h.got.map(e => e.session_id + ':' + e.run_id + ':' + e.type), [
    's:r:tool_call', 's:r:tool_result', 's:r:status',
  ])
})

test('runLogToEvent 把持久化字段还原成实时事件的形状', () => {
  assert.deepEqual(
    runLogToEvent({ session_id: 's', seq: 3, run_id: 'r', kind: 'tool_call', call_id: 'c1', name: 'read', payload_json: '{"arguments":"{\\"p\\":1}"}' }),
    { run_id: 'r', session_id: 's', seq: 3, type: 'tool_call', payload: { id: 'c1', name: 'read', arguments: '{"p":1}' }, replayed: true },
  )
  assert.deepEqual(
    runLogToEvent({ session_id: 's', seq: 9, run_id: 'r', kind: 'done', payload_json: '{"error":"","pending":false,"messages":2}' }).payload,
    // messages 是条数不是数组：不能交给 UI 当消息列表
    { error: '', pending: false, degraded: undefined },
  )
  assert.equal(runLogToEvent({ session_id: 's', seq: 1, run_id: 'r', kind: 'token' }), null)
  assert.equal(runLogToEvent({ session_id: 's', seq: 1, run_id: 'r', kind: 'status', payload_json: '{oops' }).payload.state, undefined)
  assert.equal(runLogToEvent(null), null)
  assert.equal(runLogToEvent({ seq: 1, run_id: 'r', kind: 'status' }), null)
})

