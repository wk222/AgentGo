const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const { groupSessions, filterSessions, sessionTime, whenLabel } = loadTs('src/models/sessionGroups.ts')

// A fixed "now" in local time, so the day boundaries do not depend on when the test runs.
const NOW = new Date(2026, 10, 17, 15, 30, 0).getTime() // 2026-11-17 15:30 local
const at = (y, mo, d, h = 12) => new Date(y, mo - 1, d, h, 0, 0).toISOString()

test('sessions are grouped by day, newest first inside each group', () => {
  const sessions = [
    { id: 'old', updated_at: at(2026, 9, 1) },
    { id: 'today-early', updated_at: at(2026, 11, 17, 8) },
    { id: 'yesterday', updated_at: at(2026, 11, 16, 23) },
    { id: 'today-late', updated_at: at(2026, 11, 17, 14) },
    { id: 'three-days', updated_at: at(2026, 11, 14) },
  ]
  const groups = groupSessions(sessions, NOW)
  assert.deepEqual(groups.map(g => [g.key, g.label, g.items.map(s => s.id)]), [
    ['today', '今天', ['today-late', 'today-early']],
    ['yesterday', '昨天', ['yesterday']],
    ['week', '近 7 天', ['three-days']],
    ['earlier', '更早', ['old']],
  ])
})

test('empty groups are left out', () => {
  const groups = groupSessions([{ id: 'a', updated_at: at(2026, 11, 17, 9) }], NOW)
  assert.deepEqual(groups.map(g => g.key), ['today'])
  assert.deepEqual(groupSessions([], NOW), [])
})

test('midnight is the boundary between today and yesterday', () => {
  const justAfter = new Date(2026, 10, 17, 0, 0, 1).toISOString()
  const justBefore = new Date(2026, 10, 16, 23, 59, 59).toISOString()
  const groups = groupSessions([{ id: 'a', updated_at: justAfter }, { id: 'b', updated_at: justBefore }], NOW)
  assert.deepEqual(groups.map(g => [g.key, g.items[0].id]), [['today', 'a'], ['yesterday', 'b']])
})

test('the 7-day window ends six days before today', () => {
  const sixBack = groupSessions([{ id: 'a', updated_at: at(2026, 11, 11, 1) }], NOW)
  const sevenBack = groupSessions([{ id: 'b', updated_at: at(2026, 11, 10, 23) }], NOW)
  assert.equal(sixBack[0].key, 'week')
  assert.equal(sevenBack[0].key, 'earlier')
})

test('sessions without a usable time sink to 更早 and keep their order', () => {
  const groups = groupSessions([{ id: 'x' }, { id: 'y', updated_at: 'garbage' }, { id: 'z', updated_at: at(2026, 11, 17, 9) }], NOW)
  assert.deepEqual(groups.map(g => [g.key, g.items.map(s => s.id)]), [['today', ['z']], ['earlier', ['x', 'y']]])
})

test('sessionTime reads ISO strings, seconds and milliseconds', () => {
  const iso = '2026-11-17T08:00:00Z'
  const ms = Date.parse(iso)
  assert.equal(sessionTime({ updated_at: iso }), ms)
  assert.equal(sessionTime({ updated: iso }), ms)
  assert.equal(sessionTime({ updated_at: ms / 1000 }), ms)
  assert.equal(sessionTime({ updated_at: String(ms / 1000) }), ms)
  assert.equal(sessionTime({ updated_at: ms }), ms)
  assert.equal(sessionTime({}), 0)
  assert.equal(sessionTime({ updated_at: '' }), 0)
  assert.equal(sessionTime({ updated_at: 'nope' }), 0)
})

test('updated_at wins over updated; the input array is not reordered', () => {
  const a = { id: 'a', updated: at(2026, 1, 1), updated_at: at(2026, 11, 17, 9) }
  const input = [{ id: 'b', updated_at: at(2026, 1, 1) }, a]
  const copy = [...input]
  const groups = groupSessions(input, NOW)
  assert.equal(groups[0].items[0].id, 'a')
  assert.deepEqual(input, copy)
})

test('a task row shows the time today, then 昨天, 月日, and the year only for other years', () => {
  const t = (y, mo, d, h = 9, mi = 5) => new Date(y, mo - 1, d, h, mi, 0).getTime()
  assert.equal(whenLabel(t(2026, 11, 17, 9, 5), NOW), '09:05')
  assert.equal(whenLabel(t(2026, 11, 17, 0, 0), NOW), '00:00')
  assert.equal(whenLabel(t(2026, 11, 16, 23, 59), NOW), '昨天')
  assert.equal(whenLabel(t(2026, 11, 10), NOW), '11月10日')
  assert.equal(whenLabel(t(2026, 1, 2), NOW), '1月2日')
  assert.equal(whenLabel(t(2025, 12, 31), NOW), '2025/12/31')
})

test('a task without a time shows no date', () => {
  assert.equal(whenLabel(0, NOW), '')
  assert.equal(whenLabel(-5, NOW), '')
  assert.equal(whenLabel(NaN, NOW), '')
})

test('search matches titles case-insensitively and ignores blanks', () => {
  const list = [{ t: '周报整理' }, { t: 'Q3 Budget' }, { t: '会议纪要' }]
  const titleOf = (s) => s.t
  assert.deepEqual(filterSessions(list, 'budget', titleOf).map(titleOf), ['Q3 Budget'])
  assert.deepEqual(filterSessions(list, '  纪要 ', titleOf).map(titleOf), ['会议纪要'])
  assert.equal(filterSessions(list, '   ', titleOf), list)
  assert.deepEqual(filterSessions(list, 'zzz', titleOf), [])
})
