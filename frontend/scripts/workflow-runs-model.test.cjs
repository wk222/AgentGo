// 工作流运行历史模型单测：状态、疑似中断、时长、排序、步骤排序、结论。
const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const Module = require('node:module')
const ts = require('typescript')

const file = path.resolve(__dirname, '../src/features/tasks/workflowRunsModel.ts')
const out = ts.transpileModule(fs.readFileSync(file, 'utf8'), {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 },
}).outputText
const mod = new Module(file)
mod._compile(out, file)
const m = mod.exports

const NOW = 1_800_000_000
const run = (over = {}) => ({ id: 'r', workflow_id: 'w', status: 'completed', created_at: NOW - 100, updated_at: NOW - 90, ...over })

test('状态文字与色调', () => {
  assert.equal(m.statusLabel(run({ status: 'completed' }), NOW), '已完成')
  assert.equal(m.statusTone(run({ status: 'completed' }), NOW), 'ok')
  assert.equal(m.statusLabel(run({ status: 'failed' }), NOW), '失败')
  assert.equal(m.statusTone(run({ status: 'failed' }), NOW), 'bad')
  assert.equal(m.statusLabel(run({ status: 'paused' }), NOW), '暂停中')
  assert.equal(m.statusLabel(run({ status: 'running', updated_at: NOW - 5 }), NOW), '运行中')
  assert.equal(m.statusTone(run({ status: 'running', updated_at: NOW - 5 }), NOW), 'live')
})

test('running 很久没更新 = 疑似中断，而不是继续显示"运行中"', () => {
  const old = run({ status: 'running', updated_at: NOW - 31 * 60 })
  assert.equal(m.statusLabel(old, NOW), '疑似中断')
  assert.equal(m.statusTone(old, NOW), 'warn')
  const edge = run({ status: 'running', updated_at: NOW - 29 * 60 })
  assert.equal(m.statusLabel(edge, NOW), '运行中')
  // 已完成的旧记录不受影响
  assert.equal(m.isStaleRunning(run({ status: 'completed', updated_at: 1 }), NOW), false)
})

test('时长：只给已结束的运行', () => {
  assert.equal(m.durationLabel(run({ created_at: 100, updated_at: 100 })), '不到 1 秒')
  assert.equal(m.durationLabel(run({ created_at: 100, updated_at: 145 })), '45 秒')
  assert.equal(m.durationLabel(run({ created_at: 100, updated_at: 100 + 125 })), '2 分 5 秒')
  assert.equal(m.durationLabel(run({ created_at: 0, updated_at: 100 + 3 * 3600 + 120 })), '')
  assert.equal(m.durationLabel(run({ status: 'running' })), '')
  assert.equal(m.durationLabel(run({ status: 'paused' })), '')
})

test('运行排序：新的在前，缺 id 的丢弃，空输入不抛错', () => {
  const rows = [run({ id: 'a', created_at: 1 }), run({ id: 'b', created_at: 3 }), run({ id: '', created_at: 9 }), run({ id: 'c', created_at: 2 })]
  assert.deepEqual(m.sortRuns(rows).map(r => r.id), ['b', 'c', 'a'])
  assert.deepEqual(m.sortRuns(null), [])
})

test('步骤排序：失败的排最前，其余保持执行顺序', () => {
  const steps = [
    { id: '1', status: 'completed' }, { id: '2', status: 'failed' }, { id: '3', status: 'completed' }, { id: '4', status: 'failed' },
  ]
  assert.deepEqual(m.orderSteps(steps).map(s => s.id), ['2', '4', '1', '3'])
  assert.deepEqual(m.orderSteps(undefined), [])
})

test('工作流名：有名字用名字，找不到就退回 id', () => {
  const defs = [{ id: 'w1', name: '日报' }, { id: 'w2', name: '  ' }]
  assert.equal(m.workflowName('w1', defs), '日报')
  assert.equal(m.workflowName('w2', defs), 'w2')
  assert.equal(m.workflowName('zzz', defs), 'zzz')
  assert.equal(m.workflowName('', null), '（未知工作流）')
})

test('折成一行：折叠换行与空白，过长截断', () => {
  assert.equal(m.oneLine('a\n\n  b'), 'a b')
  assert.equal(m.oneLine('x'.repeat(100), 10), 'x'.repeat(10) + '…')
  assert.equal(m.oneLine(undefined), '')
})

test('结论文字：空 / 有失败 / 有暂停 / 有疑似中断', () => {
  assert.equal(m.runsHeadline([], NOW), '还没有工作流运行记录。')
  const rows = [
    run({ id: '1', status: 'failed' }), run({ id: '2', status: 'paused' }),
    run({ id: '3', status: 'running', updated_at: NOW - 3600 }), run({ id: '4' }),
  ]
  assert.equal(m.runsHeadline(rows, NOW), '最近 4 次运行，1 次失败，1 次停在暂停，1 次疑似中断（超过 30 分钟没有更新）。')
  assert.equal(m.runsHeadline([run()], NOW), '最近 1 次运行。')
})

test('检查点 id 按后端公式算：wf:<workflowID>:<runID>', () => {
  assert.equal(m.checkpointIDFor({ workflow_id: 'w', id: 'w:123' }), 'wf:w:w:123')
})

test('谱系：形状不对的丢掉，按代排序，parent 缺省为 0', () => {
  const rows = m.normalizeLineage([
    { generation: 2, checkpoint_id: 'c2', interrupt_id: 'i2', kind: 'wait_signal', parent: 1, created_at: 20 },
    { generation: 1, checkpoint_id: 'c1', interrupt_id: 'i1', kind: 'ask_user', created_at: 10 },
    { generation: 0 },
    null,
    'x',
  ])
  assert.deepEqual(rows.map(r => r.generation), [1, 2])
  assert.equal(rows[0].parent, 0)
  assert.equal(rows[1].parent, 1)
  assert.deepEqual(m.normalizeLineage(undefined), [])
  assert.deepEqual(m.normalizeLineage('nope'), [])
})

test('只有 ask_user 能从这里继续：空回答和别的类型都不给按钮', () => {
  assert.equal(m.resumePayloadFor('ask_user', ' Alice '), '{"payload":"Alice"}')
  assert.equal(m.resumePayloadFor('ask_user', '   '), null)
  assert.equal(m.resumePayloadFor('tool_approval', 'yes'), null)
  assert.equal(m.resumePayloadFor('wait_signal', 'go'), null)
  assert.equal(m.lineageKindLabel('ask_user'), '等待回答')
  assert.equal(m.lineageKindLabel('tool_approval'), '等待审批')
  assert.equal(m.lineageKindLabel(''), '暂停')
})

test('节点进度事件：没有 node_id 的丢掉，其余原样', () => {
  assert.deepEqual(m.normalizeNodeEvent({ run_id: 'r', node_id: 'n', kind: 'item', text: 'item 1 of 3 finished' }), {
    run_id: 'r', node_id: 'n', kind: 'item', text: 'item 1 of 3 finished',
  })
  assert.equal(m.normalizeNodeEvent({ run_id: 'r', kind: 'item' }), null)
  assert.equal(m.normalizeNodeEvent(null), null)
  assert.equal(m.normalizeNodeEvent('x'), null)
})
