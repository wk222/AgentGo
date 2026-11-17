const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const { arrangeTasks, readMeta, withPin, withArchive, withoutTask, emptyMeta } = loadTs('src/models/taskList.ts')

const NOW = new Date(2026, 10, 18, 15, 0, 0).getTime()
const at = (day, hour = 10) => new Date(2026, 10, day, hour, 0, 0).toISOString()
const task = (id, updated) => ({ id, title: id, updated_at: updated })
const idOf = s => s.id
const ids = list => list.map(idOf)

const sessions = [task('a', at(18, 9)), task('b', at(18, 11)), task('c', at(17)), task('d', at(10)), task('e', at(1))]

test('with no notes the list is the plain recency grouping', () => {
  const l = arrangeTasks(sessions, emptyMeta(), idOf, NOW)
  assert.deepEqual(ids(l.pinned), [])
  assert.deepEqual(l.groups.map(g => [g.key, ids(g.items)]), [['today', ['b', 'a']], ['yesterday', ['c']], ['earlier', ['d', 'e']]])
  assert.deepEqual(l.archived, [])
})

test('pinned tasks come first in the order they were pinned and are not listed again below', () => {
  const l = arrangeTasks(sessions, { pinned: ['e', 'a'], archived: [] }, idOf, NOW)
  assert.deepEqual(ids(l.pinned), ['e', 'a'])
  assert.deepEqual(l.groups.map(g => [g.key, ids(g.items)]), [['today', ['b']], ['yesterday', ['c']], ['earlier', ['d']]])
})

test('archived tasks leave the list for the fold, newest first, and lose their pin', () => {
  const l = arrangeTasks(sessions, { pinned: ['a'], archived: ['e', 'a', 'c'] }, idOf, NOW)
  assert.deepEqual(ids(l.pinned), [])
  assert.deepEqual(ids(l.archived), ['a', 'c', 'e'])
  assert.deepEqual(l.groups.map(g => [g.key, ids(g.items)]), [['today', ['b']], ['earlier', ['d']]])
})

test('notes about tasks that no longer exist, and repeated ids, change nothing', () => {
  const l = arrangeTasks(sessions, { pinned: ['gone', 'b', 'b'], archived: ['also-gone'] }, idOf, NOW)
  assert.deepEqual(ids(l.pinned), ['b'])
  assert.deepEqual(l.archived, [])
  assert.equal(l.groups.reduce((n, g) => n + g.items.length, 0), 4)
})

test('tasks without a time still list, after the dated ones, and can be pinned', () => {
  const odd = [...sessions, { id: 'z', title: 'z' }]
  const l = arrangeTasks(odd, { pinned: ['z'], archived: [] }, idOf, NOW)
  assert.deepEqual(ids(l.pinned), ['z'])
  assert.equal(l.groups[l.groups.length - 1].key, 'earlier')
})

test('pinning puts a task at the top of the pins; unpinning, putting away and bringing back are each one step', () => {
  let m = emptyMeta()
  m = withPin(m, 'a', true)
  m = withPin(m, 'b', true)
  assert.deepEqual(m.pinned, ['b', 'a'])
  // Pinning again moves it to the top rather than duplicating it.
  m = withPin(m, 'a', true)
  assert.deepEqual(m.pinned, ['a', 'b'])
  m = withPin(m, 'a', false)
  assert.deepEqual(m.pinned, ['b'])
  // Put away: off the pins, onto the fold.
  m = withArchive(m, 'b', true)
  assert.deepEqual(m, { pinned: [], archived: ['b'] })
  m = withArchive(m, 'c', true)
  assert.deepEqual(m.archived, ['c', 'b'])
  m = withArchive(m, 'b', false)
  assert.deepEqual(m, { pinned: [], archived: ['c'] })
  // Pinning a task that was put away brings it back.
  m = withPin(m, 'c', true)
  assert.deepEqual(m, { pinned: ['c'], archived: [] })
  // Deleted: gone from both.
  m = withArchive(withPin(m, 'x', true), 'y', true)
  assert.deepEqual(withoutTask(withoutTask(m, 'x'), 'y'), { pinned: ['c'], archived: [] })
})

test('the helpers return new notes and leave the old ones as they were', () => {
  const m = { pinned: ['a'], archived: ['b'] }
  withPin(m, 'c', true)
  withArchive(m, 'a', true)
  withoutTask(m, 'a')
  assert.deepEqual(m, { pinned: ['a'], archived: ['b'] })
})

test('saved notes are read tolerantly', () => {
  assert.deepEqual(readMeta(null), emptyMeta())
  assert.deepEqual(readMeta('nonsense'), emptyMeta())
  assert.deepEqual(readMeta({ pinned: 'a', archived: 7 }), emptyMeta())
  assert.deepEqual(readMeta({ pinned: ['a', 3, '', 'a', 'b'], archived: ['c', null, 'c'] }), { pinned: ['a', 'b'], archived: ['c'] })
  // Both at once: put away wins.
  assert.deepEqual(readMeta({ pinned: ['a', 'b'], archived: ['a'] }), { pinned: ['b'], archived: ['a'] })
})
