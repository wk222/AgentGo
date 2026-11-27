// 模型调用要重试时，后端发 notice 事件；状态栏要说"限流，几秒后重试（第几次）"，否则限流的几十秒里界面像卡住。
const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const Module = require('node:module')
const ts = require('typescript')

function loadTs(rel) {
  const file = path.resolve(__dirname, '..', rel)
  const out = ts.transpileModule(fs.readFileSync(file, 'utf8'), {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 },
    fileName: file,
  }).outputText
  const mod = new Module(file)
  mod.filename = file
  mod._modulePaths = Module._nodeModulePaths(path.dirname(file))
  mod._compile(out, file)
  return mod.exports
}

const { retryStatusLine } = loadTs('src/features/chat/retryNotice.ts')

test('限流：说明等多久和第几次', () => {
  assert.equal(
    retryStatusLine({ kind: 'model_retry', reason: 'rate_limited', attempt: 2, max_attempts: 8, wait_seconds: 5 }),
    '模型限流，5 秒后重试（第 2/8 次）…',
  )
})

test('限流但没有等待时间：不写"0 秒"', () => {
  const s = retryStatusLine({ kind: 'model_retry', reason: 'rate_limited', attempt: 1, max_attempts: 8, wait_seconds: 0 })
  assert.equal(s, '模型限流，稍后重试（第 1/8 次）…')
  assert.doesNotMatch(s, /0 秒/)
})

test('服务端错误：不说限流', () => {
  const s = retryStatusLine({ kind: 'model_retry', reason: 'transient', attempt: 3, max_attempts: 5, wait_seconds: 0 })
  assert.equal(s, '模型服务异常，正在重试（第 3/5 次）…')
})

test('缺次数时只省略括号，不出现 NaN 或 undefined', () => {
  const s = retryStatusLine({ kind: 'model_retry', reason: 'transient' })
  assert.equal(s, '模型服务异常，正在重试…')
  assert.doesNotMatch(s, /NaN|undefined/)
})

test('别的 notice 或空载荷：不改状态栏', () => {
  assert.equal(retryStatusLine({ kind: 'something_else', text: 'x' }), '')
  assert.equal(retryStatusLine(undefined), '')
  assert.equal(retryStatusLine(null), '')
  assert.equal(retryStatusLine({}), '')
})
