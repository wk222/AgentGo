// 插件卡片模型单测：每个状态能做什么操作、停一个会连带停谁。
const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const Module = require('node:module')
const ts = require('typescript')

const file = path.resolve(__dirname, '../src/features/settings/pluginsModel.ts')
const out = ts.transpileModule(fs.readFileSync(file, 'utf8'), {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 },
}).outputText
const mod = new Module(file)
mod._compile(out, file)
const m = mod.exports

test('运行中的普通插件：可重载也可停止', () => {
  assert.deepEqual(m.pluginActions({ name: 'a', state: 'running' }), ['reload', 'stop'])
})

test('失败 / 跳过 / 已停止：只能重载，不能再停', () => {
  for (const state of ['failed', 'skipped', 'stopped', 'pending']) {
    assert.deepEqual(m.pluginActions({ name: 'a', state }), ['reload'], state)
  }
})

test('核心插件不能停；运行中什么都不用做，坏了才允许重载', () => {
  assert.deepEqual(m.pluginActions({ name: 'core', state: 'running', protected: true }), [])
  assert.deepEqual(m.pluginActions({ name: 'core', state: 'failed', protected: true }), ['reload'])
})

test('被清单关闭的插件在这里点不起来，避免和清单打架', () => {
  assert.deepEqual(m.pluginActions({ name: 'a', state: 'disabled' }), [])
  assert.deepEqual(m.pluginActions({ name: 'a', state: 'stopped', disabled: true }), [])
})

test('空输入不抛错', () => {
  assert.deepEqual(m.pluginActions(null), [])
})

test('按钮文字：失败/跳过叫重试，其余叫重载', () => {
  assert.equal(m.actionLabel('stop', 'running'), '停止')
  assert.equal(m.actionLabel('reload', 'running'), '重载')
  assert.equal(m.actionLabel('reload', 'failed'), '重试')
  assert.equal(m.actionLabel('reload', 'skipped'), '重试')
})

test('停止的连带范围：直接依赖和间接依赖都算，无关插件不算', () => {
  const all = [
    { name: 'store', state: 'running', provides: ['db'] },
    { name: 'memory', state: 'running', provides: ['mem'], inject: ['db'] },
    { name: 'recall', state: 'running', inject: ['mem'] },
    { name: 'ui', state: 'running', provides: ['ui'] },
  ]
  assert.deepEqual(m.dependentsOf('store', all), ['memory', 'recall'])
  assert.deepEqual(m.dependentsOf('memory', all), ['recall'])
  assert.deepEqual(m.dependentsOf('ui', all), [])
  assert.deepEqual(m.dependentsOf('不存在', all), [])
})

test('循环依赖不会死循环', () => {
  const all = [
    { name: 'a', state: 'running', provides: ['x'], inject: ['y'] },
    { name: 'b', state: 'running', provides: ['y'], inject: ['x'] },
  ]
  assert.deepEqual(m.dependentsOf('a', all), ['b'])
})
