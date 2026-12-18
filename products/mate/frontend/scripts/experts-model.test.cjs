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

test('experts come grouped by category, in the engine order within each, with names and tags ready for the card', () => {
  const cards = m.normalizeExperts(RAW)
  assert.deepEqual(cards.map(c => c.id), ['financial-modeler', 'pitch-deck', 'weekly-report', 'software-engineer', 'odd'])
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

test('the experts a product hides are left out, and the categories follow', () => {
  const cards = m.normalizeExperts(RAW, ['software-engineer', 'not-there'])
  assert.deepEqual(cards.map(c => c.id), ['financial-modeler', 'pitch-deck', 'weekly-report', 'odd'])
  assert.deepEqual(m.categoriesOf(cards).map(c => c.id), ['', 'office', 'writing', 'misc']) // no 编程 chip once its experts are gone
})

// The engine names a skill ("office-xlsx") and gives it an id with a prefix ("skill:office-xlsx"); a description is
// written for the model. A product's catalog is keyed by the name.
const ENGINE_SKILLS = [
  { id: 'skill:office-xlsx', name: 'office-xlsx', description: '用 `create_xlsx` 新建 Excel 工作簿', path: 'builtin:office-xlsx/SKILL.md', scope: 'builtin' },
  { id: 'skill:office', name: 'office', description: '用户要新建 Excel 时先读本技能', path: 'builtin:office/SKILL.md', scope: 'builtin' },
  { id: 'skill:skill-writer', name: 'skill-writer', description: '把做法存成技能', path: 'builtin:skill-writer/SKILL.md', scope: 'builtin' },
  { id: 'skill:weekly', name: 'weekly', description: '我自己写的周报流程', path: 'workspace:weekly/SKILL.md', scope: 'workspace' },
]
const CATALOG = {
  hide: ['office', 'skill-writer'],
  labels: [{ id: 'office-xlsx', name: 'Excel 表格', summary: '新建、读取、修改 Excel' }],
}

test('a skill the catalog labels shows the label, a hidden one is gone, and one the person wrote shows its own words', () => {
  const skills = m.normalizeSkills(ENGINE_SKILLS, CATALOG)
  assert.deepEqual(skills.map(s => s.ref).sort(), ['office-xlsx', 'weekly'])
  const xlsx = skills.find(s => s.ref === 'office-xlsx')
  assert.equal(xlsx.name, 'Excel 表格')
  assert.equal(xlsx.description, '新建、读取、修改 Excel')
  assert.equal(xlsx.id, 'skill:office-xlsx') // the engine's id stays, for keys
  const mine = skills.find(s => s.ref === 'weekly')
  assert.equal(mine.name, 'weekly')
  assert.equal(mine.description, '我自己写的周报流程')
  assert.equal(mine.scopeLabel, '项目')
  // Without a catalog nothing is changed.
  assert.equal(m.normalizeSkills(ENGINE_SKILLS).length, 4)
})

test('labelled skills come first in the catalog\'s order, the others after them by name', () => {
  const catalog = {
    hide: [],
    labels: [
      { id: 'office-xlsx', name: 'Excel 表格', summary: 'x' },
      { id: 'document-qa', name: '文档问答', summary: 'y' },
    ],
  }
  const raw = [
    { id: 'skill:zeta', name: 'zeta', description: '', scope: 'user' },
    { id: 'skill:document-qa', name: 'document-qa', description: '', scope: 'builtin' },
    { id: 'skill:alpha', name: 'alpha', description: '', scope: 'user' },
    { id: 'skill:office-xlsx', name: 'office-xlsx', description: '', scope: 'builtin' },
  ]
  assert.deepEqual(m.normalizeSkills(raw, catalog).map(s => s.ref), ['office-xlsx', 'document-qa', 'alpha', 'zeta'])
})

test('a skill is found by its label, its summary or the engine name behind it', () => {
  const skills = m.normalizeSkills(ENGINE_SKILLS, CATALOG)
  assert.deepEqual(m.filterSkills(skills, '表格').map(s => s.ref), ['office-xlsx'])
  assert.deepEqual(m.filterSkills(skills, 'xlsx').map(s => s.ref), ['office-xlsx'])
  assert.deepEqual(m.filterSkills(skills, '读取').map(s => s.ref), ['office-xlsx'])
  assert.deepEqual(m.filterSkills(skills, '周报').map(s => s.ref), ['weekly'])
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

test('semantic icons and tints are assigned deterministically for experts and skills', () => {
  const cards = m.normalizeExperts(RAW)
  assert.equal(cards.find(c => c.id === 'financial-modeler').icon, 'Calculator')
  assert.equal(cards.find(c => c.id === 'software-engineer').icon, 'Code2')
  // Custom experts fall back to their category icon or Sparkles
  assert.equal(cards.find(c => c.id === 'weekly-report').icon, 'Feather')
  assert.equal(cards.find(c => c.id === 'odd').icon, 'Sparkles')

  const skills = m.normalizeSkills([
    { id: 'skill:office-xlsx', name: 'office-xlsx', description: '', scope: 'builtin' },
    { id: 'skill:custom-task', name: 'custom-task', description: '', scope: 'user' },
  ])
  const xlsx = skills.find(s => s.ref === 'office-xlsx')
  const custom = skills.find(s => s.ref === 'custom-task')
  assert.equal(xlsx.icon, 'Table2')
  assert.equal(custom.icon, 'Wand2')
  assert.ok(Number.isInteger(xlsx.tint) && xlsx.tint >= 0 && xlsx.tint <= 5)
  assert.ok(Number.isInteger(custom.tint) && custom.tint >= 0 && custom.tint <= 5)
})

test("Work Team's own agents are not listed with the experts", () => {
  const cards = m.normalizeExperts([
    { id: 'writer', name: '写作', category: 'office' },
    { id: 'team-m-sub-1', name: '架构师', category: 'team' },
    { id: 'team-manager', name: '团队助理', category: 'team' },
  ])
  assert.deepEqual(cards.map(c => c.id), ['writer'])
})
