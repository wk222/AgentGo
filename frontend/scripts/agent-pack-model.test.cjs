// 分享包模型单测：选包、分组、可执行代码判定、风险提示、导入总结。
const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const Module = require('node:module')
const ts = require('typescript')

const file = path.resolve(__dirname, '../src/features/extensions/agentPackModel.ts')
const out = ts.transpileModule(fs.readFileSync(file, 'utf8'), {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 },
}).outputText
const mod = new Module(file)
mod._compile(out, file)
const m = mod.exports

test('选包：空包不能导出', () => {
  assert.equal(m.hasSelection(m.emptySelection()), false)
  assert.equal(m.hasSelection(null), false)
  assert.equal(m.hasSelection({ workflows: ['a'], tools: [], innerapps: [] }), true)
  assert.equal(m.selectionCount({ workflows: ['a'], tools: ['b'], innerapps: ['c'] }), 3)
})

test('勾选：选中、取消、去重空值、不改原数组', () => {
  const a = ['x']
  assert.deepEqual(m.toggleItem(a, 'y'), ['x', 'y'])
  assert.deepEqual(m.toggleItem(a, 'x'), [])
  assert.deepEqual(m.toggleItem(a, '  '), ['x'])
  assert.deepEqual(a, ['x'], '原数组必须保持不变')
})

test('分组：顺序固定 工作流 → 工具 → 内部应用 → 其它', () => {
  const groups = m.groupItems([
    { type: 'innerapp', name: 'app1' },
    { type: 'tool', name: 't1' },
    { type: 'workflow', name: 'w1' },
    { type: 'weird', name: 'z' },
  ])
  assert.deepEqual(groups.map(g => g.kind), ['workflow', 'tool', 'innerapp', 'weird'])
  assert.deepEqual(groups.map(g => g.label), ['工作流', '动态工具', '内部应用', '其它'])
  assert.deepEqual(m.groupItems(null), [])
})

test('可执行代码：executable 标记或 type=tool 都算', () => {
  assert.equal(m.hasExecutable([{ type: 'workflow', name: 'w' }]), false)
  assert.equal(m.hasExecutable([{ type: 'workflow', name: 'w', executable: true }]), true)
  assert.equal(m.hasExecutable([{ type: 'tool', name: 't' }]), true, 'tool 即使没标记也算可执行')
  assert.equal(m.hasExecutable(null), false)
  assert.equal(m.hasExecutable([]), false)
})

test('风险提示：空包 / 有代码点名 / 只有配置', () => {
  assert.match(m.importRiskText({ items: [] }, false), /空/)
  assert.match(m.importRiskText(null, false), /空/)

  const exe = m.importRiskText({ items: [{ type: 'tool', name: 'my_tool', executable: true }] }, true)
  assert.match(exe, /可执行代码/)
  assert.match(exe, /my_tool/)
  assert.match(exe, /确认来源可信/)

  const safe = m.importRiskText({ items: [{ type: 'workflow', name: 'w1' }, { type: 'workflow', name: 'w2' }] }, false)
  assert.match(safe, /只有配置和数据/)
  assert.match(safe, /2 项/)
})

test('导入总结：等确认 / 装了 / 跳过 / 空', () => {
  assert.match(m.importSummary({ need_confirm: true, message: '请确认' }), /请确认/)
  assert.equal(m.importSummary(null), '')
  assert.equal(m.importSummary({ installed: [{ type: 'workflow', name: 'w' }], skipped: [] }), '安装了 1 项。')
  assert.equal(
    m.importSummary({ installed: [{ type: 'workflow', name: 'w' }], skipped: [{ type: 'tool', name: 't', reason: 'exists' }] }),
    '安装了 1 项，跳过 1 项。',
  )
  assert.match(m.importSummary({ installed: [], skipped: [] }), /没有安装/)
})

test('默认标题：带日期与条数', () => {
  const t = m.defaultTitle(3, new Date(2026, 10, 28))
  assert.match(t, /2026-11-28/)
  assert.match(t, /3 项/)
})
