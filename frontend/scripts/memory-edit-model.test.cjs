// 记忆编辑模型单测：草稿、校验、补丁只带改过的字段、关联校验。
const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const Module = require('node:module')
const ts = require('typescript')

const file = path.resolve(__dirname, '../src/features/memory/memoryEditModel.ts')
const out = ts.transpileModule(fs.readFileSync(file, 'utf8'), {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 },
}).outputText
const mod = new Module(file)
mod._compile(out, file)
const m = mod.exports

const rec = (over = {}) => ({ id: 'm1', content: '喜欢深色主题', modality: 'fact', scope: 'global', importance: 0.8, ...over })

test('草稿：重要度取两位小数；缺失的重要度给个可用的默认值', () => {
  assert.equal(m.draftFromRecord(rec({ importance: 0.8333 })).importance, '0.83')
  assert.equal(m.draftFromRecord(rec({ importance: 0 })).importance, '0.5')
  assert.equal(m.draftFromRecord(rec({ importance: undefined })).importance, '0.5')
  assert.equal(m.draftFromRecord(rec({ modality: '' })).modality, 'fact')
})

test('校验：空内容拒绝（后端把空当成「没改」）；重要度要在 (0,1]', () => {
  const d = m.draftFromRecord(rec())
  assert.equal(m.validateEdit(d), '')
  assert.match(m.validateEdit({ ...d, content: '   ' }), /不能为空/)
  assert.match(m.validateEdit({ ...d, importance: '0' }), /重要度/)
  assert.match(m.validateEdit({ ...d, importance: '1.2' }), /重要度/)
  assert.match(m.validateEdit({ ...d, importance: 'abc' }), /重要度/)
  assert.equal(m.validateEdit({ ...d, importance: '1' }), '')
})

test('补丁：什么都没改返回 null', () => {
  assert.equal(m.buildPatch(rec(), m.draftFromRecord(rec())), null)
})

test('补丁：只带改过的字段，id 一定在', () => {
  const o = rec()
  const d = { ...m.draftFromRecord(o), content: '  喜欢浅色主题 ' }
  const p = m.buildPatch(o, d)
  assert.deepEqual(p.changed, ['内容'])
  assert.deepEqual(JSON.parse(p.json), { id: 'm1', content: '喜欢浅色主题' })
})

test('补丁：多个字段一起改', () => {
  const o = rec()
  const d = { ...m.draftFromRecord(o), modality: 'insight', importance: '0.3' }
  const p = m.buildPatch(o, d)
  assert.deepEqual(p.changed, ['类型', '重要度'])
  assert.deepEqual(JSON.parse(p.json), { id: 'm1', modality: 'insight', importance: 0.3 })
})

test('补丁：内容只差首尾空白不算改', () => {
  const o = rec({ content: '  a  ' })
  assert.equal(m.buildPatch(o, { ...m.draftFromRecord(o), content: 'a' }), null)
})

test('关联校验：自己、不存在、空类型都拦', () => {
  const known = ['m1', 'm2']
  assert.match(m.validateLink('m1', '', 'related', known), /选择/)
  assert.match(m.validateLink('m1', 'm1', 'related', known), /自己/)
  assert.match(m.validateLink('m1', 'zzz', 'related', known), /不在当前列表/)
  assert.match(m.validateLink('m1', 'm2', '  ', known), /关联类型/)
  assert.equal(m.validateLink('m1', 'm2', 'related', known), '')
})

test('候选目标：去掉自己，按上限截断，空输入不抛错', () => {
  const all = [rec({ id: 'a' }), rec({ id: 'b' }), rec({ id: 'c' })]
  assert.deepEqual(m.linkCandidates(all, 'a').map(r => r.id), ['b', 'c'])
  assert.deepEqual(m.linkCandidates(all, 'a', 1).map(r => r.id), ['b'])
  assert.deepEqual(m.linkCandidates(null, 'a'), [])
})
