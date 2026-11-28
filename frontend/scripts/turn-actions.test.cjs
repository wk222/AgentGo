// 回合动作摘要的单测：计数、行数、失败调用不算、用时格式、拼行。
const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const Module = require('node:module')
const ts = require('typescript')

const file = path.resolve(__dirname, '../src/features/chat/turnActions.ts')
const out = ts.transpileModule(fs.readFileSync(file, 'utf8'), {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 },
}).outputText
const mod = new Module(file)
mod._compile(out, file)
const m = mod.exports

test('按工具名分类：命令 / 编辑 / 读 / 其它', () => {
  const a = m.countTurnActions([
    { toolName: 'execute_bash', arguments: '{"command":"go test ./..."}' },
    { toolName: 'view', arguments: '{"file_path":"a.go"}' },
    { toolName: 'edit', arguments: '{"file_path":"a.go","old_string":"x","new_string":"y"}' },
    { toolName: 'computer_use' },
  ])
  assert.equal(a.commands, 1)
  assert.equal(a.reads, 1)
  assert.equal(a.edits, 1)
  assert.equal(a.other, 1)
  assert.equal(a.total, 4)
})

test('失败的调用不算做了事：用户在屏幕上看到的是一个没发生的动作', () => {
  const a = m.countTurnActions([
    { toolName: 'execute_bash', status: 'error' },
    { toolName: 'edit', status: 'failed' },
    { toolName: 'write', status: 'denied' },
    { toolName: 'view', status: 'ok' },
  ])
  assert.equal(a.total, 1)
  assert.equal(a.reads, 1)
  assert.equal(a.commands, 0)
  assert.equal(a.edits, 0)
})

test('编辑行数：单次编辑数 old/new 的行数', () => {
  const d = m.editLineCount('{"old_string":"a\\nb","new_string":"a\\nb\\nc"}')
  assert.deepEqual(d, { added: 3, removed: 2 })
})

test('编辑行数：multiedit 把每段编辑都算上', () => {
  const args = JSON.stringify({
    edits: [
      { old_string: 'a', new_string: 'a\nb' },
      { old_string: 'x\ny', new_string: 'x' },
    ],
  })
  assert.deepEqual(m.editLineCount(args), { added: 3, removed: 3 })
})

test('编辑行数：参数不是 JSON 时给 0，不抛错', () => {
  assert.deepEqual(m.editLineCount('not json'), { added: 0, removed: 0 })
  assert.deepEqual(m.editLineCount(''), { added: 0, removed: 0 })
  assert.deepEqual(m.editLineCount(undefined), { added: 0, removed: 0 })
})

test('新建文件只认工具明确说的 created，覆盖已有文件不算', () => {
  const a = m.countTurnActions([
    { toolName: 'write', arguments: '{"file_path":"new.go","content":"x"} created' },
    { toolName: 'write', arguments: '{"file_path":"old.go","content":"x"}' },
  ])
  assert.equal(a.filesCreated, 1)
  assert.equal(a.edits, 2)
})

test('摘要只列有的部分；什么都没做时是空串', () => {
  assert.equal(m.summarizeActions(m.EMPTY_ACTIONS), '')
  assert.equal(
    m.summarizeActions({ ...m.EMPTY_ACTIONS, commands: 2, edits: 1, added: 32, removed: 4 }),
    '跑了 2 条命令，改了 1 处 +32 −4',
  )
  assert.equal(m.summarizeActions({ ...m.EMPTY_ACTIONS, reads: 3 }), '读了 3 次')
})

test('用时：秒 / 分秒 / 整分 / 无数据', () => {
  assert.equal(m.formatElapsed(0), '')
  assert.equal(m.formatElapsed(undefined), '')
  assert.equal(m.formatElapsed(NaN), '')
  assert.equal(m.formatElapsed(43_000), '43 秒')
  assert.equal(m.formatElapsed(59_400), '59 秒')
  assert.equal(m.formatElapsed(60_000), '1 分')
  assert.equal(m.formatElapsed(83_000), '1 分 23 秒')
  assert.equal(m.formatElapsed(372_000), '6 分 12 秒')
})

test('拼行：动作与用时都在、只有动作、只有用时、都空', () => {
  const a = { ...m.EMPTY_ACTIONS, commands: 1, edits: 1, added: 5, removed: 1 }
  assert.equal(m.turnFooterLine(a, 43_000), '跑了 1 条命令，改了 1 处 +5 −1 · 用时 43 秒')
  assert.equal(m.turnFooterLine(a), '跑了 1 条命令，改了 1 处 +5 −1')
  assert.equal(m.turnFooterLine(m.EMPTY_ACTIONS, 43_000), '用时 43 秒')
  assert.equal(m.turnFooterLine(m.EMPTY_ACTIONS), '')
})
