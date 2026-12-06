const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const { isBrowserTool, browserStepCount, applyFrame, emptyFrame, nextDelay, pageName, pointOnPicture, pageKey, wheelPixels, panelTabsFor, activePanelTab, viewportFor, viewportMoved } = loadTs('src/models/browserPanel.ts')

test('the page is laid out as wide as the picture is drawn, within limits', () => {
  assert.deepEqual(viewportFor(900, 600), { width: 900, height: 600 })
  assert.deepEqual(viewportFor(240, 300), { width: 480, height: 600 }, 'a narrow column gets a 480 page, shrunk by half, so it is made twice as tall to fill the column')
  assert.deepEqual(viewportFor(5000, 3000), { width: 2400, height: 1600 })
  assert.deepEqual(viewportFor(900, 100), { width: 900, height: 420 })
  assert.deepEqual(viewportFor(NaN, NaN), { width: 480, height: 420 })
})

test('a small drag of the column edge does not re-lay the page out', () => {
  const a = { width: 900, height: 780 }
  assert.equal(viewportMoved(null, a), true)
  assert.equal(viewportMoved(a, { width: 910, height: 790 }), false)
  assert.equal(viewportMoved(a, { width: 930, height: 780 }), true)
  assert.equal(viewportMoved(a, { width: 900, height: 830 }), true)
})

test('the home screen offers workspace tabs only, a task offers all of them', () => {
  const all = ['artifacts', 'progress', 'browser', 'overview']
  assert.deepEqual(panelTabsFor(all, true), ['browser'])
  assert.deepEqual(panelTabsFor(['files', 'browser', 'terminal', 'artifacts', 'progress', 'overview'], true), ['files', 'browser', 'terminal'])
  assert.deepEqual(panelTabsFor(all, false), all)
  assert.deepEqual(panelTabsFor(['artifacts', 'progress'], true), [], 'a product without workspace tabs has nothing to show on home')
  assert.equal(activePanelTab(['browser'], 'progress'), 'browser', 'a saved tab that is not on offer gives way')
  assert.equal(activePanelTab(all, 'progress'), 'progress')
})

test('only tools that look at or act on a page count as browser work', () => {
  for (const t of ['browser_open', 'browser_snapshot', 'browser_click', 'browser_fill', 'browser_press', 'browser_scroll', 'browser_back', 'browser_screenshot', 'browser_network', 'browser_inspect']) {
    assert.equal(isBrowserTool(t), true, t)
  }
  for (const t of ['browser_close', 'browser_open2', 'web_fetch', 'read_file', '', undefined, null]) assert.equal(isBrowserTool(t), false, String(t))
  assert.equal(browserStepCount([{ tool: 'read_file' }, { tool: 'browser_open' }, { tool: 'browser_click' }, { tool: 'browser_close' }]), 2)
  assert.equal(browserStepCount([]), 0)
})

test('a live answer shows the picture, an unchanged one keeps it', () => {
  let s = applyFrame(emptyFrame(), { success: true, available: true, running: true, url: 'http://oa/', title: '待办', key: 'k1', image: 'data:image/jpeg;base64,AA' })
  assert.deepEqual([s.kind, s.title, s.key, s.image], ['live', '待办', 'k1', 'data:image/jpeg;base64,AA'])
  s = applyFrame(s, { success: true, available: true, running: true, url: 'http://oa/', title: '待办 (2)', key: 'k1', unchanged: true })
  assert.equal(s.image, 'data:image/jpeg;base64,AA')
  assert.equal(s.title, '待办 (2)', 'the title still follows the page')
})

test('a browser that is closed, missing or busy', () => {
  const live = applyFrame(emptyFrame(), { success: true, available: true, running: true, key: 'k', image: 'data:x' })
  assert.equal(applyFrame(live, { success: true, available: true, running: false }).kind, 'closed')
  assert.equal(applyFrame(live, { success: true, available: false, running: false }).kind, 'none')
  // Open but no picture yet: nothing to draw, and what was drawn before stays.
  assert.equal(applyFrame(emptyFrame(), { success: true, available: true, running: true, url: 'about:blank' }).kind, 'loading')
  assert.equal(applyFrame(live, { success: true, available: true, running: true }).image, 'data:x')
})

test('a failed request keeps the last picture and says why', () => {
  const live = applyFrame(emptyFrame(), { success: true, available: true, running: true, key: 'k', image: 'data:x' })
  const bad = applyFrame(live, { success: false, error: 'boom' })
  assert.equal(bad.image, 'data:x')
  assert.equal(bad.problem, 'boom')
  assert.equal(applyFrame(bad, { success: true, available: true, running: true, key: 'k', unchanged: true }).problem, '')
  assert.ok(applyFrame(live, null).problem)
})

test('the page is looked at quickly while it changes and rarely when nothing is open', () => {
  const live = applyFrame(emptyFrame(), { success: true, available: true, running: true, key: 'k', image: 'data:x' })
  assert.equal(nextDelay(live, 0), 1200)
  assert.ok(nextDelay(live, 9) > nextDelay(live, 0))
  assert.ok(nextDelay(emptyFrame(), 0) > nextDelay(live, 0))
  assert.ok(nextDelay({ ...emptyFrame(), kind: 'none' }, 0) >= nextDelay(emptyFrame(), 0))
})

test('the page is named by its title, else its address', () => {
  assert.equal(pageName({ title: ' 待办 ', url: 'http://oa/' }), '待办')
  assert.equal(pageName({ title: '', url: 'http://oa/' }), 'http://oa/')
  assert.equal(pageName({ title: '', url: '' }), '空白页')
})

test('a click is turned into where on the picture it landed', () => {
  const rect = { left: 100, top: 50, width: 400, height: 200 }
  assert.deepEqual(pointOnPicture(300, 150, rect), { x: 0.5, y: 0.5 })
  assert.deepEqual(pointOnPicture(100, 50, rect), { x: 0, y: 0 })
  assert.deepEqual(pointOnPicture(9999, -5, rect), { x: 1, y: 0 }, 'outside the picture stays on its edge')
  assert.deepEqual(pointOnPicture(5, 5, { left: 0, top: 0, width: 0, height: 0 }), { x: 0, y: 0 })
})

test('only control keys and editing chords go to the page as keys; characters arrive as text', () => {
  for (const k of ['Enter', 'Backspace', 'Delete', 'Tab', 'Escape', 'ArrowDown', 'PageUp']) assert.equal(pageKey({ key: k }), k)
  assert.equal(pageKey({ key: 'Tab', shiftKey: true }), 'Shift+Tab')
  assert.equal(pageKey({ key: 'a', ctrlKey: true }), 'Control+a')
  assert.equal(pageKey({ key: 'A', metaKey: true }), 'Control+a')
  for (const e of [{ key: 'a' }, { key: ' ' }, { key: '中' }, { key: 'v', ctrlKey: true }, { key: 'F5' }, { key: 'Enter', altKey: true }, { key: 'Process' }, { key: 'Enter', isComposing: true }]) {
    assert.equal(pageKey(e), null, JSON.stringify(e))
  }
})

test('wheel turns are in pixels and bounded', () => {
  assert.equal(wheelPixels(120), 120)
  assert.equal(wheelPixels(3, 1), 48)
  assert.equal(wheelPixels(1, 2), 600)
  assert.equal(wheelPixels(99999), 2000)
  assert.equal(wheelPixels(-99999), -2000)
  assert.equal(wheelPixels(NaN), 0)
})
