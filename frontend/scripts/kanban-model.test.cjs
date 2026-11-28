// 任务看板模型单测：三列分组、状态归并、计数、能否移动、标题校验。
const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const Module = require('node:module')
const ts = require('typescript')

const file = path.resolve(__dirname, '../src/features/tasks/kanbanModel.ts')
const out = ts.transpileModule(fs.readFileSync(file, 'utf8'), {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 },
}).outputText
const mod = new Module(file)
mod._compile(out, file)
const m = mod.exports

const task = (id, title, status, sort = 0) => ({ id, title, status, sort })

test('状态归并：未知/空都算 todo，不让脏数据丢列', () => {
  assert.equal(m.normalizeStatus('doing'), 'doing')
  assert.equal(m.normalizeStatus('DONE'), 'done')
  assert.equal(m.normalizeStatus('  todo '), 'todo')
  assert.equal(m.normalizeStatus(''), 'todo')
  assert.equal(m.normalizeStatus('nonsense'), 'todo')
  assert.equal(m.normalizeStatus(undefined), 'todo')
})

test('分组：三列顺序固定，列内按 sort 再按标题', () => {
  const groups = m.groupByColumn([
    task('3', 'c', 'done'),
    task('1', 'b', 'todo', 2),
    task('2', 'a', 'todo', 1),
    task('4', 'd', 'doing'),
    task('5', 'weird', 'unknown-status'),
  ])
  assert.deepEqual(groups.map(g => g.id), ['todo', 'doing', 'done'])
  assert.deepEqual(groups.map(g => g.label), ['待办', '进行中', '已完成'])
  // 'weird' 的 sort 是 0（默认），排在 sort=1、2 之前；同一 sort 才按标题。
  assert.deepEqual(groups[0].tasks.map(t => t.title), ['weird', 'a', 'b'])
  assert.deepEqual(groups[1].tasks.map(t => t.title), ['d'])
  assert.deepEqual(groups[2].tasks.map(t => t.title), ['c'])
  assert.deepEqual(m.groupByColumn(null).map(g => g.tasks.length), [0, 0, 0])
})

test('分组不改原数组', () => {
  const list = [task('2', 'b', 'todo', 2), task('1', 'a', 'todo', 1)]
  m.groupByColumn(list)
  assert.deepEqual(list.map(t => t.id), ['2', '1'])
})

test('计数', () => {
  const c = m.counts([task('1', 'a', 'todo'), task('2', 'b', 'doing'), task('3', 'c', 'done'), task('4', 'd', 'done')])
  assert.deepEqual(c, { total: 4, todo: 1, doing: 1, done: 2 })
  assert.deepEqual(m.counts(null), { total: 0, todo: 0, doing: 0, done: 0 })
})

test('能否移动：同列不动，未知列不动，别列可以', () => {
  const t = task('1', 'a', 'todo')
  assert.equal(m.canMove(t, 'todo'), false, '同列不该产生无意义的写库')
  assert.equal(m.canMove(t, 'doing'), true)
  assert.equal(m.canMove(t, 'done'), true)
  assert.equal(m.canMove(t, 'nonsense'), false, '未知列归到 todo，与当前相同')
  assert.equal(m.canMove(null, 'done'), false)
})

test('新任务标题校验', () => {
  assert.equal(m.newTaskProblem(''), '标题不能为空')
  assert.equal(m.newTaskProblem('   '), '标题不能为空')
  assert.equal(m.newTaskProblem('a'.repeat(201)), '标题太长了（超过 200 字）')
  assert.equal(m.newTaskProblem('a'.repeat(200)), '')
  assert.equal(m.newTaskProblem('写文档'), '')
})

test('结论文字：空板 / 全完成 / 混合', () => {
  assert.match(m.boardHeadline([]), /还没有任务/)
  assert.match(m.boardHeadline(null), /还没有任务/)
  assert.match(m.boardHeadline([task('1', 'a', 'done')]), /全部完成/)
  const mixed = m.boardHeadline([task('1', 'a', 'todo'), task('2', 'b', 'doing'), task('3', 'c', 'done')])
  assert.match(mixed, /3 个任务/)
  assert.match(mixed, /1 个待办/)
  assert.match(mixed, /1 个进行中/)
})

test('板子选择器文字', () => {
  assert.equal(m.boardLabel({ id: 'default', title: '默认', tasks: 3 }), '默认（3）')
  assert.equal(m.boardLabel({ id: 'default', title: '默认', tasks: 0 }), '默认')
  assert.equal(m.boardLabel({ id: 'x', title: '' }), 'x')
  assert.equal(m.boardLabel(null), '')
})
