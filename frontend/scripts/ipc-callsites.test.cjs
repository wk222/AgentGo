const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { analyze, analyzeProject, loadManifest } = require('./ipc-callsites.cjs')

// 允许的“方法名不是字面量”的调用点：纯转发包装，真正的方法名由它的调用方给出，而调用方走 INDIRECT 规则被审计。
const DYNAMIC_ALLOW = [/^frontend\/src\/stores\/useChat\.ts:\d+$/]

test('manifest comes from Go and covers the whole IPC surface', () => {
  const m = loadManifest()
  assert.ok(m.size >= 300, 'manifest too small: ' + m.size)
  for (const name of ['ResolveApproval', 'ResolveApprovalAsync', 'GetCapabilityInventory', 'ExtensionCall', 'ListExtensions', 'RunEngine']) {
    assert.ok(m.has(name), name + ' missing from manifest')
  }
  // variadic 已被禁止：清单里不应有以 "variadic" 标记的参数；ResolveApproval 的第 4 个参数必须是标量 string
  assert.deepEqual(m.get('ResolveApproval').params, ['string', 'bool', 'string', 'string'])
})

test('every real IPC call site matches the Go signature (count and kind of each argument)', () => {
  const findings = analyze()
  const errors = findings.filter(f => f.level === 'error')
  assert.deepEqual(errors.map(f => f.where + ' ' + f.method + ': ' + f.msg), [])
  // any 类型的实参无法验证：不允许新增（现有的已在调用点用 String() 等收窄）
  const unverifiable = findings.filter(f => f.level === 'unverifiable')
  assert.deepEqual(unverifiable.map(f => f.where + ' ' + f.method + ': ' + f.msg), [])
  const dynamic = findings.filter(f => f.level === 'dynamic' && !DYNAMIC_ALLOW.some(re => re.test(f.where)))
  assert.deepEqual(dynamic.map(f => f.where + ': ' + f.msg), [])
})

// 变异：故意写坏的调用必须被抓住——否则上面的“全绿”什么都不证明。
test('analyzer catches wrong count, wrong kind, unknown method, and unverifiable any', () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ipc-callsites-'))
  try {
    fs.mkdirSync(path.join(dir, 'src'))
    fs.writeFileSync(path.join(dir, 'tsconfig.json'), JSON.stringify({ compilerOptions: { target: 'ES2020', strict: false, noEmit: true, lib: ['ES2020'] }, include: ['src/**/*.ts'] }))
    const lines = [
      "declare function wailsCall(m: string, ...a: any[]): Promise<any>",
      "declare function wailsCallRaw(m: string, ...a: unknown[]): Promise<unknown>",
      "declare function extensionCall<T = unknown>(m: string, t: number, ...a: unknown[]): Promise<T>",
      "declare const anyv: any",
      "declare const num: number",
      "wailsCallRaw('ResolveApproval', 'a', true, '', '')",          // 6  OK
      "wailsCallRaw('ResolveApproval', 'a', true, '')",              // 7  E 个数
      "wailsCallRaw('ResolveApproval', 'a', true, '', [])",          // 8  E 数组给 string（本次事故的反向）
      "wailsCallRaw('ResolveApproval', 'a', 'true', '', '')",        // 9  E string 给 bool
      "wailsCallRaw('NoSuchMethod')",                                // 10 E 方法不存在
      "extensionCall('ExtensionCall', 1000, 'id', 'act', {})",       // 11 E 对象给 string
      "extensionCall('ExtensionCall', 1000, 'id', 'act', '{}')",     // 12 OK
      "wailsCallRaw('ResolveApproval', anyv, true, '', '')",         // 13 U any
      "wailsCallRaw('SearchSessions', 'q', num)",                    // 14 OK
      "wailsCallRaw('SearchSessions', 'q', 'x')",                    // 15 E string 给 int
      "wailsCall('GetCapabilityInventory', 'json', [])",             // 16 E 数组给 bool（旧 variadic 写法）
      "wailsCall('GetCapabilityInventory', 'json')",                 // 17 E 个数
      "const m = 'ResolveApproval' as string; wailsCallRaw(m, 'a')", // 18 D 动态
      "const { toLocaleString } = Math; (1).toLocaleString('en-US')", // 19 不是 IPC：不得误报
    ]
    fs.writeFileSync(path.join(dir, 'src', 'probe.ts'), lines.join('\n') + '\n')
    const got = analyzeProject({ tsconfig: 'tsconfig.json', src: ['src'] }, loadManifest(), dir)
    const at = (n, level) => got.filter(f => f.where === 'src/probe.ts:' + n && f.level === level).length
    for (const n of [6, 12, 14, 19]) assert.equal(got.filter(f => f.where === 'src/probe.ts:' + n).length, 0, 'false positive at line ' + n)
    for (const n of [7, 8, 9, 10, 11, 15, 16, 17]) assert.ok(at(n, 'error') >= 1, 'missed error at line ' + n + ': ' + JSON.stringify(got))
    assert.ok(at(13, 'unverifiable') >= 1, 'missed unverifiable any at line 13')
    assert.ok(at(18, 'dynamic') >= 1, 'missed dynamic at line 18')
  } finally { fs.rmSync(dir, { recursive: true, force: true }) }
})
