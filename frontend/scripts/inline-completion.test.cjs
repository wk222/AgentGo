// 内联补全决策单测：什么时候问、清理返回值、什么值得显示。
const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const Module = require('node:module')
const ts = require('typescript')

const file = path.resolve(__dirname, '../src/features/workspace/inlineCompletion.ts')
const out = ts.transpileModule(fs.readFileSync(file, 'utf8'), {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 },
}).outputText
const mod = new Module(file)
mod._compile(out, file)
const m = mod.exports

const base = (over = {}) => ({
  prefix: 'func main() {\n\tfmt.Println(',
  suffix: ')\n}\n',
  trigger: 'auto',
  sinceLastRequestMs: 1000,
  midLine: false,
  lineSoFar: '\tfmt.Println(',
  hasSuggestion: false,
  ...over,
})

test('自动触发：刚敲过字就不问（防抖）', () => {
  const v = m.decide(base({ sinceLastRequestMs: 100 }))
  assert.equal(v.ask, false)
  assert.match(v.reason, /idle window/)
})

test('自动触发：过了空闲窗口就问，并给出截断后的上下文', () => {
  const v = m.decide(base())
  assert.equal(v.ask, true)
  assert.equal(typeof v.prefix, 'string')
  assert.equal(typeof v.suffix, 'string')
})

test('手动触发不受防抖限制，上下文可以很短', () => {
  assert.equal(m.decide(base({ trigger: 'manual', sinceLastRequestMs: 0, prefix: 'x' })).ask, true)
})

test('前缀空空如也（含手动）都不问', () => {
  assert.equal(m.decide(base({ trigger: 'manual', prefix: '', lineSoFar: '' })).ask, false)
  assert.equal(m.decide(base({ prefix: '  \n\t' })).ask, false)
})

test('自动触发时不在行中间问；手动允许', () => {
  assert.equal(m.decide(base({ midLine: true })).ask, false)
  assert.equal(m.decide(base({ midLine: true, trigger: 'manual' })).ask, true)
})

test('已经有建议在显示时不重复问', () => {
  const v = m.decide(base({ hasSuggestion: true }))
  assert.equal(v.ask, false)
  assert.match(v.reason, /already showing/)
})

test('声明开头结尾不问（import / func / return 之后）', () => {
  for (const line of ['import ', 'func ', 'return ', 'class ', 'const ']) {
    assert.equal(m.decide(base({ lineSoFar: line })).ask, false, line)
  }
})

test('注释里不问', () => {
  assert.equal(m.decide(base({ lineSoFar: '// 这里解释一下' })).ask, false)
  assert.equal(m.decide(base({ lineSoFar: '  * 续行注释' })).ask, false)
  assert.equal(m.decide(base({ lineSoFar: '# 标题' })).ask, false)
})

test('上下文按上限截断：前缀保留结尾，后缀保留开头', () => {
  const long = 'a'.repeat(9000)
  const v = m.decide(base({ prefix: long, suffix: long }))
  assert.equal(v.ask, true)
  assert.equal(v.prefix.length, 4000)
  assert.equal(v.suffix.length, 1000)
  // 前缀保留尾部（离光标最近的代码）
  assert.equal(v.prefix, 'a'.repeat(4000))
  assert.equal(v.suffix, 'a'.repeat(1000))
})

test('清理返回值：去掉代码围栏、反引号、说明行', () => {
  assert.equal(m.normalizeSuggestion('```go\nx := 1\n```'), 'x := 1')
  assert.equal(m.normalizeSuggestion('`x := 1`'), 'x := 1')
  assert.equal(m.normalizeSuggestion("Here's the completion:\nx := 1"), 'x := 1')
  assert.equal(m.normalizeSuggestion('suggestion:\nx := 1'), 'x := 1')
  assert.equal(m.normalizeSuggestion(''), '')
  assert.equal(m.normalizeSuggestion('\n\nx := 1\n\n'), 'x := 1')
})

test('清理保留行首缩进，只去掉行尾空白', () => {
  assert.equal(m.normalizeSuggestion('\tif x {\n\t\ty()   \n\t}'), '\tif x {\n\t\ty()\n\t}')
})

test('值得显示：空的不显示，重复 prefix 尾巴的不显示', () => {
  assert.equal(m.worthShowing('', 'abc'), false)
  assert.equal(m.worthShowing('   \n ', 'abc'), false)
  assert.equal(m.worthShowing('println(x)', 'fmt.'), true)
  const prefix = 'fmt.Prin'
  assert.equal(m.worthShowing('fmt.Prin', prefix), false)
})
