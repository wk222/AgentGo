const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const { scopeLabel, normalizeMemoryRecords, filterMemories } = loadTs('src/models/memoryCenterModel.ts')

test('scopeLabel maps memory scopes to concise Chinese labels', () => {
  assert.equal(scopeLabel('user'), '个人偏好')
  assert.equal(scopeLabel('project'), '项目记忆')
  assert.equal(scopeLabel('workspace'), '项目记忆')
  assert.equal(scopeLabel('session'), '会话记忆')
})

test('normalizeMemoryRecords sorts newest first and drops invalid entries', () => {
  const list = normalizeMemoryRecords([
    null,
    { id: 'm1', scope: 'user', modality: 'fact', content: 'Prefer concise reports', created_at: 100, updated_at: 100 },
    { id: 'm2', scope: 'project', modality: 'insight', content: 'Uses Go 1.24', created_at: 120, updated_at: 200 },
  ])
  assert.deepEqual(list.map(x => x.id), ['m2', 'm1'])
})

test('filterMemories filters by scope and search query', () => {
  const list = normalizeMemoryRecords([
    { id: 'm1', scope: 'user', modality: 'fact', content: '喜欢表格汇报 Excel', created_at: 100, updated_at: 100 },
    { id: 'm2', scope: 'workspace', modality: 'fact', content: 'API 运行在 8080 端口', created_at: 120, updated_at: 200 },
  ])
  assert.deepEqual(filterMemories(list, 'project', '').map(x => x.id), ['m2'])
  assert.deepEqual(filterMemories(list, 'all', 'excel').map(x => x.id), ['m1'])
  assert.deepEqual(filterMemories(list, 'user', '8080'), [])
})
