const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const mod = loadTs('src/models/securitySurfacesModel.ts')

test('countSurfaceOverrides and buildNextSurfaces handle overrides cleanly', () => {
  assert.equal(mod.countSurfaceOverrides(null), 0)
  assert.equal(mod.countSurfaceOverrides({ hostShell: 'strict', fileEdit: '' }), 1)

  const step1 = mod.buildNextSurfaces({ hostShell: 'strict' }, 'fileEdit', 'open')
  assert.deepEqual(step1, { hostShell: 'strict', fileEdit: 'open' })

  const step2 = mod.buildNextSurfaces(step1, 'hostShell', '')
  assert.deepEqual(step2, { fileEdit: 'open' })
})

test('summarizeFriction formats counts, wait time, and top tools', () => {
  const empty = mod.summarizeFriction(null)
  assert.equal(empty.totalPrompts, 0)
  assert.equal(empty.avgWaitLabel, '0 秒')

  const view = mod.summarizeFriction({
    total_prompts: 12,
    sessions: 4,
    avg_wait_ms: 75000,
    by_tool: [
      { tool: 'code_edit', prompts: 3 },
      { tool: 'execute_bash', prompts: 9 },
    ],
  })
  assert.equal(view.totalPrompts, 12)
  assert.equal(view.promptsPerSession, '3.0')
  assert.equal(view.avgWaitLabel, '1 分 15 秒')
  assert.equal(view.topTools[0].tool, 'execute_bash')
})
