const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const { PRESETS, formProblem, hostOf, isDirty, keyCarriesToNewHost, keyNote, presetOf, withPreset } = loadTs('src/models/modelSettings.ts')

const form = (extra = {}) => ({ base: 'https://api.example.com/v1', model: 'm1', fallback: '', key: '', ...extra })

test('a service is recognised by its address, and an unknown one is left unnamed', () => {
  assert.equal(presetOf('https://api.deepseek.com/v1'), 'deepseek')
  assert.equal(presetOf('HTTPS://API.OPENAI.COM/v1/'), 'openai')
  assert.equal(presetOf('http://127.0.0.1:11434/v1'), 'ollama')
  assert.equal(presetOf('https://gateway.corp.example/v1'), '')
  assert.equal(presetOf(''), '')
})

test('choosing a service fills the address and models but keeps the key that was typed', () => {
  const deepseek = PRESETS.find(p => p.id === 'deepseek')
  const out = withPreset(form({ key: 'sk-typed', base: 'https://old/v1', model: 'old' }), deepseek)
  assert.deepEqual(out, { base: deepseek.base, model: deepseek.model, fallback: deepseek.fallback, key: 'sk-typed' })
})

test('every preset is usable as it stands, and only the local one goes without a key', () => {
  for (const p of PRESETS) {
    assert.equal(formProblem(withPreset(form(), p)), '', p.id)
    assert.equal(presetOf(p.base), p.id, p.id)
  }
  assert.deepEqual(PRESETS.filter(p => !p.needsKey).map(p => p.id), ['ollama'])
})

test('the form is dirty when a key was typed or a field really changed, not for stray spaces', () => {
  const saved = { base: 'https://api.example.com/v1', model: 'm1', fallback: '' }
  assert.equal(isDirty(form(), saved), false)
  assert.equal(isDirty(form({ base: '  https://api.example.com/v1 ', model: 'm1  ' }), saved), false)
  assert.equal(isDirty(form({ key: '   ' }), saved), false)
  assert.equal(isDirty(form({ key: 'sk-1' }), saved), true)
  assert.equal(isDirty(form({ model: 'm2' }), saved), true)
  assert.equal(isDirty(form({ fallback: 'm0' }), saved), true)
  assert.equal(isDirty(form({ base: 'https://other/v1' }), saved), true)
})

test('a form that cannot work is turned back with a reason; a good one is not', () => {
  assert.equal(formProblem(form()), '')
  assert.match(formProblem(form({ base: '' })), /服务地址/)
  assert.match(formProblem(form({ base: 'api.example.com/v1' })), /http/)
  assert.match(formProblem(form({ base: 'https://api example.com' })), /空格/)
  assert.match(formProblem(form({ model: '  ' })), /主模型/)
  assert.equal(formProblem(form({ base: ' http://localhost:8000/v1 ' })), '')
})

test('the key line says whether one is saved without showing it', () => {
  assert.equal(keyNote(false, ''), '还没有设置')
  assert.equal(keyNote(true, ''), '已设置')
  assert.equal(keyNote(true, '已设置'), '已设置')
  assert.equal(keyNote(true, 'sk-…a1b2'), '已设置（sk-…a1b2）')
})

test('an address is reduced to its host, and a non-address to nothing', () => {
  assert.equal(hostOf('https://API.DeepSeek.com/v1'), 'api.deepseek.com')
  assert.equal(hostOf(' http://127.0.0.1:11434/v1 '), '127.0.0.1:11434')
  assert.equal(hostOf('api.deepseek.com/v1'), '')
  assert.equal(hostOf(''), '')
})

test('a saved key is not silently carried to a different service', () => {
  const saved = { base: 'https://api.deepseek.com/v1', model: 'deepseek-chat', fallback: '' }
  const toOther = form({ base: 'https://gateway.corp.example/v1', key: '' })
  assert.equal(keyCarriesToNewHost(saved, toOther, true), true, 'new host, no new key, a key is saved')
  assert.equal(keyCarriesToNewHost(saved, { ...toOther, key: 'sk-new' }, true), false, 'a new key was typed')
  assert.equal(keyCarriesToNewHost(saved, toOther, false), false, 'no key saved, nothing to carry')
  assert.equal(keyCarriesToNewHost(saved, form({ base: 'https://api.deepseek.com/beta' }), true), false, 'same host, other path')
  assert.equal(keyCarriesToNewHost(saved, form({ base: 'http://127.0.0.1:11434/v1' }), true), false, 'this computer is not another service')
  assert.equal(keyCarriesToNewHost(saved, form({ base: 'http://localhost:8000/v1' }), true), false)
  assert.equal(keyCarriesToNewHost(saved, form({ base: 'http://192.168.1.20:8000/v1' }), true), true, 'another machine on the network is')
  assert.equal(keyCarriesToNewHost(saved, form({ base: 'not an address' }), true), false, 'the form problem is reported first')
})
