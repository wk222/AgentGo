// 「我授权过什么」模型单测：三类权限的持久程度、排序、分组、结论、路径缩写。
const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const Module = require('node:module')
const ts = require('typescript')

const file = path.resolve(__dirname, '../src/features/settings/grantsModel.ts')
const out = ts.transpileModule(fs.readFileSync(file, 'utf8'), {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 },
}).outputText
const mod = new Module(file)
mod._compile(out, file)
const m = mod.exports

test('持久程度：会话 < 工作区 < 磁盘，这是本面板最重要的一条信息', () => {
  assert.equal(m.persistenceOf('tool'), 'session')
  assert.equal(m.persistenceOf('pattern'), 'workspace')
  assert.equal(m.persistenceOf('path'), 'disk')
  assert.equal(m.persistenceLabel('session'), '本会话有效')
  assert.equal(m.persistenceLabel('workspace'), '这个工作区有效')
  assert.equal(m.persistenceLabel('disk'), '重启后依然有效')
})

test('本会话记住的工具：去重、去空、排序，不改原数组', () => {
  const list = ['edit', '  ', 'edit', 'execute_bash', '']
  assert.deepEqual(m.sortRememberedTools(list), ['edit', 'execute_bash'].sort())
  assert.deepEqual(list, ['edit', '  ', 'edit', 'execute_bash', ''], '原数组必须保持不变')
  assert.deepEqual(m.sortRememberedTools(null), [])
  assert.deepEqual(m.sortRememberedTools(undefined), [])
})

test('规则排序：同一工具的几条放在一起', () => {
  const rules = [
    { tool: 'execute_bash', prefix: 'npm test' },
    { tool: 'execute_bash', prefix: 'go build' },
    { tool: 'edit', prefix: '' },
  ]
  assert.deepEqual(
    m.sortPatternRules(rules).map(r => `${r.tool}:${r.prefix}`),
    ['edit:', 'execute_bash:go build', 'execute_bash:npm test'],
  )
  assert.deepEqual(m.sortPatternRules(null), [])
})

test('按工作区分组：工作区排序、组内路径排序、空路径跳过', () => {
  const groups = m.groupGrantsByWorkspace([
    { workspace: 'ws2', path: 'C:\\z' },
    { workspace: 'ws1', path: 'C:\\b' },
    { workspace: 'ws1', path: 'C:\\a' },
    { workspace: 'ws1', path: '' },
  ])
  assert.deepEqual(groups.map(g => g.workspace), ['ws1', 'ws2'])
  assert.deepEqual(groups[0].paths, ['C:\\a', 'C:\\b'])
  assert.deepEqual(m.groupGrantsByWorkspace(null), [])
})

test('结论：全空 / 只有会话级 / 三类都有', () => {
  assert.match(m.grantsHeadline([], [], []), /每次都会问你/)
  assert.match(m.grantsHeadline(null, null, null), /每次都会问你/)
  assert.equal(m.grantsHeadline(['edit'], [], []), '1 个工具在本会话不再问。')
  const all = m.grantsHeadline(['edit'], [{ tool: 'execute_bash', prefix: 'go test' }], [
    { workspace: 'ws', path: 'C:\\x' },
  ])
  assert.match(all, /1 个工具在本会话不再问/)
  assert.match(all, /1 条命令规则在这个工作区生效/)
  assert.match(all, /1 个工作区外目录已放开（重启后仍有效）/)
})

test('路径缩写：保留尾部，分隔符跟着原路径走', () => {
  assert.equal(m.shortenPath('C:\\Users\\wgk\\Documents\\GitHub\\agentgo'), '…\\GitHub\\agentgo')
  assert.equal(m.shortenPath('/home/user/projects/app'), '…/projects/app')
  assert.equal(m.shortenPath('app'), 'app')
  assert.equal(m.shortenPath(''), '')
  assert.equal(m.shortenPath('C:\\a'), 'C:\\a')
  assert.equal(m.shortenPath('C:\\a\\b\\c', 1), '…\\c')
})

test('创建时间：能解析给日期，不能解析原样返回，空给空', () => {
  assert.equal(m.createdLabel(''), '')
  assert.equal(m.createdLabel(undefined), '')
  assert.equal(m.createdLabel('2026-11-28T10:00:00Z'), '2026-11-28')
  assert.equal(m.createdLabel('not a date'), 'not a date')
})
