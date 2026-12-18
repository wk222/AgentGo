const { test } = require('node:test')
const assert = require('node:assert/strict')
const { readFileSync } = require('node:fs')
const { join } = require('node:path')
const { runInNewContext } = require('node:vm')

const script = readFileSync(join(__dirname, 'page.js'), 'utf8')
const selectors = Object.fromEntries(
  ['editor', 'menu', 'option', 'send', 'response', 'complete', 'stop', 'error', 'login', 'loginFallback']
    .map(name => [name, name]),
)

function node(text = '', attributes = {}, icons = []) {
  return {
    innerText: text, hidden: false, disabled: false, clicked: 0,
    getClientRects() { return this.hidden ? [] : [{}] },
    getAttribute(name) { return attributes[name] ?? null },
    hasAttribute(name) { return Object.hasOwn(attributes, name) },
    querySelector() { return null },
    querySelectorAll(selector) {
      return /aria-hidden/.test(selector) ? icons.map(glyph => ({ innerText: glyph })) : []
    },
    closest() { return this.container || null },
    click() { this.clicked++ },
  }
}

function fixture() {
  const nodes = { editor: [node()], send: [node()], menu: [node()] }
  const document = {
    title: 'Gemini',
    querySelectorAll: selector => nodes[selector] || [],
    dispatchEvent() {},
  }
  Object.defineProperty(document, 'cookie', { get() { throw new Error('DOM adapter must never read cookies') } })
  const context = {
    document, window: {}, location: { origin: 'https://gemini.google.com' },
    KeyboardEvent: class {},
  }
  const adapter = runInNewContext(script, context)
  return { nodes, context, act: (action, arg = {}) => adapter(action, arg, selectors) }
}

test('rejects login/foreign origins before accessing the DOM', () => {
  const f = fixture()
  f.context.location.origin = 'https://accounts.google.com'
  f.context.document.querySelectorAll = () => { throw new Error('must not inspect login DOM') }
  assert.match(f.act('status').error, /登录/)
})

test('an anonymous composer is not enough when sign-in is visible', () => {
  const f = fixture()
  f.nodes.login = [node('Sign in')]
  assert.equal(f.act('status').ready, false)
  assert.match(f.act('send', { prompt: '' }).error, /登录/)
  assert.equal(f.nodes.send[0].clicked, 0)
})

test('diagnose reports selector matches without requiring a ready page', () => {
  const f = fixture()
  f.nodes.login = [node('Sign in')]
  const report = f.act('diagnose')
  assert.equal(report.ready, false)
  assert.equal(report.signIn, true)
  assert.equal(report.editorFound, true)
  assert.equal(report.menuFound, true)
  assert.equal(report.counts.editor, 1)
})

test('models come from visible enabled menu items and are selected by exact label', () => {
  const f = fixture()
  const hidden = node('Hidden')
  hidden.hidden = true
  f.nodes.option = [node('Fast\nEveryday help'), node('Pro\nComplex tasks'), node('Paid', { 'aria-disabled': 'true' }), hidden]
  assert.deepEqual(Array.from(f.act('models').models, m => m.id), ['Fast', 'Pro'])
  assert.match(f.act('select', { model: 'Pr' }).error, /不在/)
  assert.equal(f.nodes.option[1].clicked, 0)
  f.act('select', { model: 'Pro' })
  assert.equal(f.nodes.option[1].clicked, 1)
})

test('icon glyph names are not model names, and locked or sub-menu entries are skipped', () => {
  const f = fixture()
  f.nodes.option = [
    node('Auto\nAdapts to your needs'),
    node('check_small\nEveryday help\n4 Hydrogen', {}, ['check_small']),
    node('Deeper analysis\n4 Neon'),
    node('lock\nCode & complex work\n4 Carbon', { 'aria-description': 'Locked. Upgrade to unlock', 'aria-haspopup': 'dialog' }, ['lock']),
    node('Thinking level\nLow\nkeyboard_arrow_right', { 'aria-haspopup': 'menu' }, ['keyboard_arrow_right']),
    node('Priced', { 'data-test-id': 'bard-mode-option-upsell_X' }),
  ]
  const { models } = f.act('models')
  assert.deepEqual(Array.from(models, m => m.id), ['Auto', 'Everyday help', 'Deeper analysis'])
  assert.equal(models[1].label, 'Everyday help · 4 Hydrogen')
  f.act('select', { model: 'Everyday help' })
  assert.equal(f.nodes.option[1].clicked, 1)
  assert.match(f.act('select', { model: 'check_small' }).error, /不在/)
})

test('does not submit a truncated or modified prompt', () => {
  const f = fixture()
  f.nodes.editor[0].isContentEditable = true
  f.nodes.editor[0].innerText = 'part'
  assert.match(f.act('send', { prompt: 'complete request' }).error, /校验失败/)
  assert.equal(f.nodes.send[0].clicked, 0)
  f.nodes.editor[0].innerText = 'complete request'
  f.act('send', { prompt: 'complete request' })
  assert.equal(f.nodes.send[0].clicked, 1)
  // Contenteditable editors can collapse newlines/multiple spaces; that is not
  // treated as a truncation while real text differences still fail.
  f.nodes.editor[0].innerText = 'line one\nline two'
  assert.equal(f.act('send', { prompt: 'line  one   line two' }).ok, true)
  assert.equal(f.nodes.send[0].clicked, 2)
})

test('completion requires a new response, footer controls, and no stop button', () => {
  const f = fixture()
  f.nodes.editor[0].isContentEditable = true
  f.nodes.editor[0].innerText = 'prompt'
  const old = node('old response')
  old.container = { querySelectorAll: () => [node('copy')] }
  f.nodes.response = [old]
  f.act('send', { prompt: 'prompt' })
  assert.equal(f.act('result').done, false)
  const current = node('new response')
  current.container = { querySelectorAll: () => [] }
  f.nodes.response.push(current)
  assert.equal(f.act('result').done, false)
  current.container.querySelectorAll = () => [node('copy')]
  f.nodes.stop = [node('Stop')]
  assert.equal(f.act('result').done, false)
  f.nodes.stop = []
  const result = f.act('result')
  assert.equal(result.done, true)
  assert.equal(result.text, 'new response')
})

test('completion falls back to a stable new answer when copy button is hover-only', () => {
  const f = fixture()
  f.nodes.editor[0].isContentEditable = true
  f.nodes.editor[0].innerText = 'prompt'
  f.act('send', { prompt: 'prompt' })
  const current = node('stable answer')
  current.container = { querySelectorAll: () => [] }
  f.nodes.response = [current]
  // send recorded before=0; the first poll marks the text as changed "now".
  assert.equal(f.act('result').done, false)
  f.context.window.__mateGemini.lastChangeAt = Date.now() - 2000
  assert.equal(f.act('result').done, true)
  f.nodes.stop = [node('Stop')]
  assert.equal(f.act('result').done, false)
})

test('completion tolerates a lingering aria-busy marker on stable output', () => {
  const f = fixture()
  f.nodes.editor[0].isContentEditable = true
  f.nodes.editor[0].innerText = 'prompt'
  f.act('send', { prompt: 'prompt' })
  const current = node('{"mate_response":"ok"}')
  current.container = { querySelectorAll: () => [], getAttribute: name => name === 'aria-busy' ? 'true' : null }
  f.nodes.response = [current]
  assert.equal(f.act('result').done, false)
  f.context.window.__mateGemini.lastChangeAt = Date.now() - 1500
  assert.equal(f.act('result').done, false)
  f.context.window.__mateGemini.lastChangeAt = Date.now() - 3500
  assert.equal(f.act('result').done, true)
})

test('reports visible website errors instead of returning a partial answer', () => {
  const f = fixture()
  f.nodes.error = [node('Daily limit reached')]
  assert.equal(f.act('result').error, 'Daily limit reached')
})

// Composer fixture for the icon fallback: the editor sits in a wrapper that holds the buttons.
function iconButton(icon, extra = {}) {
  const b = node('', extra.attributes || {})
  const iconNode = { getAttribute: name => (name === 'fonticon' ? icon : null), textContent: icon }
  b.querySelectorAll = selector => (selector.includes('mat-icon') ? [iconNode] : [])
  b.querySelector = selector => (extra.slots?.includes(selector) ? {} : null)
  b.closest = selector => (extra.within?.includes(selector) ? {} : null)
  return b
}

function composerFixture(buttons, wrapper = {}) {
  const f = fixture()
  const root = {
    parentElement: null,
    matches: () => false,
    querySelector: () => null,
    querySelectorAll: selector => (selector === 'button' ? buttons : []),
    ...wrapper,
  }
  f.nodes.editor[0].parentElement = root
  f.nodes.editor[0].isContentEditable = true
  f.nodes.editor[0].innerText = 'prompt'
  f.nodes.send = []
  return f
}

test('finds the send button by its icon when no label selector matches the interface language', () => {
  const mic = iconButton('mic')
  const attach = iconButton('add')
  const send = iconButton('send')
  const f = composerFixture([mic, attach, send])
  assert.equal(f.act('sendReady').ok, true)
  assert.equal(f.act('send', { prompt: 'prompt' }).ok, true)
  assert.deepEqual([mic.clicked, attach.clicked, send.clicked], [0, 0, 1])
})

test('the structural send slot works even when the icon name is unknown', () => {
  const other = iconButton('more_vert')
  const send = iconButton('', { within: ['.send-button-container'] })
  const f = composerFixture([other, send])
  f.act('send', { prompt: 'prompt' })
  assert.deepEqual([other.clicked, send.clicked], [0, 1])
})

test('a label selector match wins over the icon scan', () => {
  const byIcon = iconButton('send')
  const f = composerFixture([byIcon])
  f.nodes.send = [node('Send')]
  f.act('send', { prompt: 'prompt' })
  assert.deepEqual([f.nodes.send[0].clicked, byIcon.clicked], [1, 0])
})

test('a stop icon keeps the answer unfinished even when no stop label selector matches', () => {
  const stop = iconButton('stop_circle')
  const f = composerFixture([iconButton('send'), stop])
  f.act('send', { prompt: 'prompt' })
  const current = node('answer')
  current.container = { querySelectorAll: () => [node('copy')] }
  f.nodes.response = [current]
  assert.equal(f.act('result').done, false)
  stop.hidden = true
  assert.equal(f.act('result').done, true)
  assert.equal(f.act('diagnose').stopVisible, false)
})

test('buttons outside the composer are never taken for its controls', () => {
  const send = iconButton('send')
  // The wrapper also holds the conversation, so it is not the composer.
  const f = composerFixture([send], { querySelector: () => ({}) })
  assert.match(f.act('send', { prompt: 'prompt' }).error, /不可用/)
  assert.equal(send.clicked, 0)
  // A button inside a dialog or a response is skipped even within the composer.
  const dialogSend = iconButton('send', { within: ['model-response,user-query,section[data-test-id="model-response"],section[data-test-id="user-query"],nav,aside,header,dialog,[role="dialog"],[role="alertdialog"],[aria-modal="true"],mat-dialog-container,.cdk-overlay-container'] })
  const g = composerFixture([dialogSend])
  assert.match(g.act('send', { prompt: 'prompt' }).error, /不可用/)
  assert.equal(dialogSend.clicked, 0)
})
const textNode = nodeValue => ({ nodeType: 3, nodeValue })
const element = (tagName, ...childNodes) => ({ nodeType: 1, tagName, childNodes })

test('a reply whose tail is still hidden in pending spans is read in full', () => {
  const f = fixture()
  f.nodes.editor[0].isContentEditable = true
  f.nodes.editor[0].innerText = 'prompt'
  f.act('send', { prompt: 'prompt' })
  // innerText only reports what has been revealed so far.
  const current = node('{"mate_response":')
  const tree = element('DIV',
    element('P', element('SPAN', textNode('{"mate_response":')), element('SPAN', textNode('"abc","content":"hi"}'))),
    element('P', textNode('second'), element('BR'), textNode('line')))
  Object.assign(current, tree, { querySelector: selector => selector === '.pending' ? {} : null })
  current.container = { querySelectorAll: () => [] }
  f.nodes.response = [current]
  assert.equal(f.act('result').text, '{"mate_response":"abc","content":"hi"}\nsecond\nline')
  // Without pending spans the visible text is used unchanged.
  const plain = node('visible text')
  plain.container = current.container
  f.nodes.response = [plain]
  assert.equal(f.act('result').text, 'visible text')
})

test('on the newer page only the answer is read and a settled turn is complete', () => {
  const f = fixture()
  f.nodes.editor[0].isContentEditable = true
  f.nodes.editor[0].innerText = 'prompt'
  f.act('send', { prompt: 'prompt' })
  const part = (id, value) => Object.assign(element('DIV', textNode(value)), { matches: selector => selector.includes(`data-testid="${id}"`) })
  const tree = element('SECTION',
    part('chat-thought-card', 'Thinking…'),
    element('DIV', element('P', textNode('1+1 等于 2。'))),
    part('elicitation', '需要我帮你演示吗？'),
    part('chat-response-action-bar', 'thumb_up'))
  const current = Object.assign(node('Thinking…\n1+1 等于 2。\n需要我帮你演示吗？\nthumb_up'), tree, {
    querySelector: selector => selector.includes('chat-thought-card') ? {} : null,
  })
  let status = 'streaming'
  current.container = { querySelectorAll: () => [], querySelector: () => null, getAttribute: name => name === 'data-turn-status' ? status : null }
  f.nodes.response = [current]
  const streaming = f.act('result')
  assert.deepEqual([streaming.text, streaming.done, streaming.busy], ['1+1 等于 2。', false, true])
  status = 'settled'
  assert.equal(f.act('result').done, true)
})