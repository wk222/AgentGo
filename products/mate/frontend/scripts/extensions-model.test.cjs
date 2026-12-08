const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const {
  classifyPlugin,
  partitionExtensions,
  showSectionForTab,
  armorModeLabel,
  summarizePackContributions,
  filterPacksByTab,
  serviceStateLabel,
} = loadTs('src/models/extensionsModel.ts')

test('classifyPlugin distinguishes private (via options or name), public, and core plugins', () => {
  const opts = {
    privateIds: new Set(['local-ext']),
    privateMetas: new Map([
      ['local-ext', { label: 'Local Private Ext', summary: 'Injected locally only' }],
    ]),
  }

  const localExt = classifyPlugin({ name: 'local-ext', state: 'running' }, opts)
  assert.equal(localExt.visibility, 'private')
  assert.equal(localExt.group, 'extension')
  assert.equal(localExt.label, 'Local Private Ext')
  assert.equal(localExt.icon, 'Lock')

  const demoPrivate = classifyPlugin({ name: 'demo-private', state: 'running' })
  assert.equal(demoPrivate.visibility, 'private')
  assert.equal(demoPrivate.group, 'extension')

  const rekit = classifyPlugin({ name: 'rekit', state: 'running' })
  assert.equal(rekit.visibility, 'public')
  assert.equal(rekit.group, 'extension')
  assert.equal(rekit.icon, 'Wrench')

  const office = classifyPlugin({ name: 'officedoc', state: 'stopped' })
  assert.equal(office.visibility, 'public')
  assert.equal(office.group, 'extension')
  assert.equal(office.icon, 'FileText')

  const eino = classifyPlugin({ name: 'eino', state: 'running' })
  assert.equal(eino.group, 'core')

  const db = classifyPlugin({ name: 'db', state: 'running' })
  assert.equal(db.group, 'core')
})

test('partitionExtensions separates private, public, and core cleanly', () => {
  const opts = { privateIds: new Set(['local-ext']) }
  const { privateExts, publicExts, corePlugins } = partitionExtensions([
    { name: 'eino', state: 'running' },
    { name: 'local-ext', state: 'running' },
    { name: 'rekit', state: 'running' },
    { name: 'browsercontrol', state: 'stopped' },
  ], opts)
  assert.deepEqual(
    privateExts.map((x) => x.name),
    ['local-ext'],
  )
  assert.deepEqual(
    publicExts.map((x) => x.name),
    ['browsercontrol', 'rekit'],
  )
  assert.deepEqual(
    corePlugins.map((x) => x.name),
    ['eino'],
  )
})

test('showSectionForTab respects all/public/private filter tabs', () => {
  assert.equal(showSectionForTab('public', 'all'), true)
  assert.equal(showSectionForTab('private', 'all'), true)
  assert.equal(showSectionForTab('public', 'public'), true)
  assert.equal(showSectionForTab('private', 'public'), false)
  assert.equal(showSectionForTab('private', 'private'), true)
  assert.equal(showSectionForTab('public', 'private'), false)
})

test('armorModeLabel maps auto/on/off cleanly', () => {
  assert.ok(armorModeLabel('auto').length > 0)
  assert.ok(armorModeLabel('on').length > 0)
  assert.ok(armorModeLabel('off').length > 0)
  assert.notEqual(armorModeLabel('on'), armorModeLabel('off'))
})

test('summarizePackContributions formats non-zero contribution badges', () => {
  assert.deepEqual(
    summarizePackContributions({ services: 1, llm_presets: 2, tools: 2, hooks: 1, prompt_sections: 1, experts: 0, skills: 3, workflows: 0 }),
    ['1 后台服务', '2 模型预设', '2 工具', '1 钩子', '1 提示词', '3 技能'],
  )
  assert.deepEqual(summarizePackContributions({}), [])
})

test('filterPacksByTab separates private and public extension packs', () => {
  const list = [
    { id: 'pub-a', visibility: 'public' },
    { id: 'priv-b', visibility: 'private' },
    { id: 'default-c' },
  ]
  assert.deepEqual(filterPacksByTab(list, 'all').map((x) => x.id), ['pub-a', 'priv-b', 'default-c'])
  assert.deepEqual(filterPacksByTab(list, 'public').map((x) => x.id), ['pub-a', 'default-c'])
  assert.deepEqual(filterPacksByTab(list, 'private').map((x) => x.id), ['priv-b'])
})

test('serviceStateLabel maps service runtime states cleanly', () => {
  assert.equal(serviceStateLabel('running').tone, 'ok')
  assert.equal(serviceStateLabel('external').tone, 'ok')
  assert.equal(serviceStateLabel('starting').tone, 'warn')
  assert.equal(serviceStateLabel('error').tone, 'err')
  assert.equal(serviceStateLabel('stopped').tone, 'muted')
})
