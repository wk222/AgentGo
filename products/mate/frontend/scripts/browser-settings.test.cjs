const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const { hostList, joinHosts, withoutHost, withTypedHosts, browserLine } = loadTs('src/models/browserSettings.ts')

test('the saved host list reads as a clean list', () => {
  assert.deepEqual(hostList('oa.corp,10.0.0.5'), ['oa.corp', '10.0.0.5'])
  assert.deepEqual(hostList(' OA.corp ，oa.corp; 10.0.0.5 '), ['oa.corp', '10.0.0.5'])
  assert.deepEqual(hostList(''), [])
  assert.deepEqual(hostList(undefined), [])
  assert.equal(joinHosts(['a', 'b']), 'a,b')
})

test('removing and adding hosts', () => {
  assert.deepEqual(withoutHost(['a', 'b'], 'a'), ['b'])
  assert.deepEqual(withoutHost(['a'], 'x'), ['a'])
  assert.deepEqual(withTypedHosts(['a'], 'b c，A'), ['a', 'b', 'c'])
  assert.deepEqual(withTypedHosts(['a'], '   '), ['a'])
})

test('the browser line tells a problem from a working setup', () => {
  const found = { path: 'C:/Chrome/chrome.exe', found: true }
  assert.deepEqual(browserLine({ path: '', effective: found }).tone, 'ok')
  assert.match(browserLine({ path: 'D:/qax.exe', effective: { path: 'D:/qax.exe', found: true } }).text, /指定/)
  assert.match(browserLine({ path: '', effective: found }).text, /自动/)
  const lost = browserLine({ path: 'D:/gone.exe', effective: { path: 'D:/gone.exe', found: false } })
  assert.equal(lost.tone, 'warn')
  assert.match(lost.text, /D:\/gone\.exe/)
  const none = browserLine({ path: '', effective: { path: '', found: false } })
  assert.equal(none.tone, 'warn')
  assert.match(none.text, /奇安信/)
})
