// 「等你处理」模型单测：合并审批与提问、过滤已处理项、结论文字。
const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const Module = require('node:module')
const ts = require('typescript')

const file = path.resolve(__dirname, '../src/features/tasks/pendingModel.ts')
const out = ts.transpileModule(fs.readFileSync(file, 'utf8'), {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 },
}).outputText
const mod = new Module(file)
mod._compile(out, file)
const m = mod.exports

test('审批排在提问前面，字段按后端真实形状读取（提问 DTO 是大写字段）', () => {
  const items = m.normalizePending(
    [{ approval_id: 'ap1', prompt: '要运行命令', tool_name: 'shell', arguments: '{"cmd":"ls"}', status: 'pending' }],
    [{ ID: 'q1', SessionID: 's1', Prompt: '你想用哪个分支？' }],
  )
  assert.equal(items.length, 2)
  assert.equal(items[0].kind, 'approval')
  assert.equal(items[0].toolName, 'shell')
  assert.equal(items[1].kind, 'question')
  assert.equal(items[1].sessionId, 's1')
  assert.equal(items[1].text, '你想用哪个分支？')
})

test('已有结论的审批不显示：避免出现一个点了没用的按钮', () => {
  const items = m.normalizePending(
    [
      { approval_id: 'a', status: 'approved' },
      { approval_id: 'b', status: 'rejected' },
      { approval_id: 'c', status: 'pending' },
      { approval_id: 'd' },
    ],
    [],
  )
  assert.deepEqual(items.map(i => i.id), ['c', 'd'])
})

test('缺 id 的条目被丢弃，空输入不抛错', () => {
  assert.deepEqual(m.normalizePending(null, undefined), [])
  assert.deepEqual(m.normalizePending([{ approval_id: '' }], [{ ID: '  ' }]), [])
})

test('审批文字：prompt 优先，没有就用 summary', () => {
  const [a] = m.normalizePending([{ approval_id: 'a', prompt: '', summary: '摘要' }], [])
  assert.equal(a.text, '摘要')
})

test('结论文字：空、仅审批、两类都有', () => {
  assert.equal(m.pendingHeadline([]), '没有在等你的东西。')
  const one = m.normalizePending([{ approval_id: 'a' }], [])
  assert.match(m.pendingHeadline(one), /^1 个审批在等你处理/)
  const both = m.normalizePending([{ approval_id: 'a' }], [{ ID: 'q' }, { ID: 'r' }])
  assert.match(m.pendingHeadline(both), /^1 个审批、2 个提问在等你处理/)
})

test('参数预览：折叠空白，过长截断', () => {
  assert.equal(m.previewArgs('a\n  b'), 'a b')
  assert.equal(m.previewArgs('x'.repeat(200), 10), 'x'.repeat(10) + '…')
  assert.equal(m.previewArgs(''), '')
})
