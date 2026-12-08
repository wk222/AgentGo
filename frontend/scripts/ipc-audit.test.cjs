const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { analyzeShapes } = require('./ipc-shapes.cjs')
const { analyzeReads } = require('./ipc-reads.cjs')
const { compare } = require('./ipc-shapes.cjs')
const ts = require('typescript')

// 经人工分诊、确认无害的“读了 Go 没发的字段”。每条必须写明原因；新增条目需要同样的分诊。
const READS_ALLOW = {
  'ListExperts.error': '方法恒返回 success:true，错误分支是防御性读取，读到 undefined 无影响',
  'GetWorkspaceInfo.error': '方法恒返回 success:true，同上',
  'RevokeAllPathGrants.error': '方法恒返回 success:true，同上',
  'GenerateDailyBrief.error': '没有简报时返回 success:true+created:false+reason，不会有 error，同上',
  'GetBrowserSettings.error': '方法恒返回 success:true，同上',
  'BuildInnerAppIteratively.app_name': 'Go 经 apps.ToJSONMap(IterativeBuildResult)，key 来自 struct json tag（app_name 存在），静态收集不到',
  'BuildInnerAppIteratively.message': '同上（message 是 IterativeBuildResult 的 json tag）',
}

test('contract return/arg field names exist in the Go wire shape (typed returns)', () => {
  const bad = analyzeShapes().filter(f => f.kind !== 'map-key-unseen' && f.kind !== 'reply-envelope')
  assert.deepEqual(bad.map(f => f.where + ' ' + f.msg), [])
})

test('every field the frontend reads from an IPC reply exists in what Go sends', () => {
  const bad = analyzeReads().filter(f => !READS_ALLOW[f.method + '.' + f.field])
  assert.deepEqual(bad.map(f => f.where + ' ' + f.method + ' 读 .' + f.field), [])
  // 防止白名单烂掉：条目对应的读取必须仍然存在
  const live = new Set(analyzeReads().map(f => f.method + '.' + f.field))
  const stale = Object.keys(READS_ALLOW).filter(k => !live.has(k))
  assert.deepEqual(stale, [], '白名单里有已不再出现的条目，请删除')
})

// 变异：读了 Go 不发的字段必须被抓住。
test('reads analyzer catches typos for var, direct and destructured reads', () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ipc-reads-'))
  try {
    fs.mkdirSync(path.join(dir, 'src'))
    fs.writeFileSync(path.join(dir, 'tsconfig.json'), JSON.stringify({ compilerOptions: { target: 'ES2020', strict: false, noEmit: true, lib: ['ES2020'] }, include: ['src/**/*.ts'] }))
    const lines = [
      "declare function wailsCall(m: string, ...a: any[]): Promise<any>",
      "async function f() {",
      "  const r = await wailsCall('M1')",
      "  r.a; r.success",                                   // 4 OK
      "  r.b",                                              // 5 抓：map 方法体里没有 b
      "  const o = (await wailsCall('M2')).y",               // 6 抓：struct 没有 y
      "  const { x, z } = await wailsCall('M2')",            // 7 z 抓、x OK
      "  const arr = await wailsCall('M3'); arr.length; arr.map(v => v)", // 8 内建成员不算
      "}",
    ]
    fs.writeFileSync(path.join(dir, 'src', 'probe.ts'), lines.join('\n') + '\n')
    const manifest = new Map([
      ['M1', { name: 'M1', params: [], returns: { kind: 'map', elem: 'any' }, mapKeys: ['a', 'success'] }],
      ['M2', { name: 'M2', params: [], returns: { kind: 'object', name: 'S', fields: [{ name: 'x', shape: 'string' }] } }],
      ['M3', { name: 'M3', params: [], returns: { kind: 'array', elem: 'string' } }],
    ])
    const got = analyzeReads(dir, [{ tsconfig: 'tsconfig.json', src: ['src'] }], manifest)
    const keys = got.map(f => f.where.split(':')[1] + ':' + f.method + '.' + f.field).sort()
    assert.deepEqual(keys, ['5:M1.b', '6:M2.y', '7:M2.z'])
  } finally { fs.rmSync(dir, { recursive: true, force: true }) }
})

test('shape comparer flags a TS field Go never sends, nested and through arrays', () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ipc-shapes-'))
  try {
    const file = path.join(dir, 't.ts')
    fs.writeFileSync(file, 'type Inner = { id: string; ghost: string }\ntype T = { name: string; items: Inner[]; extra: number }\n')
    const program = ts.createProgram([file], { noEmit: true, strict: false })
    const checker = program.getTypeChecker()
    let alias
    ts.forEachChild(program.getSourceFile(file), n => { if (ts.isTypeAliasDeclaration(n) && n.name.text === 'T') alias = n })
    const goShape = { kind: 'array', elem: { kind: 'object', name: 'Row', fields: [
      { name: 'name', shape: 'string' },
      { name: 'items', shape: { kind: 'array', elem: { kind: 'object', name: 'It', fields: [{ name: 'id', shape: 'string' }] } } },
    ] } }
    const out = []
    compare(checker, checker.getTypeAtLocation(alias.name), goShape, 'M', out)
    assert.deepEqual(out.map(f => f.where).sort(), ['M.extra', 'M.items.ghost'])
  } finally { fs.rmSync(dir, { recursive: true, force: true }) }
})