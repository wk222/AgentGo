// 会话界面接收运行事件的规则：运行中只认自己的 run_id，空闲时别处发起的新运行要接上。
const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const Module = require('node:module')
const ts = require('typescript')

const file = path.resolve(__dirname, '../src/stores/runEventGate.ts')
const out = ts.transpileModule(fs.readFileSync(file, 'utf8'), {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 },
}).outputText
const mod = new Module(file)
mod._compile(out, file)
const { takesRunEvent } = mod.exports

const st = (over) => ({ runID: 'run_1', sending: false, starting: false, ...over })

test('同一次运行的事件总是接收；还没有运行 id 时什么都接', () => {
  assert.equal(takesRunEvent(st({ sending: true }), 'run_1'), true)
  assert.equal(takesRunEvent(st({ runID: '' }), 'run_9'), true)
})

test('本页运行进行中，别的 run_id 是串话，不接', () => {
  assert.equal(takesRunEvent(st({ sending: true }), 'run_2'), false)
  assert.equal(takesRunEvent(st({ starting: true }), 'run_2'), false)
})

test('空闲时来了新的 run_id：别处发起的运行（任务图在后台跑完写回经理会话等），要接上', () => {
  assert.equal(takesRunEvent(st(), 'run_2'), true)
})

test('空闲时来的是别的运行的回放：不当作新运行', () => {
  assert.equal(takesRunEvent(st(), 'run_2', true), false)
})
