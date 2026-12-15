// product.json is read by Go at startup (mate_test.go covers the engine-facing rules) and imported
// by the UI at build time. These are the rules only the UI cares about: every icon a case names
// must exist, and the lists the UI indexes by id must be consistent.
const test = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const { loadTs } = require('./load-ts.cjs')

const product = JSON.parse(fs.readFileSync(path.resolve(__dirname, '..', '..', 'product.json'), 'utf8'))
const { CASE_ICON_NAMES } = loadTs('src/iconNames.ts')

test('every starter case names a known icon', () => {
  for (const scene of product.scenes) {
    for (const c of scene.cases) {
      assert.ok(CASE_ICON_NAMES.includes(c.icon), `${scene.id}/${c.id}: unknown icon ${c.icon}`)
    }
  }
})

test('ids are unique where the UI indexes by them', () => {
  const unique = (xs) => new Set(xs).size === xs.length
  assert.ok(unique(product.scenes.map(s => s.id)), 'scene ids')
  assert.ok(unique(product.modes.map(m => m.id)), 'mode ids')
  assert.ok(unique(product.permissions.map(p => p.id)), 'permission ids')
  const caseIds = product.scenes.flatMap(s => s.cases.map(c => c.id))
  assert.ok(unique(caseIds), 'case ids')
})

// The Go side checks these against the engine's own lists; this checks the UI's copy of the file reads the way the
// UI expects (a label always has the words a person will read, and a skill is never both hidden and labelled).
test('the skill and expert catalogs are complete and do not contradict themselves', () => {
  const hide = new Set(product.skills.hide)
  assert.equal(hide.size, product.skills.hide.length, 'a skill is hidden twice')
  const labelled = new Set()
  for (const l of product.skills.labels) {
    assert.ok(l.id && String(l.name).trim() && String(l.summary).trim(), `label ${l.id} is incomplete`)
    assert.ok(!hide.has(l.id), `${l.id} is hidden and labelled`)
    assert.ok(!labelled.has(l.id), `${l.id} is labelled twice`)
    labelled.add(l.id)
  }
  assert.equal(new Set(product.experts.hide).size, product.experts.hide.length, 'an expert is hidden twice')
  assert.equal(product.experts.labels, undefined, 'experts have names of their own')
})

test('defaults point at things that exist', () => {
  assert.ok(product.modes.some(m => m.id === product.defaults.mode))
  assert.ok(product.permissions.some(p => p.id === product.defaults.permission))
  assert.ok(product.scenes.some(s => s.id === product.defaults.scene))
})

test('every scene has cases and every case has a prompt to fill in', () => {
  for (const scene of product.scenes) {
    assert.ok(scene.cases.length > 0, `${scene.id} has no cases`)
    for (const c of scene.cases) {
      assert.ok(String(c.title).trim(), `${c.id} has no title`)
      assert.ok(String(c.prompt).trim(), `${c.id} has no prompt`)
    }
  }
})

test('modes are the engine canvases the UI knows how to describe', () => {
  for (const m of product.modes) assert.ok(['focused', 'balanced', 'deep'].includes(m.canvas), `${m.id}: ${m.canvas}`)
})

// The focused canvas is the engine's read-only one (no file-writing or command tools). The Go test checks the flag
// against the engine; this checks the UI's copy of the same file, and that a new task never starts read-only.
test('exactly the focused canvas is flagged read-only, and the default mode is not', () => {
  for (const m of product.modes) assert.equal(Boolean(m.readOnly), m.canvas === 'focused', `${m.id}: readOnly=${m.readOnly}, canvas=${m.canvas}`)
  assert.ok(product.modes.some(m => m.readOnly), 'there is no planning mode')
  assert.ok(!product.modes.find(m => m.id === product.defaults.mode).readOnly, 'the default mode is read-only')
})
