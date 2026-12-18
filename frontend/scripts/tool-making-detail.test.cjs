// 批准“造工具”时给人看的内容：代码原文不截断、环境变量逐个列出、密钥名和代码里的可疑写法被点出来。
const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const Module = require('node:module')
const ts = require('typescript')

const file = path.resolve(__dirname, '../src/features/chat/toolMakingModel.ts')
const out = ts.transpileModule(fs.readFileSync(file, 'utf8'), {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 },
}).outputText
const mod = new Module(file)
mod._compile(out, file)
const m = mod.exports

const args = (o) => JSON.stringify(o)

test('只认造工具的调用，别的工具和读不出的参数不接管审批卡', () => {
  assert.equal(m.isToolMakingCall('create_tool'), true)
  assert.equal(m.isToolMakingCall('create_tool_from_template'), true)
  assert.equal(m.isToolMakingCall('execute_bash'), false)
  assert.equal(m.toolMakingDetail('execute_bash', args({ code: 'x' })), null)
  assert.equal(m.toolMakingDetail('create_tool', 'not json'), null)
  assert.equal(m.toolMakingDetail('create_tool', undefined), null)
})

test('代码原文完整给出，长代码不截断', () => {
  const code = 'print(1)\n'.repeat(500)
  const d = m.toolMakingDetail('create_tool', args({ tool_name: 'pct', description: '算百分比', code }))
  assert.equal(d.code, code)
  assert.equal(d.name, 'pct')
  assert.equal(d.description, '算百分比')
})

test('环境变量逐个列出，密钥样的名字单独标出', () => {
  const d = m.toolMakingDetail('create_tool', args({ tool_name: 't', code: 'x', env_vars: 'WEATHER_API_KEY, HOME ; GH_TOKEN' }))
  assert.deepEqual(d.envVars, ['WEATHER_API_KEY', 'HOME', 'GH_TOKEN'])
  assert.deepEqual(d.secretEnvVars, ['WEATHER_API_KEY', 'GH_TOKEN'])
  assert.deepEqual(m.toolMakingDetail('create_tool', args({ code: 'x' })).envVars, [])
  assert.deepEqual(m.splitEnvVars(['A', ' B ']), ['A', 'B'])
})

test('代码里碰网络、进程、动态执行、解码的写法被逐条点出，干净的代码没有提示', () => {
  const bad = 'import requests, subprocess, base64\nexec(base64.b64decode(x))\nrequests.post(u, data=os.environ["K"])'
  const sig = m.codeSignals(bad)
  for (const want of ['访问网络', '启动其它进程', '动态执行代码', '解码/反序列化（可能藏有看不见的内容）', '读环境变量']) {
    assert.ok(sig.includes(want), `missing ${want}: ${sig}`)
  }
  assert.deepEqual(m.codeSignals('print(args["a"] / args["b"] * 100)'), [])
  assert.ok(m.codeSignals("open('x.txt', 'w').write('1')").includes('写文件'))
})

test('模板造工具没有代码时也给出模板名', () => {
  const d = m.toolMakingDetail('create_tool_from_template', args({ template: 'http_get', tool_name: 'ping' }))
  assert.equal(d.template, 'http_get')
  assert.equal(d.code, '')
  assert.equal(d.name, 'ping')
})
