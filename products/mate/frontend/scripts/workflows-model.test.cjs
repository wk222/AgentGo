const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const {
  WORKFLOW_STARTERS,
  normalizeWorkflows,
  filterWorkflows,
  workflowMetaText,
  latestRunByWorkflow,
  runTone,
  runStatusText,
} = loadTs('src/models/workflowsModel.ts')

test('normalizeWorkflows validates entries and summarizes steps cleanly', () => {
  const wfs = normalizeWorkflows([
    null,
    { id: '', name: 'skip' },
    { id: 'wf-1', name: '每日简报', description: '自动读日志并生成周报', nodes: [{}, {}], edges: [{}] },
    { id: 'wf-2', nodes: [] },
  ])
  assert.equal(wfs.length, 2)
  assert.equal(wfs[0].name, '每日简报')
  assert.equal(workflowMetaText(wfs[0]), '2 个步骤 · 1 条连线')
  assert.equal(wfs[1].name, 'wf-2')
  assert.equal(workflowMetaText(wfs[1]), '空白流程')

  assert.equal(filterWorkflows(wfs, '简报').map(w => w.id).join(','), 'wf-1')
  assert.equal(filterWorkflows(wfs, '').length, 2)
  assert.ok(WORKFLOW_STARTERS.length >= 3)
})

test('latestRunByWorkflow keeps newest run per workflow and maps status tones cleanly', () => {
  const map = latestRunByWorkflow([
    { id: 'r1', workflow_id: 'wf-1', status: 'failed', created_at: 100, updated_at: 120 },
    { id: 'r2', workflow_id: 'wf-1', status: 'completed', created_at: 200, updated_at: 220 },
    { id: 'r3', workflow_id: 'wf-2', status: 'running', created_at: 150, updated_at: 160 },
  ])
  assert.equal(map['wf-1'].id, 'r2')
  assert.equal(map['wf-2'].id, 'r3')

  assert.equal(runTone('completed', 220, 300), 'ok')
  assert.equal(runStatusText('completed', 220, 300), '已完成')
  assert.equal(runTone('failed', 220, 300), 'bad')
  assert.equal(runTone('running', 290, 300), 'live')
  // Stale running > 30 minutes ago resolves to warn / 疑似中断.
  assert.equal(runTone('running', 100, 3000), 'warn')
  assert.equal(runStatusText('running', 100, 3000), '疑似中断')
  assert.equal(runTone('', 0, 300), 'idle')
  assert.equal(runStatusText('', 0, 300), '尚未运行')
})
