// 静态审计所有 IPC 调用点：每个 wailsCall* / extensionCall 的方法名、实参个数、实参类型，
// 都对着 Go 导出的真实签名清单（src/shared/ipc/ipc-manifest.json）逐个核对。
//
// 为什么要有它：wailsCall 的 TS 重载只约束“方法名在契约里”的调用；wailsCallRaw / extensionCall
// 是松类型入口，传 any 的实参也能过 tsc。Wails 绑定层要求实参个数与类型严格对上，对不上只在运行时炸
// （could not parse argument #N / expects N arguments），所以必须在构建期把它们都找出来。
const fs = require('node:fs')
const path = require('node:path')
const ts = require('typescript')
const { createProgramFor } = require('./ts-program.cjs')

const ROOT = path.resolve(__dirname, '../..')
const MANIFEST = path.join(ROOT, 'frontend/src/shared/ipc/ipc-manifest.json')
// 项目：各自的 tsconfig（解析路径别名），只审计位于 srcDirs 下的源文件。
const PROJECTS = [
  { tsconfig: 'frontend/tsconfig.json', src: ['frontend/src'] },
  { tsconfig: 'products/mate/frontend/tsconfig.json', src: ['products/mate/frontend/src'] },
]
// callee 名 -> 方法名之后要跳过的实参个数（超时参数）
const CALLEES = { wailsCall: 0, wailsCallRaw: 0, wailsCallUrgent: 1, wailsCallWithTimeout: 1, extensionCall: 1 }
// 间接入口：transport.call('X', ...) / call('X') 这类把 wailsCallRaw 当函数传进去的包装。只在首参是清单里的方法名时才算 IPC 调用。
const INDIRECT = 'call'

function loadManifest() {
  const m = JSON.parse(fs.readFileSync(MANIFEST, 'utf8'))
  return new Map(m.methods.map(x => [x.name, x]))
}

function calleeName(expr) {
  if (ts.isIdentifier(expr)) return expr.text
  if (ts.isPropertyAccessExpression(expr)) return expr.name.text
  return ''
}

// TS 类型 -> 粗粒度的线上种类。'any' 表示无法验证。
function kindOfType(checker, type) {
  if (type.flags & ts.TypeFlags.Any || type.flags & ts.TypeFlags.Unknown) return ['any']
  if (type.isUnion()) {
    const set = new Set()
    for (const t of type.types) for (const k of kindOfType(checker, t)) set.add(k)
    return [...set]
  }
  if (type.isIntersection()) return ['object']
  const f = type.flags
  if (f & (ts.TypeFlags.StringLike)) return ['string']
  if (f & (ts.TypeFlags.NumberLike | ts.TypeFlags.BigIntLike)) return ['number']
  if (f & ts.TypeFlags.BooleanLike) return ['boolean']
  if (f & (ts.TypeFlags.Undefined | ts.TypeFlags.Null | ts.TypeFlags.Void | ts.TypeFlags.Never)) return ['nullish']
  if (checker.isArrayType(type) || checker.isTupleType(type)) return ['array']
  if (f & ts.TypeFlags.Object || f & ts.TypeFlags.NonPrimitive) return ['object']
  if (f & ts.TypeFlags.TypeParameter) return ['any']
  return ['any']
}

function shapeKind(shape) {
  if (typeof shape === 'string') return shape
  return shape.kind // array | map | object
}

// 某个 TS 种类能否被 Go 形状接收；nullish 总是可以（JSON null 对 Go 是空操作）。
function accepts(shape, tsKind) {
  if (tsKind === 'nullish') return true
  const k = shapeKind(shape)
  switch (k) {
    case 'string': case 'bytes': return tsKind === 'string'
    case 'int': case 'float': return tsKind === 'number'
    case 'bool': return tsKind === 'boolean'
    case 'array': return tsKind === 'array'
    case 'map': case 'object': return tsKind === 'object'
    case 'any': return true
  }
  return true
}

function describe(shape) {
  const k = shapeKind(shape)
  return typeof shape === 'string' ? k : k + (shape.name ? '(' + shape.name + ')' : '')
}

const STATS = { sites: 0, byCallee: {} }

function analyzeProject(proj, manifest, root = ROOT) {
  const cfgPath = path.join(root, proj.tsconfig)
  const program = createProgramFor(cfgPath)
  const checker = program.getTypeChecker()
  const srcRoots = proj.src.map(s => path.join(root, s) + path.sep)
  const sites = []
  for (const sf of program.getSourceFiles()) {
    const fp = path.normalize(sf.fileName)
    if (!srcRoots.some(r => fp.startsWith(r))) continue
    const visit = node => {
      if (ts.isCallExpression(node)) {
        const name = calleeName(node.expression)
        if (name === INDIRECT && node.arguments.length && ts.isStringLiteralLike(node.arguments[0]) && manifest.has(node.arguments[0].text)) {
          STATS.sites++; STATS.byCallee.indirect = (STATS.byCallee.indirect || 0) + 1
          sites.push(auditCall(node, 'wailsCallRaw', sf, checker, manifest, root))
        } else if (Object.hasOwn(CALLEES, name)) {
          STATS.sites++; STATS.byCallee[name] = (STATS.byCallee[name] || 0) + 1
          sites.push(auditCall(node, name, sf, checker, manifest, root))
        }
      }
      ts.forEachChild(node, visit)
    }
    visit(sf)
  }
  return sites.flat()
}

function auditCall(node, callee, sf, checker, manifest, root) {
  const rel = path.relative(root, sf.fileName).replace(/\\/g, '/')
  const { line } = sf.getLineAndCharacterOfPosition(node.getStart())
  const where = rel + ':' + (line + 1)
  const out = []
  const args = node.arguments
  if (!args.length) return out
  // 方法名：字面量，或类型是字符串字面量联合。
  const methods = []
  const a0 = args[0]
  if (ts.isStringLiteralLike(a0)) methods.push(a0.text)
  else {
    const t = checker.getTypeAtLocation(a0)
    const parts = t.isUnion() ? t.types : [t]
    for (const p of parts) if (p.isStringLiteral()) methods.push(p.value)
    if (!methods.length || parts.some(p => !p.isStringLiteral())) {
      out.push({ level: 'dynamic', where, callee, msg: '方法名不是字面量，无法静态核对' })
      if (!methods.length) return out
    }
  }
  const rest = [...args].slice(1 + CALLEES[callee])
  const spread = rest.some(a => ts.isSpreadElement(a))
  for (const method of methods) {
    const m = manifest.get(method)
    if (!m) { out.push({ level: 'error', where, callee, method, msg: 'Go 的 AppService 没有这个方法' }); continue }
    if (!spread && rest.length !== m.params.length) {
      out.push({ level: 'error', where, callee, method, msg: '实参个数 ' + rest.length + '，Go 要 ' + m.params.length })
      continue
    }
    if (spread) { out.push({ level: 'unverifiable', where, callee, method, msg: '含展开实参（...），个数无法核对' }); continue }
    rest.forEach((a, i) => {
      const kinds = kindOfType(checker, checker.getTypeAtLocation(a))
      const shape = m.params[i]
      if (kinds.includes('any')) {
        if (shapeKind(shape) !== 'any') out.push({ level: 'unverifiable', where, callee, method, msg: '第 ' + (i + 1) + ' 个实参类型是 any，Go 要 ' + describe(shape) })
        return
      }
      const bad = kinds.filter(k => !accepts(shape, k))
      if (bad.length) out.push({ level: 'error', where, callee, method, msg: '第 ' + (i + 1) + ' 个实参是 ' + bad.join('|') + '，Go 要 ' + describe(shape) })
    })
  }
  return out
}

function analyze() {
  const manifest = loadManifest()
  const findings = PROJECTS.flatMap(p => analyzeProject(p, manifest))
  // 去重（同一文件可能被多个项目收录）
  const seen = new Set()
  return findings.filter(f => { const k = f.where + f.callee + f.method + f.msg; if (seen.has(k)) return false; seen.add(k); return true })
}

module.exports = { analyze, analyzeProject, loadManifest, STATS, CALLEES, INDIRECT, calleeName, PROJECTS }

if (require.main === module) {
  const fs2 = analyze()
  const by = {}
  for (const f of fs2) (by[f.level] ||= []).push(f)
  console.log('审计调用点 ' + STATS.sites + ' 个：' + JSON.stringify(STATS.byCallee))
  for (const lvl of ['error', 'dynamic', 'unverifiable']) {
    const list = by[lvl] || []
    console.log('== ' + lvl + ' (' + list.length + ')')
    for (const f of list) console.log('  ' + f.where + '  ' + (f.method || '') + '  ' + f.msg)
  }
}
