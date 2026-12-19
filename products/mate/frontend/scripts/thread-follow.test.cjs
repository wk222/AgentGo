const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const { createThreadFollow, replyLanded, FOLLOW_PX } = loadTs('src/models/threadFollow.ts')

// A scroll container that behaves like the real one: scrollTop is clamped to the scrollable range.
const makeThread = (scrollHeight, clientHeight = 800) => {
  const el = {
    scrollHeight,
    clientHeight,
    scrollTop: 0,
    scrollTo({ top }) { el.scrollTop = Math.max(0, Math.min(top, el.scrollHeight - el.clientHeight)) },
  }
  return el
}
const rig = (el) => {
  const frames = []
  const changes = []
  const follow = createThreadFollow(() => el, run => frames.push(run), v => changes.push(v))
  const flushFrame = () => frames.splice(0).forEach(run => run())
  return { follow, flushFrame, changes }
}
const atBottom = (el) => Math.abs(el.scrollTop - (el.scrollHeight - el.clientHeight)) <= 5

test('a whole reply that lands in one piece is followed on the next frame, even after following was cleared', () => {
  const el = makeThread(3000)
  const { follow, flushFrame, changes } = rig(el)
  el.scrollTop = 2200
  follow.onScroll()
  assert.equal(follow.following, true)

  // Clicking an approval card higher up scrolls the page itself and clears following.
  el.scrollTop = 1500
  follow.onScroll()
  assert.equal(follow.following, false)

  // The background run finishes: a reply taller than the follow distance appears at once.
  el.scrollHeight = 5200
  follow.onGrow()
  assert.equal(atBottom(el), false, 'not following, so growth alone does not move the view')
  follow.landed()
  assert.equal(follow.following, true)
  flushFrame()
  assert.equal(atBottom(el), true)
  assert.deepEqual(changes, [false, true])
})

test('a reader who scrolled up on purpose is not pulled back down', () => {
  const el = makeThread(4000)
  const { follow, flushFrame } = rig(el)
  el.scrollTop = 600
  follow.holdUp()
  follow.onScroll()
  el.scrollHeight = 6500
  follow.landed()
  flushFrame()
  assert.equal(el.scrollTop, 600)
  assert.equal(follow.following, false)
})

test('reaching the bottom again ends the hold', () => {
  const el = makeThread(4000)
  const { follow, flushFrame } = rig(el)
  el.scrollTop = 600
  follow.holdUp()
  follow.onScroll()
  el.scrollTop = el.scrollHeight - el.clientHeight - (FOLLOW_PX - 10)
  follow.onScroll()
  assert.equal(follow.following, true)
  el.scrollHeight = 6000
  follow.landed()
  flushFrame()
  assert.equal(atBottom(el), true)
})

test('opening a task or sending always follows, whatever the reader did before', () => {
  const el = makeThread(4000)
  const { follow } = rig(el)
  el.scrollTop = 100
  follow.holdUp()
  follow.onScroll()
  follow.pin()
  assert.equal(follow.following, true)
})

test('streaming growth is followed only while following', () => {
  const el = makeThread(2000)
  const { follow } = rig(el)
  el.scrollTop = el.scrollHeight - el.clientHeight
  follow.onScroll()
  el.scrollHeight = 2300
  follow.onGrow()
  assert.equal(atBottom(el), true)
  el.scrollTop = 100
  follow.onScroll()
  el.scrollHeight = 2600
  follow.onGrow()
  assert.equal(el.scrollTop, 100)
})

test('a reply landing is a new newest message while no run is streaming', () => {
  const prev = { key: 'a', count: 10 }
  assert.equal(replyLanded(prev, { key: 'b', count: 11 }, false), true)
  assert.equal(replyLanded(prev, { key: 'b', count: 11 }, true), false, 'streaming is the ResizeObserver\'s job')
  assert.equal(replyLanded(prev, { key: 'a', count: 11 }, false), false, 'older messages loaded above do not move the view')
  assert.equal(replyLanded(prev, { key: 'b', count: 9 }, false), false)
  assert.equal(replyLanded(undefined, { key: 'b', count: 1 }, false), false)
})
