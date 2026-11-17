const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const { SECTIONS, isSectionId, resolveSection, visibleSections } = loadTs('src/models/settingsModel.ts')

test('every section has a label, a heading and a hint, and the ids are unique', () => {
  const ids = SECTIONS.map(s => s.id)
  assert.equal(new Set(ids).size, ids.length)
  for (const s of SECTIONS) {
    assert.ok(s.label && s.title && s.hint, s.id)
    assert.ok(isSectionId(s.id), s.id)
  }
})

test('only real section ids are accepted, and a click event is not one', () => {
  assert.equal(isSectionId('security'), true)
  for (const v of ['', 'Security', 'nope', 7, null, undefined, {}, { type: 'click' }, []]) assert.equal(isSectionId(v), false)
})

test('the account section is listed only where an account card exists', () => {
  assert.ok(visibleSections(true).some(s => s.id === 'account'))
  assert.ok(!visibleSections(false).some(s => s.id === 'account'))
  assert.deepEqual(visibleSections(true).map(s => s.id).filter(id => id !== 'account'), visibleSections(false).map(s => s.id))
})

test('opening settings lands on the wanted section, or falls back to one that is listed', () => {
  assert.equal(resolveSection('model', false), 'model')
  assert.equal(resolveSection('account', true), 'account')
  assert.equal(resolveSection('account', false), 'general', 'a hidden section falls back')
  assert.equal(resolveSection('account', false, 'model'), 'model')
  assert.equal(resolveSection({ type: 'click' }, true), 'general', 'a stray event from onClick={openSettings} is ignored')
  assert.equal(resolveSection(undefined, true, 'usage'), 'usage')
  assert.equal(resolveSection('x', false, 'account'), visibleSections(false)[0].id, 'a hidden fallback ends at the first listed')
})
