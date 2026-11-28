// 网关模型单测：开启判定、回环判断、接口中文名、清单分类顺序、结论。
const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const Module = require('node:module')
const ts = require('typescript')

const file = path.resolve(__dirname, '../src/features/settings/gatewayModel.ts')
const out = ts.transpileModule(fs.readFileSync(file, 'utf8'), {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 },
}).outputText
const mod = new Module(file)
mod._compile(out, file)
const m = mod.exports

test('回环判断：本机地址算回环，其余不算（含 0.0.0.0）', () => {
  for (const a of ['127.0.0.1:8080', 'localhost:9', '[::1]:80', '']) assert.equal(m.isLoopbackAddr(a), true, a)
  for (const a of ['0.0.0.0:8080', '192.168.1.5:80', '10.0.0.2']) assert.equal(m.isLoopbackAddr(a), false, a)
})

test('开启判定：enabled 为真但没有地址也算没开', () => {
  assert.equal(m.normalizeGateway({ enabled: true, addr: '' }).enabled, false)
  assert.equal(m.normalizeGateway({ enabled: false, addr: '127.0.0.1:1' }).enabled, false)
  assert.equal(m.normalizeGateway({ enabled: true, addr: '127.0.0.1:1' }).enabled, true)
  assert.equal(m.normalizeGateway(null).enabled, false)
})

test('接口：去掉主机部分只留路径，并给中文名', () => {
  const v = m.normalizeGateway({
    enabled: true, addr: '127.0.0.1:9',
    endpoints: ['http://127.0.0.1:9/health', 'http://127.0.0.1:9/v1/chat/completions', 'http://127.0.0.1:9/api/v1/workflows', 'http://127.0.0.1:9/api/v1/workflows/{id}/run', 'http://127.0.0.1:9/zzz'],
  })
  assert.deepEqual(v.endpoints.map(e => e.path), ['/health', '/v1/chat/completions', '/api/v1/workflows', '/api/v1/workflows/{id}/run', '/zzz'])
  assert.deepEqual(v.endpoints.map(e => e.label), ['健康检查', 'OpenAI 兼容对话', '工作流列表', '运行工作流', ''])
})

test('清单：固定顺序、缺的补 0、多出来的类排在后面不丢', () => {
  const chips = m.inventoryChips({ tool: 12, app: 3, zeta: 2, alpha: 1 })
  assert.deepEqual(chips.map(c => c.kind), ['tool', 'skill', 'workflow', 'app', 'agent', 'channel', 'memory', 'alpha', 'zeta'])
  assert.equal(chips[0].label, '工具')
  assert.equal(chips[1].count, 0)
  assert.equal(chips.at(-1).count, 2)
  assert.equal(m.inventoryChips(null).length, 7)
})

test('结论：没开 / 只本机 / 对外', () => {
  assert.match(m.gatewayHeadline(m.normalizeGateway(null)), /没有开启/)
  assert.match(m.gatewayHeadline(m.normalizeGateway({ enabled: true, addr: '127.0.0.1:9' })), /只在本机可达/)
  assert.match(m.gatewayHeadline(m.normalizeGateway({ enabled: true, addr: '0.0.0.0:9' })), /其他机器也能连/)
})
