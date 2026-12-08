const { test } = require('node:test')
const assert = require('node:assert/strict')
const { analyze, loadEnums, diffEnum } = require('./ipc-enums.cjs')

test('manifest exports the registered enum parameters', () => {
  const enums = loadEnums()
  assert.ok(enums.length >= 7, 'enums too small: ' + enums.length)
  const armor = enums.find(e => e.method === 'SetArmorBreakConfig')
  assert.deepEqual(armor.values, ['auto', 'on', 'off'])
  assert.equal(armor.index, 0)
  const preset = enums.find(e => e.method === 'SetProactiveControl' && e.param === 'preset')
  assert.equal(preset.index, 2, 'ctx 不算 JS 参数，preset 是第 3 个')
  assert.equal(preset.allowEmpty, true)
})

test('contract.ts literal unions match the Go enum registry exactly', () => {
  const r = analyze()
  assert.deepEqual(r.contract, [])
})

test('every enum call site passes literals / literal-typed values inside the allowed set', () => {
  const r = analyze()
  assert.deepEqual(r.sites, [])
  assert.ok(r.stats.sites >= 7, 'enum call sites found: ' + r.stats.sites)
  assert.ok(r.stats.literals + r.stats.typedUnions >= 5, 'checked args: ' + JSON.stringify(r.stats))
})

test('diffEnum catches typos and drift in both directions', () => {
  assert.deepEqual(diffEnum('x.mode', ['auto', 'on', 'off'], ['auto', 'on', 'off']), [])
  assert.deepEqual(diffEnum('x.mode', ['auto', 'on', 'off'], ['auto', 'on', 'of']), ['x.mode 缺少 "off"', 'x.mode 多出 "of"'])
  assert.deepEqual(diffEnum('x.mode', ['auto', 'on', 'off'], ['auto']), ['x.mode 缺少 "on"', 'x.mode 缺少 "off"'])
})
