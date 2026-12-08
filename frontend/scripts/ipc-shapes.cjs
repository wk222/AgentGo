// 契约（contract.ts）声明的“返回/参数的字段”与 Go 真实序列化出来的字段逐个对拍。
//
// 手写 TS 类型最容易悄悄烂掉的地方：Go 改了 json 名或删了字段，前端读到 undefined，没有任何报错。
// 这里只检查 Go 一侧有确定形状（具名 struct / 切片 / map 的值类型）的方法；Go 返回 map[string]any
// 的方法形状在运行时才有，静态无法证明，由 Go 侧的 TestIPCMapReturnKeys 另行覆盖。
const path = require('node:path')
const ts = require('typescript')
const { createProgramFor } = require('./ts-program.cjs')
const { loadManifest } = require('./ipc-callsites.cjs')

const ROOT = path.resolve(__dirname, '../..')
// Reply<T> 包装带来的统一字段：Go 直接返回 struct 时这些不存在（见 findings 里的 reply-envelope）
const ENVELOPE = new Set(['success', 'error'])

function loadContract() {
  const cfgPath = path.join(ROOT, 'frontend/tsconfig.json')
  const program = createProgramFor(cfgPath)
  const checker = program.getTypeChecker()
  const sf = program.getSourceFile(path.join(ROOT, 'frontend/src/shared/ipc/contract.ts'))
  let iface
  ts.forEachChild(sf, n => { if (ts.isInterfaceDeclaration(n) && n.name.text === 'IpcContract') iface = n })
  const type = checker.getTypeAtLocation(iface.name)
  const methods = new Map()
  for (const prop of checker.getPropertiesOfType(type)) {
    const mt = checker.getTypeOfSymbolAtLocation(prop, iface)
    const args = checker.getPropertyOfType(mt, 'args')
    const ret = checker.getPropertyOfType(mt, 'ret')
    const argsT = checker.getTypeOfSymbolAtLocation(args, iface)
    methods.set(prop.name, {
      args: checker.getTypeArguments(argsT),
      ret: checker.getTypeOfSymbolAtLocation(ret, iface),
    })
  }
  return { checker, methods }
}

// 把 TS 类型摊成“可能出现的对象类型”列表（去掉数组外壳、展开联合）。
function objectsOf(checker, type, depth = 0) {
  if (!type || depth > 3) return []
  if (type.isUnion()) return type.types.flatMap(t => objectsOf(checker, t, depth + 1))
  if (checker.isArrayType(type)) return objectsOf(checker, checker.getTypeArguments(type)[0], depth + 1)
  if (type.flags & ts.TypeFlags.Object || type.isIntersection()) {
    if (checker.getSignaturesOfType(type, ts.SignatureKind.Call).length) return []
    return [type]
  }
  return []
}

function goObject(shape) {
  if (!shape || typeof shape === 'string') return null
  if (shape.kind === 'array') return goObject(shape.elem)
  if (shape.kind === 'object') return shape
  return null // map / any：形状未知
}

// 比较一个 TS 对象类型与 Go 对象形状；返回问题文本数组。
const STATS = { methods: 0, props: 0, mapMethods: 0, mapProps: 0 }

function compare(checker, tsType, goShape, where, out, depth = 0) {
  const go = goObject(goShape)
  if (!go || depth > 3) return
  const goFields = new Map(go.fields.map(f => [f.name, f]))
  for (const obj of objectsOf(checker, tsType)) {
    for (const p of checker.getPropertiesOfType(obj)) {
      STATS.props++
      if (!goFields.has(p.name)) {
        out.push({ kind: ENVELOPE.has(p.name) ? 'reply-envelope' : 'ts-only', where: where + '.' + p.name, msg: 'TS 读 ' + p.name + '，Go 的 ' + go.name + ' 不会发这个字段' })
        continue
      }
      const decl = p.valueDeclaration || (p.declarations && p.declarations[0])
      const pt = decl ? checker.getTypeOfSymbolAtLocation(p, decl) : null
      if (pt) compare(checker, pt, goFields.get(p.name).shape, where + '.' + p.name, out, depth + 1)
    }
  }
}

// Go 返回 map[string]any 的方法：TS 读的每个 key 都必须在 Go 方法体（及同包辅助函数）里出现过。
function compareMapKeys(checker, tsType, mapKeys, name, out) {
  const known = new Set(mapKeys)
  STATS.mapMethods++
  for (const obj of objectsOf(checker, tsType)) {
    for (const p of checker.getPropertiesOfType(obj)) {
      STATS.mapProps++
      if (!ENVELOPE.has(p.name) && !known.has(p.name)) out.push({ kind: 'map-key-unseen', where: name + ' 返回.' + p.name, msg: 'TS 读 ' + p.name + '，Go 方法体里从没出现过这个 key' })
    }
  }
}

function analyzeShapes() {
  const manifest = loadManifest()
  const { checker, methods } = loadContract()
  const findings = []
  for (const [name, c] of methods) {
    const m = manifest.get(name)
    if (!m) { findings.push({ kind: 'no-go', where: name, msg: '契约里有，Go 没有' }); continue }
    if (m.returns) { STATS.methods++; compare(checker, c.ret, m.returns, name + ' 返回', findings) }
    if (m.mapKeys) compareMapKeys(checker, c.ret, m.mapKeys, name, findings)
    c.args.forEach((a, i) => compare(checker, a, m.params[i], name + ' 参数#' + (i + 1), findings))
  }
  return findings
}

module.exports = { analyzeShapes, compare, STATS }

if (require.main === module) {
  const f = analyzeShapes()
  const by = {}
  for (const x of f) (by[x.kind] ||= []).push(x)
  for (const k of Object.keys(by)) {
    console.log('== ' + k + ' (' + by[k].length + ')')
    for (const x of by[k]) console.log('  ' + x.where + '  ' + x.msg)
  }
  console.log('结构化返回：' + STATS.methods + ' 个方法 / ' + STATS.props + ' 个 TS 属性；map 返回：' + STATS.mapMethods + ' 个方法 / ' + STATS.mapProps + ' 个 TS 属性；' + (f.length ? f.length + ' 处不符' : '无不符'))
}
