const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const { buildCommandItems, filterCommandItems } = loadTs('src/models/commandPaletteModel.ts')

test('buildCommandItems aggregates all capability families uniformly', () => {
  const items = buildCommandItems(
    {
      experts: [{ id: 'release-manager', name: 'Git 发版经理', summary: '生成发版说明', category: 'automation', source: 'extension' }],
      workflows: [{ id: 'wf-1', name: '发版流', description: '自动归纳提交', node_count: 4 }],
      apps: [{ id: 'app-1', name: '看板微应用', description: 'KPI 汇总', kind: 'ui', enabled: true }],
      extension_packs: [{ id: 'security-guard', name: '安全守卫', enabled: true, dir: '/x', counts: {} }],
      skills: [{ id: 'skill:release-notes', name: 'release-notes', description: '写发版日志', scope: 'extension' }],
    },
    [{ id: 's1', title: '上周周报整理' }],
    [{ id: 'new', title: '新建任务', subtitle: '开始一个全新任务', icon: 'SquarePen' }],
  )

  const groups = new Set(items.map(i => i.group))
  assert.deepEqual(
    [...groups].sort(),
    ['action', 'app', 'expert', 'extension', 'skill', 'task', 'workflow'],
  )
  assert.equal(items.find(i => i.group === 'expert').badge, '扩展')
})

test('filterCommandItems ranks title prefix matches above keyword matches and supports group filter', () => {
  const items = buildCommandItems(
    {
      experts: [
        { id: 'a', name: '数据分析师', summary: '统计与报表', category: 'office', source: 'official' },
        { id: 'b', name: '财务建模师', summary: '支持敏感性分析与数据测算', category: 'office', source: 'official' },
      ],
      workflows: [{ id: 'wf-1', name: '数据自动汇总', description: '每日汇总', node_count: 3 }],
    },
    [],
    [],
  )

  const allMatches = filterCommandItems(items, '数据')
  assert.equal(allMatches.length, 3)
  assert.equal(allMatches[0].id, 'exp:a')
  assert.equal(allMatches[1].id, 'wf:wf-1')

  const wfOnly = filterCommandItems(items, '数据', 'workflow')
  assert.deepEqual(wfOnly.map(x => x.id), ['wf:wf-1'])
})
