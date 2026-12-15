const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const {
  sourceLabel,
  stageLabel,
  propCategoryLabel,
  verdictLabel,
  bindingMeta,
  isHabitPromoteItem,
  isAutonomousItem,
  isHandledItem,
  isExpiredItem,
  filterProactiveItems,
  countProactiveTabs,
  formatRelTime,
  parsePrivacyList,
  formatPrivacyList,
  currentPreset,
  formatClockTime,
  proactiveStatus,
} = loadTs('src/models/proactiveModel.ts')

const item = (over = {}) => ({
  id: 'id-1',
  at: 1000,
  stage: 'inbox',
  task: '整理文件',
  can: 0.9,
  want: 0.8,
  utility: 120,
  verdict: 'none',
  ...over,
})

test('human labels fall back safely for unknown values', () => {
  assert.equal(sourceLabel('open_loop'), '未完待办')
  assert.equal(sourceLabel('state'), '状态感知')
  assert.equal(sourceLabel('unknown'), '主动提醒')
  assert.equal(stageLabel('prepare'), '已做好草稿')
  assert.equal(stageLabel('unknown'), '')
  assert.equal(propCategoryLabel('goal'), '目标')
  assert.equal(propCategoryLabel('other'), '其他')
  assert.equal(verdictLabel('accepted'), '已采纳')
})

test('filters and counts separate pending, autonomous and handled items cleanly', () => {
  const list = [
    item({ id: 'p1', source: 'state', verdict: 'none' }),
    item({ id: 'p2', source: 'open_loop', verdict: '' }),
    item({ id: 'a1', category: 'autonomous_done', verdict: 'none' }),
    item({ id: 'a2', payload: { autonomous: 'true' }, verdict: 'pending' }),
    item({ id: 'h1', verdict: 'accepted' }),
    item({ id: 'h2', category: 'autonomous_done', verdict: 'rejected' }),
  ]

  assert.equal(isAutonomousItem(list[2]), true)
  assert.equal(isAutonomousItem(list[3]), true)
  assert.equal(isHandledItem(list[0]), false)
  assert.equal(isHandledItem(list[3]), false)
  assert.equal(isHandledItem(list[4]), true)

  assert.deepEqual(countProactiveTabs(list), { pending: 2, autonomous: 2, handled: 2 })
  assert.deepEqual(filterProactiveItems(list, 'pending').map(x => x.id), ['p1', 'p2'])
  assert.deepEqual(filterProactiveItems(list, 'autonomous').map(x => x.id), ['a1', 'a2'])
  assert.deepEqual(filterProactiveItems(list, 'handled').map(x => x.id), ['h1', 'h2'])
})

test('expiry detection and relative time formatting handle edge values', () => {
  assert.equal(isExpiredItem(item(), 2000), false)
  assert.equal(isExpiredItem(item({ payload: { expires_at: '1500' } }), 1400), false)
  assert.equal(isExpiredItem(item({ payload: { expires_at: '1500' } }), 1600), true)

  assert.equal(formatRelTime(0, 1000), '')
  assert.equal(formatRelTime(970, 1000), '刚刚')
  assert.equal(formatRelTime(700, 1000), '5 分钟前')
  assert.equal(formatRelTime(1000, 8200), '2 小时前')
  assert.equal(formatRelTime(1000, 200000), '2 天前')
})

test('privacy list parsing splits English/Chinese commas and deduplicates', () => {
  assert.deepEqual(
    parsePrivacyList('1password, 密码， 无痕\n1password, , 网银'),
    ['1password', '密码', '无痕', '网银'],
  )
  assert.equal(formatPrivacyList(['1password', '', '网银']), '1password, 网银')
  assert.equal(formatPrivacyList(undefined), '')
})

test('preset detection and status labels reflect off, timed snooze, expired snooze, manual pause and active', () => {
  assert.equal(currentPreset({ maxStage: 'inbox', prepareEnabled: false, autonomousEnabled: false }), 'observe')
  assert.equal(currentPreset({ maxStage: 'prepare', prepareEnabled: true, autonomousEnabled: false }), 'prepare')
  assert.equal(currentPreset({ maxStage: 'prepare', prepareEnabled: true, autonomousEnabled: true }), 'autonomous')

  assert.equal(proactiveStatus({ enabled: false }, 1000).kind, 'off')
  assert.equal(proactiveStatus({ enabled: true, paused: true, pausedUntil: 0 }, 1000).label, '已手动暂停')

  const snoozeTarget = 1000 + 3600
  const timed = proactiveStatus({ enabled: true, paused: true, pausedUntil: snoozeTarget }, 1000)
  assert.equal(timed.kind, 'paused')
  assert.ok(timed.detail.includes(formatClockTime(snoozeTarget)))

  // Expired snooze automatically resolves back to active even if paused flag lingered.
  const expired = proactiveStatus({ enabled: true, paused: true, pausedUntil: 900 }, 1000)
  assert.equal(expired.kind, 'active')
})

test('sourceLabel and bindingMeta cover P0/P1/P2 sources and executable bindings', () => {
  assert.equal(sourceLabel('im'), '聊天消息')
  assert.equal(sourceLabel('terminal'), '终端监控')
  assert.equal(sourceLabel('workflow'), '工作流')
  assert.equal(sourceLabel('habit'), '习惯沉淀')
  assert.equal(sourceLabel('durable'), '长程任务')
  assert.equal(sourceLabel('brief'), '每日简报')

  assert.deepEqual(
    bindingMeta(item({ payload: { action_binding: 'run_workflow', action_target: 'wf-1' } })),
    { action: 'run_workflow', label: '运行工作流', target: 'wf-1' },
  )
  assert.deepEqual(
    bindingMeta(item({ payload: { action_binding: 'spawn_expert', action_target: 'code-reviewer' } })),
    { action: 'spawn_expert', label: '启动专家处理', target: 'code-reviewer' },
  )
  assert.deepEqual(
    bindingMeta(item({ payload: { action_binding: 'open_app', action_target: 'daily-brief' } })),
    { action: 'open_app', label: '打开微应用', target: 'daily-brief' },
  )
  assert.deepEqual(
    bindingMeta(item({ category: 'habit_promote', payload: { action_binding: 'habit_promote', action_target: 'weekly' } })),
    { action: 'promote_workflow', label: '一键固化为工作流', target: 'weekly' },
  )
  assert.deepEqual(
    bindingMeta(item({ payload: { action_binding: 'start_durable_task' } })),
    { action: 'start_durable_task', label: '启动长程执行', target: 'durable' },
  )
  assert.equal(isHabitPromoteItem(item({ category: 'habit_promote' })), true)
  assert.equal(isHabitPromoteItem(item({ payload: { action_binding: 'habit_promote' } })), true)
  assert.equal(isHabitPromoteItem(item({ category: 'state_task' })), false)
  assert.equal(bindingMeta(item({ payload: { action_binding: 'run_workflow' } })), null)
})
