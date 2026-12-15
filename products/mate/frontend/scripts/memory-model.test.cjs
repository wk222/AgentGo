const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const m = loadTs('src/models/memoryModel.ts')

const NOW = new Date(2026, 10, 28, 15, 30, 0) // 2026-11-28 15:30 local
const at = (y, mo, d, h = 9, mi = 0) => Math.floor(new Date(y, mo - 1, d, h, mi, 0).getTime() / 1000)

const raw = (extra = {}) => ({
  id: 'm1', content: '周报每周五下午发给王经理', modality: 'fact', scope: 'global', importance: 0.8, recall_count: 2,
  created_at: at(2026, 11, 20), updated_at: at(2026, 11, 27, 14, 5), status: 'active', metadata: {}, ...extra,
})

test('rows are made safe: junk, empty text and non-active records are dropped, newest first', () => {
  const rows = m.normalizeRows([
    raw({ id: 'old', updated_at: at(2026, 11, 1) }),
    null, 'x', 7,
    raw({ id: 'noid', ...{ id: '' } }),
    raw({ id: 'blank', content: '   ' }),
    raw({ id: 'gone', status: 'forgotten' }),
    raw({ id: 'new', updated_at: at(2026, 11, 27) }),
  ])
  assert.deepEqual(rows.map(r => r.id), ['new', 'old'])
  assert.deepEqual(m.normalizeRows(null), [])
  assert.deepEqual(m.normalizeRows({}), [])
})

test('numbers that arrive as junk become 0; a missing update time falls back to the creation time', () => {
  const [r] = m.normalizeRows([raw({ importance: 'abc', recall_count: -3, updated_at: 0 })])
  assert.equal(r.importance, 0)
  assert.equal(r.recallCount, 0)
  assert.equal(r.updatedAt, r.createdAt)
})

test('the engine\'s own "unverified" mark on an assistant report is carried through', () => {
  const [a] = m.normalizeRows([raw({ modality: 'episode', metadata: { verification: 'assistant_report_unverified' } })])
  const [b] = m.normalizeRows([raw({ metadata: null })])
  assert.equal(a.unverified, true)
  assert.equal(b.unverified, false)
})

test('types fall into four groups; an unknown type is kept with the summaries, not lost', () => {
  assert.equal(m.kindOf('fact'), 'fact')
  assert.equal(m.kindOf('EPISODE'), 'episode')
  for (const t of ['reflection', 'insight', 'journal', 'something-new', '']) assert.equal(m.kindOf(t), 'note', t)
  assert.equal(m.modalityLabel('insight'), '心得')
  assert.equal(m.modalityLabel('weird'), '记录')
})

test('the older "User: / Assistant:" record reads as two lines; other text is untouched', () => {
  assert.equal(m.readableText('User: 帮我写周报\nAssistant: 好的，已写完'), '你：帮我写周报\n助理：好的，已写完')
  assert.equal(m.readableText('已生成 Word 文档'), '已生成 Word 文档')
  assert.equal(m.readableText('  前后有空白  '), '前后有空白')
})

test('a long text is cut near a sentence end with a mark; a short one is whole', () => {
  const short = '很短的一句'
  assert.equal(m.previewText(short), short)
  assert.equal(m.isLong(short), false)
  const long = '第一句话讲了很多内容。'.repeat(30)
  const p = m.previewText(long, 50)
  assert.ok(p.endsWith('…'))
  assert.ok(Array.from(p).length <= 51)
  assert.equal(m.isLong(long, 50), true)
})

test('the cut never splits a character written with two code units', () => {
  const p = m.previewText('😀'.repeat(100), 10)
  assert.equal(p, '😀'.repeat(10) + '…')
})

test('counts and filters: by group, and by words in the text', () => {
  const rows = m.normalizeRows([
    raw({ id: 'a', content: '偏好深色主题', modality: 'fact' }),
    raw({ id: 'b', content: '本周完成了季度汇报', modality: 'reflection' }),
    raw({ id: 'c', content: 'User: 查一下 Q3 数据\nAssistant: 已查', modality: 'episode' }),
  ])
  assert.deepEqual(m.kindCounts(rows), { all: 3, fact: 1, episode: 1, note: 1 })
  assert.deepEqual(m.filterRows(rows, 'fact', '').map(r => r.id), ['a'])
  assert.deepEqual(m.filterRows(rows, 'all', '季度').map(r => r.id), ['b'])
  // the search sees the readable text, so a word the person typed is found in an older record too
  assert.deepEqual(m.filterRows(rows, 'all', '你：查一下').map(r => r.id), ['c'])
  assert.deepEqual(m.filterRows(rows, 'episode', '深色'), [])
  assert.equal(m.filterRows(rows, 'all', '  ').length, 3)
})

test('only facts and summaries can be edited, not the record of what happened', () => {
  const [fact] = m.normalizeRows([raw()])
  const [ep] = m.normalizeRows([raw({ modality: 'episode' })])
  assert.equal(m.canEdit(fact), true)
  assert.equal(m.canEdit(ep), false)
})

test('an edit sends the id and the new text and nothing else', () => {
  const [row] = m.normalizeRows([raw()])
  const ok = m.contentPatch(row, '  周报每周四下午发给王经理 ')
  assert.deepEqual(JSON.parse(ok.json), { id: 'm1', content: '周报每周四下午发给王经理' })
  assert.match(m.contentPatch(row, '   ').error, /不能为空/)
  assert.equal(m.contentPatch(row, row.content).error, '没有改动')
  assert.equal(m.contentPatch(row, row.content + ' ').error, '没有改动')
})

test('dates: today and yesterday with the time, this year without the year, older with it', () => {
  assert.equal(m.dateLabel(at(2026, 11, 28, 9, 5), NOW), '今天 09:05')
  assert.equal(m.dateLabel(at(2026, 11, 27, 23, 59), NOW), '昨天 23:59')
  assert.equal(m.dateLabel(at(2026, 3, 2), NOW), '3月2日')
  assert.equal(m.dateLabel(at(2025, 12, 31), NOW), '2025年12月31日')
  assert.equal(m.dateLabel(0, NOW), '')
})

test('the line under a memory: when, and how often it was used (nothing when never)', () => {
  const [used] = m.normalizeRows([raw()])
  assert.equal(m.metaLine(used, NOW), '昨天 14:05 · 用过 2 次')
  const [fresh] = m.normalizeRows([raw({ recall_count: 0 })])
  assert.equal(m.metaLine(fresh, NOW), '昨天 14:05')
})

test('the headline says what is listed, and when the list was cut', () => {
  assert.equal(m.headline(0, 0, 300), '助理还没有记住什么')
  assert.equal(m.headline(12, 12, 300), '助理记着 12 条')
  assert.equal(m.headline(12, 3, 300), '助理记着 12 条，当前显示 3 条')
  assert.equal(m.headline(300, 300, 300), '助理记着 300 条（只列出最近 300 条）')
})

test('forgetting is described as final from this screen', () => {
  assert.match(m.FORGET_CONFIRM.message, /无法恢复/)
})
