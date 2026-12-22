const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { analyze, analyzeProject, loadJsonParams, check, fromPlain, STATS } = require('./ipc-json.cjs')

// 清单里登记了、但前端目前没有调用点的 JSON 参数。必须写原因；一旦有了调用点，这条豁免会因“多余”而报错。
const NO_CALLER = {
  'RunSwarm.agentIDsJSON': '前端只用 StartSwarmTask（后台任务版），同步版 RunSwarm 目前无人调用',
  'CallInnerAppAPI.payloadJSON': '前端只用带会话 nonce 的 CallInnerAppSessionAPI；无 nonce 的旧入口只留在 mock 里',
}

test('manifest exports every JSON-in-string parameter with a Go-derived schema', () => {
  const by = loadJsonParams()
  assert.ok(by.size >= 8, 'jsonParams too small: ' + by.size)
  const sub = by.get('UpsertSubagent')[0]
  assert.equal(sub.param, 'defJSON')
  assert.equal(sub.index, 0)
  assert.deepEqual(Object.keys(sub.schema.fields).sort(), ['action', 'app', 'args', 'created_at', 'enabled', 'id', 'kind', 'model_hint', 'name', 'role', 'system_prompt', 'tool', 'updated_at'])
  assert.equal(by.get('ExtensionVersions')[0].index, 1, 'ctx 不算 JS 参数：payload 是第 2 个')
  assert.equal(by.get('ResolveA2UIInteraction')[0].schema, undefined, '自由格式没有 schema')
})

test('every real call site sends only keys the Go decoder knows', () => {
  const findings = analyze()
  assert.deepEqual(findings.filter(f => f.level === 'error').map(f => f.where + ' ' + f.method + '.' + f.param + ' ' + f.msg), [])
  assert.deepEqual(findings.filter(f => f.level === 'unverifiable').map(f => f.where + ' ' + f.method + '.' + f.param + ' ' + f.msg), [], '新的解析不出结构的调用点：改成 JSON.stringify(字面量/具名对象)，或在此登记原因')
  // 分析器不能变瞎：真实调用点和 key 的数量要在预期范围内
  assert.ok(STATS.sites >= 14, 'call sites found: ' + STATS.sites)
  assert.ok(STATS.keys >= 100, 'keys checked: ' + STATS.keys)
})

test('every registered JSON parameter either has a call site or an explained exemption', () => {
  const by = loadJsonParams()
  const seen = new Set()
  const root = path.resolve(__dirname, '../..')
  const files = []
  const walk = d => { for (const e of fs.readdirSync(d, { withFileTypes: true })) { if (e.name === 'node_modules' || e.name === 'dist') continue; const p = path.join(d, e.name); e.isDirectory() ? walk(p) : /\.(ts|tsx)$/.test(e.name) && files.push(p) } }
  walk(path.join(root, 'frontend/src')); walk(path.join(root, 'products/mate/frontend/src'))
  const text = files.filter(f => !/[\\/]mock[\\/]/.test(f)).map(f => fs.readFileSync(f, 'utf8')).join('\n')
  for (const [m, specs] of by) for (const s of specs) {
    const key = m + '.' + s.param
    const called = new RegExp("['\"]" + m + "['\"]").test(text)
    if (!called && !NO_CALLER[key]) assert.fail(key + ' 前端没有任何调用点：登记到 NO_CALLER 并写原因，或从 Go 的 jsonStringParams 里删掉')
    if (called && NO_CALLER[key]) assert.fail(key + ' 现在有调用点了，NO_CALLER 里的豁免已过期，删掉它')
    seen.add(key)
  }
  for (const key of Object.keys(NO_CALLER)) assert.ok(seen.has(key), 'NO_CALLER 里的 ' + key + ' 已不在清单里')
})

test('check(): case-insensitive like encoding/json, recurses into arrays / maps, stops at any', () => {
  const schema = {
    kind: 'object', name: 'T', fields: {
      system_prompt: { kind: 'scalar', name: 'string' },
      list: { kind: 'array', elem: { kind: 'object', name: 'I', fields: { deep: { kind: 'scalar' } } } },
      dict: { kind: 'map', elem: { kind: 'object', name: 'I', fields: { deep: { kind: 'scalar' } } } },
      free: { kind: 'any' },
    },
  }
  const run = v => { const out = []; check(fromPlain(v), schema, '$', r => out.push(r.path)); return out }
  assert.deepEqual(run({ SYSTEM_PROMPT: 'x', free: { anything: [1, { goes: 1 }] } }), [])
  assert.deepEqual(run({ list: [{ deep: 1 }, { deep: 2 }], dict: { a: { deep: 1 } } }), [])
  assert.deepEqual(run({ systemPrompt: 'x' }), ['$.systemPrompt'])
  assert.deepEqual(run({ list: [{ deepp: 1 }] }), ['$.list[].deepp'])
  assert.deepEqual(run({ dict: { a: { deepp: 1 } } }), ['$.dict{a}.deepp'])
  assert.deepEqual(run([1, 2]), ['$'], '数组给对象')
  assert.deepEqual(run({ list: { deep: 1 } }), ['$.list'], '对象给数组')
  assert.deepEqual(run({ system_prompt: { a: 1 } }), ['$.system_prompt'], '对象给标量')
  assert.deepEqual(run({ nothing: null }), ['$.nothing'], '即使值是 null，未知 key 也要报')
})

// 变异：故意写坏的载荷必须被抓住——否则上面的“全绿”什么都不证明。
test('analyzer catches typos through literals, variables, assignments, function returns, spreads and declared types', () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ipc-json-'))
  try {
    fs.mkdirSync(path.join(dir, 'src'))
    fs.writeFileSync(path.join(dir, 'tsconfig.json'), JSON.stringify({ compilerOptions: { target: 'ES2020', strict: false, noEmit: true, lib: ['ES2020'] }, include: ['src/**/*.ts'] }))
    const probes = [
      ["declare function wailsCall(m: string, ...a: any[]): Promise<any>", 'decl'],
      ["declare function other(m: string, x: string): void; declare const cond: boolean; declare const ids: string[]", 'decl'],
      ["wailsCall('UpsertSubagent', JSON.stringify({ id: 'a', system_prompt: 'x', Name: 'n' }))", 'ok'],
      ["wailsCall('UpsertSubagent', JSON.stringify({ id: 'a', systemPrompt: 'x' }))", 'error:$.systemPrompt'],
      ["const p: Record<string, unknown> = { id: 'a' }; p.nmae = 'x'; wailsCall('UpsertSubagent', JSON.stringify(p))", 'error:$.nmae'],
      ["const q: Record<string, unknown> = { id: 'a' }; q['rol'] = 'x'; wailsCall('UpsertSubagent', JSON.stringify(q))", 'error:$.rol'],
      ["function mk() { const body = { id: 'a', rolee: 'x' }; return JSON.stringify(body) }; wailsCall('UpsertSubagent', mk())", 'error:$.rolee'],
      ["function bp() { const patch: Record<string, unknown> = { id: '1' }; patch.contnet = 'x'; return { changed: [], json: JSON.stringify(patch) } }; const pp = bp(); wailsCall('UpdateMemory', pp.json)", 'error:$.contnet'],
      ["function bq() { const patch: Record<string, unknown> = { id: '1' }; patch.content = 'x'; return { changed: [], json: JSON.stringify(patch) } }; const pq = bq(); wailsCall('UpdateMemory', pq.json)", 'ok'],
      ["interface Dto { id: string; role: string; bogus: number }; declare const dto: Dto; wailsCall('UpsertSubagent', JSON.stringify(dto))", 'error:$.bogus'],
      ["wailsCall('UpsertSubagent', JSON.stringify([1, 2]))", 'error:$'],
      ["wailsCall('StartSwarmTask', 's', 't', JSON.stringify(ids))", 'ok'],
      ["wailsCall('StartSwarmTask', 's', 't', JSON.stringify({ a: 1 }))", 'error:$'],
      ["wailsCall('StartSwarmTask', 's', 't', ids.join(','))", 'unverifiable'],
      ["wailsCall('UpsertSubagent', '{\"id\":\"a\",\"nmae\":\"x\"}')", 'error:$.nmae'],
      ["wailsCall('UpsertSubagent', '{\"id\":\"a\"}')", 'ok'],
      ["wailsCall('SaveWorkflowFlowgram', 'w', JSON.stringify({ nodes: [{ id: 'n', type: 'start', meta: { position: { x: 1, yy: 2 } } }], edges: [] }))", 'error:$.nodes[].meta.position.yy'],
      ["wailsCall('SaveWorkflowFlowgram', 'w', JSON.stringify({ nodes: [{ id: 'n', type: 'start', meta: { position: { x: 1, y: 2 } }, data: { anything: 1 } }], edges: [{ sourceNodeID: 'a', targetNodeID: 'b' }] }))", 'ok'],
      ["const base = { id: 'a' }; wailsCall('UpsertSubagent', JSON.stringify({ ...base, nmae: 'x' }))", 'error:$.nmae'],
      ["wailsCall('UpsertSubagent', JSON.stringify(cond ? { id: 'a' } : { idd: 'b' }))", 'error:$.idd'],
      ["wailsCall('ResolveA2UIInteraction', 'i', 'a', JSON.stringify({ whatever: 1 }))", 'ok'],
      ["other('UpsertSubagent', 'not json at all')", 'ok'],
    ]
    fs.writeFileSync(path.join(dir, 'src', 'probe.ts'), probes.map(p => p[0]).join('\n') + '\n')
    const got = analyzeProject({ tsconfig: 'tsconfig.json', src: ['src'] }, loadJsonParams(), dir)
    probes.forEach(([code, expect], i) => {
      if (expect === 'decl') return
      const here = got.filter(f => f.where === 'src/probe.ts:' + (i + 1))
      if (expect === 'ok') assert.deepEqual(here, [], 'false positive: ' + code)
      else if (expect === 'unverifiable') assert.ok(here.some(f => f.level === 'unverifiable'), 'missed unverifiable: ' + code + ' got ' + JSON.stringify(here))
      else {
        const want = expect.slice('error:'.length)
        assert.ok(here.some(f => f.level === 'error' && f.path === want), 'missed ' + want + ' in: ' + code + ' got ' + JSON.stringify(here))
        assert.equal(here.filter(f => f.level === 'error').length, 1, 'extra findings in: ' + code + ' got ' + JSON.stringify(here))
      }
    })
  } finally { fs.rmSync(dir, { recursive: true, force: true }) }
})
