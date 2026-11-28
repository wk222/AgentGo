// 「审批摩擦」模型单测：每会话次数、摩擦等级、工具排行、结论分布、一句话结论。
const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const Module = require('node:module')
const ts = require('typescript')

const file = path.resolve(__dirname, '../src/features/settings/frictionModel.ts')
const out = ts.transpileModule(fs.readFileSync(file, 'utf8'), {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 },
}).outputText
const mod = new Module(file)
mod._compile(out, file)
const m = mod.exports

const report = (over = {}) => ({
  sessions: 4, prompts: 40, answered_prompts: 40, approved: 30, rejected: 5,
  remembered: 3, denied: 2, waited_ms: 120000, shadow_would_skip: 0,
  by_tool: [
    { tool: 'edit', asked: 20, approved: 18, rejected: 1, never_answered: 1, waited_ms: 1, median_wait_ms: 1, max_wait_ms: 1 },
    { tool: 'execute_bash', asked: 15, approved: 10, rejected: 4, never_answered: 1, waited_ms: 1, median_wait_ms: 1, max_wait_ms: 1 },
    { tool: 'view', asked: 0, approved: 0, rejected: 0, never_answered: 0, waited_ms: 0, median_wait_ms: 0, max_wait_ms: 0 },
  ],
  by_surface: [],
  ...over,
})

test('每会话次数：分母为 0 时是 null，不假装是 0', () => {
  assert.equal(m.promptsPerSession(report()), 10)
  assert.equal(m.promptsPerSession(report({ sessions: 0 })), null)
  assert.equal(m.promptsPerSession(null), null)
})

test('等待时长：毫秒 / 秒 / 分 / 空', () => {
  assert.equal(m.formatWait(0), '—')
  assert.equal(m.formatWait(undefined), '—')
  assert.equal(m.formatWait(NaN), '—')
  assert.equal(m.formatWait(500), '500 毫秒')
  assert.equal(m.formatWait(1500), '1.5 秒')
  assert.equal(m.formatWait(30000), '30 秒')
  assert.equal(m.formatWait(120000), '2 分')
  assert.equal(m.formatWait(1500000), '25 分')
})

test('摩擦等级看每会话次数，不看工具数', () => {
  assert.equal(m.frictionLevel(report({ sessions: 10, prompts: 5 })), 'low')
  assert.equal(m.frictionLevel(report({ sessions: 10, prompts: 20 })), 'low')  // 2.0 算低
  assert.equal(m.frictionLevel(report({ sessions: 10, prompts: 21 })), 'medium')
  assert.equal(m.frictionLevel(report({ sessions: 10, prompts: 99 })), 'medium')
  assert.equal(m.frictionLevel(report({ sessions: 10, prompts: 100 })), 'high')
  assert.equal(m.frictionLevel(null), 'unknown')
  assert.equal(m.frictionLevel(report({ sessions: 0 })), 'unknown')
})

test('工具排行：只列问过的，按次数降序，取前 n', () => {
  const top = m.topFrictionTools(report(), 5)
  assert.deepEqual(top.map(t => t.tool), ['edit', 'execute_bash'])
  assert.deepEqual(m.topFrictionTools(report(), 1).map(t => t.tool), ['edit'])
  assert.deepEqual(m.topFrictionTools(null), [])
})

test('结论分布：没答复的单独算，不混进拒绝', () => {
  const o = m.outcomeBreakdown(report({ prompts: 40, answered_prompts: 35 }))
  assert.equal(o.approved, 30)
  assert.equal(o.rejected, 5)
  assert.equal(o.unanswered, 5)
  assert.deepEqual(m.outcomeBreakdown(null), { approved: 0, rejected: 0, remembered: 0, denied: 0, unanswered: 0 })
})

test('一句话结论：没请求 / 大量没人答 / 低 / 中 / 高', () => {
  assert.match(m.frictionHeadline(report({ prompts: 0 })), /没有发起过/)
  assert.match(m.frictionHeadline(report({ prompts: 10, answered_prompts: 2 })), /没送到你会看的界面/)
  assert.match(m.frictionHeadline(report({ sessions: 10, prompts: 5 })), /摩擦偏低/)
  assert.match(m.frictionHeadline(report({ sessions: 10, prompts: 50 })), /摩擦中等/)
  assert.match(m.frictionHeadline(report({ sessions: 1, prompts: 50 })), /摩擦偏高/)
  assert.match(m.frictionHeadline(report({ sessions: 1, prompts: 50 })), /总是允许/)
})

test('观察期文字', () => {
  assert.equal(m.windowLabel({ window: { Since: 0 } }), '全部历史')
  assert.equal(m.windowLabel(null), '全部历史')
  const now = Math.floor(Date.now() / 1000)
  assert.equal(m.windowLabel({ window: { Since: now - 3600 } }), '最近 24 小时')
  assert.equal(m.windowLabel({ window: { Since: now - 3 * 86400 } }), '最近 3 天')
})
