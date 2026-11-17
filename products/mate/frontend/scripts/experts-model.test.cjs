const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const m = loadTs('src/models/expertsModel.ts')

const RAW = {
  experts: [
    { id: 'software-engineer', name: '软件工程师', category: 'code', source: 'official', order: 10, summary: '先读懂再动手', skills: [], starters: ['读一下项目结构'] },
    { id: 'financial-modeler', name: '财务建模师', category: 'office', source: 'official', order: 40, summary: '搭能复算的财务模型', skills: [{ id: 'a' }, { id: 'b' }], starters: [' 搭一个三年预测模型 ', ''] },
    { id: 'pitch-deck', name: '路演稿设计师', category: 'office', source: 'official', order: 50, summary: '一页一个观点', skills: [], starters: [] },
    { id: 'weekly-report', name: '周报助手', category: 'writing', source: 'user', order: 100, summary: '整理成固定格式的周报', skills: [], starters: [] },
    { id: 'odd', name: '', category: 'misc', source: 'workspace', order: 'x' },
    { name: 'no id' },
    null,
  ],
}

test('experts keep the engine order, with names and tags ready for the card', () => {
  const cards = m.normalizeExperts(RAW)
  assert.deepEqual(cards.map(c => c.id), ['odd', 'software-engineer', 'financial-modeler', 'pitch-deck', 'weekly-report'])
  const fin = cards.find(c => c.id === 'financial-modeler')
  assert.equal(fin.categoryLabel, '办公')
  assert.equal(fin.sourceLabel, '')
  assert.equal(fin.skillCount, 2)
  assert.deepEqual(fin.starters, ['搭一个三年预测模型'])
  assert.equal(fin.initial, '财')
  const mine = cards.find(c => c.id === 'weekly-report')
  assert.equal(mine.sourceLabel, '我的')
  const odd = cards.find(c => c.id === 'odd')
  assert.equal(odd.name, 'odd') // a missing name falls back to the id
  assert.equal(odd.categoryLabel, 'misc') // an unknown category keeps its own name
  assert.equal(odd.sourceLabel, '项目')
  assert.equal(odd.order, 0)
})

test('the reply may be the bare array too, and garbage gives nothing', () => {
  assert.equal(m.normalizeExperts(RAW.experts).length, 5)
  assert.deepEqual(m.normalizeExperts(undefined), [])
  assert.deepEqual(m.normalizeExperts({ experts: 'x' }), [])
})

test('a badge tint is stable and in range', () => {
  const a = m.normalizeExperts(RAW).map(c => c.tint)
  const b = m.normalizeExperts(RAW).map(c => c.tint)
  assert.deepEqual(a, b)
  for (const t of a) assert.ok(Number.isInteger(t) && t >= 0 && t <= 5)
})

test('categories: 全部 first, then the known order, unknown ones last, with counts', () => {
  const chips = m.categoriesOf(m.normalizeExperts(RAW))
  assert.deepEqual(chips.map(c => [c.id, c.label, c.count]), [
    ['', '全部', 5],
    ['office', '办公', 2],
    ['writing', '写作', 1],
    ['code', '编程', 1],
    ['misc', 'misc', 1],
  ])
})

test('filtering by category and by words in name, summary or category', () => {
  const cards = m.normalizeExperts(RAW)
  assert.deepEqual(m.filterExperts(cards, 'office', '').map(c => c.id), ['financial-modeler', 'pitch-deck'])
  assert.deepEqual(m.filterExperts(cards, '', '周报').map(c => c.id), ['weekly-report'])
  assert.deepEqual(m.filterExperts(cards, '', '写作').map(c => c.id), ['weekly-report']) // by the category's label
  assert.deepEqual(m.filterExperts(cards, 'office', '财务').map(c => c.id), ['financial-modeler'])
  assert.deepEqual(m.filterExperts(cards, 'writing', '财务'), [])
  assert.equal(m.filterExperts(cards, '', '  ').length, 5)
})

test('skills are sorted by name, labelled by where they come from, and searchable', () => {
  const skills = m.normalizeSkills([
    { id: 'office-xlsx', name: '表格处理', description: '读写 Excel', scope: 'builtin' },
    { id: 'mine', name: '我的流程', description: '', scope: 'user' },
    { id: 'plain', name: '', description: 'x', scope: 'something-new' },
    { name: 'no id' },
    7,
  ])
  assert.equal(skills.length, 3) // the row without an id and the number are dropped
  const names = skills.map(s => s.name)
  assert.deepEqual(names, [...names].sort((a, b) => a.localeCompare(b, 'zh-Hans-CN')))
  assert.equal(skills.find(s => s.id === 'office-xlsx').scopeLabel, '内置')
  assert.equal(skills.find(s => s.id === 'mine').scopeLabel, '我的')
  assert.equal(skills.find(s => s.id === 'plain').scopeLabel, '')
  assert.equal(skills.find(s => s.id === 'plain').name, 'plain')
  assert.deepEqual(m.filterSkills(skills, 'excel').map(s => s.id), ['office-xlsx'])
  assert.deepEqual(m.normalizeSkills(null), [])
})
