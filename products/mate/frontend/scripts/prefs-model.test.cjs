const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const { DEFAULT_PREFS, normalizePrefs, sendHint, sendsMessage } = loadTs('src/models/prefsModel.ts')

const press = (extra = {}) => ({ key: 'Enter', shiftKey: false, ctrlKey: false, metaKey: false, altKey: false, ...extra })

test('what was saved becomes a complete set of choices, whatever it looked like', () => {
  assert.deepEqual(normalizePrefs({ sendKey: 'ctrl-enter' }), { sendKey: 'ctrl-enter' })
  assert.deepEqual(normalizePrefs({ sendKey: 'enter' }), { sendKey: 'enter' })
  for (const odd of [null, undefined, 'x', 7, [], {}, { sendKey: 'shift-enter' }, { sendKey: 3 }]) {
    assert.deepEqual(normalizePrefs(odd), DEFAULT_PREFS)
  }
})

test('with the default, Enter sends and Shift+Enter, Alt+Enter or Ctrl+Enter do not', () => {
  assert.equal(sendsMessage(press(), 'enter'), true)
  assert.equal(sendsMessage(press({ shiftKey: true }), 'enter'), false)
  assert.equal(sendsMessage(press({ altKey: true }), 'enter'), false)
  assert.equal(sendsMessage(press({ ctrlKey: true }), 'enter'), false)
  assert.equal(sendsMessage(press({ metaKey: true }), 'enter'), false)
})

test('with Ctrl+Enter chosen, plain Enter makes a new line and Ctrl (or Cmd) + Enter sends', () => {
  assert.equal(sendsMessage(press(), 'ctrl-enter'), false)
  assert.equal(sendsMessage(press({ ctrlKey: true }), 'ctrl-enter'), true)
  assert.equal(sendsMessage(press({ metaKey: true }), 'ctrl-enter'), true)
  assert.equal(sendsMessage(press({ ctrlKey: true, shiftKey: true }), 'ctrl-enter'), false)
  assert.equal(sendsMessage(press({ ctrlKey: true, altKey: true }), 'ctrl-enter'), false)
})

test('other keys never send, and neither does Enter that picks an input-method candidate', () => {
  for (const mode of ['enter', 'ctrl-enter']) {
    assert.equal(sendsMessage(press({ key: 'a', ctrlKey: true }), mode), false)
    assert.equal(sendsMessage(press({ isComposing: true, ctrlKey: mode === 'ctrl-enter' }), mode), false)
    assert.equal(sendsMessage(press({ keyCode: 229, ctrlKey: mode === 'ctrl-enter' }), mode), false)
  }
})

test('the reminder in the input box says the key that is in force', () => {
  assert.match(sendHint('enter'), /^Enter 发送/)
  assert.match(sendHint('ctrl-enter'), /^Ctrl\+Enter 发送/)
})
