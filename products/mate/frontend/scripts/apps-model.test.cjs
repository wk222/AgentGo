const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const {
  APP_IDEAS,
  normalizeApps,
  appKindLabel,
  filterApps,
  countAppTabs,
} = loadTs('src/models/appsModel.ts')

test('normalizeApps orders enabled UI apps first and labels kinds cleanly', () => {
  const list = normalizeApps([
    null,
    { name: '' },
    { name: 'disabled-app', kind: 'ui', enabled: false },
    { name: 'cli-tool', description: '文本处理', kind: 'tool', enabled: true },
    { name: 'weekly-board', display_name: '周报看板', description: '整理周报', kind: 'ui', enabled: true, actions: [1, 2] },
    { name: 'wf-runner', displayName: '流程助手', kind: 'workflow', enabled: true },
  ])
  assert.equal(list.length, 4)
  assert.equal(list[0].name, 'weekly-board')
  assert.equal(list[0].hasUI, true)
  assert.equal(list[0].actionCount, 2)
  assert.equal(list[3].name, 'disabled-app')

  assert.equal(appKindLabel(list[0]), '交互应用')
  assert.equal(appKindLabel(list.find(x => x.name === 'wf-runner')), '流程应用')
  assert.equal(appKindLabel(list.find(x => x.name === 'cli-tool')), '工具应用')
  assert.ok(APP_IDEAS.length >= 3)
})

test('filterApps and countAppTabs support all, ui, pinned and search query', () => {
  const list = normalizeApps([
    { name: 'ui-1', display_name: '预算驾驶舱', kind: 'ui', enabled: true },
    { name: 'ui-2', display_name: '会议助手', kind: 'ui', enabled: true },
    { name: 'tool-1', display_name: '日期转换器', kind: 'tool', enabled: true },
  ])
  const pinned = ['ui-2']

  assert.deepEqual(countAppTabs(list, pinned), { all: 3, ui: 2, pinned: 1 })
  assert.deepEqual(filterApps(list, 'ui', pinned, '').map(x => x.name), ['会议助手', '预算驾驶舱'].map(dn => list.find(x => x.displayName === dn).name))
  assert.deepEqual(filterApps(list, 'pinned', pinned, '').map(x => x.name), ['ui-2'])
  assert.deepEqual(filterApps(list, 'all', pinned, '预算').map(x => x.name), ['ui-1'])
})
