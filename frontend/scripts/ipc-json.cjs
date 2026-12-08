// “字符串里装 JSON”的 IPC 参数（例如 UpsertSubagent(defJSON)）：Wails 只看到 string，个数、类型都对得上，
// 真正的结构在字符串里，Go 用 json.Unmarshal 解——前端拼错 key（system_prompt 写成 systemPrompt）不会报错，
// 只是那个字段悄悄丢了。
//
// Go 侧把每个这样的参数的解码目标类型按 encoding/json 的规则导出成 schema，放在清单的 jsonParams；
// 这里在 TS 里把实参“求值”成一棵形状树（对象字面量、变量初值、ident.prop = … 的补充、函数返回值、
// JSON.stringify(X)、类型声明兜底），再逐层对 Go 的 schema 检查：前端发了 Go 不认识的 key 就是漂移。
//
// 只能验证 key 与种类，验证不了取值；解析不出结构的调用点记为 unverifiable，必须逐条登记原因。
const fs = require('node:fs')
const path = require('node:path')
const ts = require('typescript')
const { createProgramFor } = require('./ts-program.cjs')
const { CALLEES, INDIRECT, calleeName, PROJECTS } = require('./ipc-callsites.cjs')

const ROOT = path.resolve(__dirname, '../..')
const MANIFEST = path.join(ROOT, 'frontend/src/shared/ipc/ipc-manifest.json')

const UNKNOWN = { t: 'unknown' }
const LEAF = { t: 'leaf' }
const NIL = { t: 'nil' }
const MAX_DEPTH = 8

const STATS = { sites: 0, free: 0, keys: 0, unverifiable: 0 }

function loadJsonParams() {
  const m = JSON.parse(fs.readFileSync(MANIFEST, 'utf8'))
  const by = new Map()
  for (const j of m.jsonParams) {
    if (!by.has(j.method)) by.set(j.method, [])
    by.get(j.method).push(j)
  }
  return by
}

// ---------- 形状树 ----------
// object: {t:'object', props: Map<key, shape>, open}   open=还可能有我们没看见的 key（展开 / 计算属性）
// array:  {t:'array', elem}                              json: {t:'json', of}  = JSON.stringify(of) 的结果
// leaf:   {t:'leaf', lit?}                               nil / unknown
function mergeShapes(a, b) {
  if (!a) return b
  if (!b) return a
  if (a.t === 'nil') return b
  if (b.t === 'nil') return a
  if (a.t !== b.t) return UNKNOWN // 种类不同：宁可不验证，也不误报
  switch (a.t) {
    case 'object': {
      const props = new Map(a.props)
      for (const [k, v] of b.props) props.set(k, props.has(k) ? mergeShapes(props.get(k), v) : v)
      return { t: 'object', props, open: a.open || b.open }
    }
    case 'array': return { t: 'array', elem: mergeShapes(a.elem, b.elem) }
    case 'json': return { t: 'json', of: mergeShapes(a.of, b.of) }
    case 'leaf': return a.lit !== undefined && a.lit === b.lit ? a : LEAF
  }
  return a
}

function fromPlain(v) {
  if (v === null) return NIL
  if (Array.isArray(v)) return { t: 'array', elem: v.reduce((acc, x) => mergeShapes(acc, fromPlain(x)), null) }
  if (typeof v === 'object') return { t: 'object', props: new Map(Object.entries(v).map(([k, x]) => [k, fromPlain(x)])), open: false }
  return LEAF
}

// ---------- TS 辅助 ----------
function skipWrappers(e) {
  while (e && (ts.isParenthesizedExpression(e) || ts.isAsExpression(e) || ts.isNonNullExpression(e) || ts.isTypeAssertionExpression(e) || (ts.isSatisfiesExpression && ts.isSatisfiesExpression(e)))) e = e.expression
  return e
}

function declOf(checker, id) {
  let sym = checker.getSymbolAtLocation(id)
  if (!sym) return null
  if (sym.flags & ts.SymbolFlags.Alias) sym = checker.getAliasedSymbol(sym)
  return sym.valueDeclaration || (sym.declarations && sym.declarations[0]) || null
}

function propName(n) {
  if (ts.isIdentifier(n) || ts.isStringLiteralLike(n) || ts.isNumericLiteral(n)) return n.text
  if (ts.isComputedPropertyName(n) && ts.isStringLiteralLike(n.expression)) return n.expression.text
  return null
}

function returnsOf(fn) {
  if (ts.isArrowFunction(fn) && !ts.isBlock(fn.body)) return [fn.body]
  const out = []
  const visit = n => {
    if (n !== fn && ts.isFunctionLike(n)) return // 不进入嵌套函数
    if (ts.isReturnStatement(n) && n.expression) out.push(n.expression)
    ts.forEachChild(n, visit)
  }
  if (fn.body) visit(fn.body)
  return out
}

// 声明类型兜底：拿不到字面量时，用 TS 声明的属性集合当“可能发出的 key”。
function typeShape(checker, type, depth) {
  if (depth <= 0) return UNKNOWN
  type = checker.getNonNullableType(type)
  const f = type.flags
  if (f & (ts.TypeFlags.Any | ts.TypeFlags.Unknown)) return UNKNOWN
  if (type.isUnion()) return type.types.reduce((acc, t) => mergeShapes(acc, typeShape(checker, t, depth)), null) || UNKNOWN
  if (f & (ts.TypeFlags.StringLike | ts.TypeFlags.NumberLike | ts.TypeFlags.BooleanLike | ts.TypeFlags.BigIntLike)) return LEAF
  if (checker.isArrayType(type)) {
    const el = checker.getTypeArguments(type)[0]
    return { t: 'array', elem: el ? typeShape(checker, el, depth - 1) : null }
  }
  if (f & ts.TypeFlags.Object) {
    if (checker.getIndexInfosOfType(type).length) return UNKNOWN // Record<string, X>：key 不固定
    if (checker.getSignaturesOfType(type, ts.SignatureKind.Call).length) return UNKNOWN
    if (checker.getPropertyOfType(type, 'then')) return UNKNOWN // Promise 之类：值还没 await，不是载荷
    const props = new Map()
    for (const p of checker.getPropertiesOfType(type)) {
      if (p.name.startsWith('__@')) continue // Symbol 键（Symbol.toStringTag 等）不会被序列化
      const decl = p.valueDeclaration || (p.declarations && p.declarations[0])
      if (decl && (ts.isMethodDeclaration(decl) || ts.isMethodSignature(decl))) continue
      const pt = decl ? checker.getTypeOfSymbolAtLocation(p, decl) : null
      props.set(p.name, pt ? typeShape(checker, pt, depth - 1) : UNKNOWN)
    }
    if (!props.size) return UNKNOWN
    return { t: 'object', props, open: false, fromType: true }
  }
  return UNKNOWN
}

// ---------- 求值 ----------
function valueShape(ctx, e, depth, seen) {
  if (depth <= 0) return UNKNOWN
  e = skipWrappers(e)
  const { checker } = ctx
  let s
  if (ts.isObjectLiteralExpression(e)) return objectShape(ctx, e, depth, seen)
  if (ts.isArrayLiteralExpression(e)) {
    let el = null
    for (const x of e.elements) el = mergeShapes(el, ts.isSpreadElement(x) ? UNKNOWN : valueShape(ctx, x, depth - 1, seen))
    return { t: 'array', elem: el }
  }
  if (ts.isStringLiteralLike(e)) return { t: 'leaf', lit: e.text }
  if (ts.isNumericLiteral(e) || e.kind === ts.SyntaxKind.TrueKeyword || e.kind === ts.SyntaxKind.FalseKeyword || ts.isTemplateExpression(e) || ts.isTypeOfExpression(e)) return LEAF
  if (e.kind === ts.SyntaxKind.NullKeyword) return NIL
  if (ts.isPrefixUnaryExpression(e) || ts.isVoidExpression(e)) return LEAF
  if (ts.isBinaryExpression(e)) {
    const k = e.operatorToken.kind
    if (k === ts.SyntaxKind.BarBarToken || k === ts.SyntaxKind.QuestionQuestionToken || k === ts.SyntaxKind.AmpersandAmpersandToken)
      return mergeShapes(valueShape(ctx, e.left, depth - 1, seen), valueShape(ctx, e.right, depth - 1, seen))
    if (k === ts.SyntaxKind.EqualsToken) return valueShape(ctx, e.right, depth - 1, seen)
    return LEAF
  }
  if (ts.isConditionalExpression(e)) return mergeShapes(valueShape(ctx, e.whenTrue, depth - 1, seen), valueShape(ctx, e.whenFalse, depth - 1, seen))
  if (ts.isAwaitExpression(e)) s = valueShape(ctx, e.expression, depth - 1, seen)
  else if (ts.isIdentifier(e)) {
    if (e.text === 'undefined') return NIL
    s = identShape(ctx, e, depth, seen)
  } else if (ts.isCallExpression(e)) s = callShape(ctx, e, depth, seen)
  else if (ts.isPropertyAccessExpression(e) || ts.isElementAccessExpression(e)) s = propShape(ctx, e, depth, seen)
  else s = UNKNOWN
  if (!s || s.t === 'unknown') return typeShape(checker, checker.getTypeAtLocation(e), 4)
  return s
}

function objectShape(ctx, lit, depth, seen) {
  const props = new Map()
  let open = false
  for (const p of lit.properties) {
    if (ts.isPropertyAssignment(p)) {
      const k = propName(p.name)
      if (k === null) { open = true; continue }
      props.set(k, valueShape(ctx, p.initializer, depth - 1, seen))
    } else if (ts.isShorthandPropertyAssignment(p)) {
      props.set(p.name.text, typeShape(ctx.checker, ctx.checker.getTypeAtLocation(p.name), 4))
    } else if (ts.isSpreadAssignment(p)) {
      const sp = valueShape(ctx, p.expression, depth - 1, seen)
      if (sp.t === 'object') { for (const [k, v] of sp.props) props.set(k, v); open = open || sp.open } else open = true
    } // 方法 / getter：JSON.stringify 不会带出函数
  }
  return { t: 'object', props, open }
}

function identShape(ctx, id, depth, seen) {
  const { checker } = ctx
  const d = declOf(checker, id)
  if (!d || !ts.isVariableDeclaration(d) || !d.initializer || seen.has(d)) return UNKNOWN
  seen.add(d)
  try {
    let s = valueShape(ctx, d.initializer, depth - 1, seen)
    if (s.t === 'object') s = addAssignedProps(ctx, d, id, s, depth, seen)
    return s
  } finally { seen.delete(d) }
}

// const patch = { id }; patch.content = …; patch['modality'] = …  ——这些赋值也是会发出去的 key。
function addAssignedProps(ctx, decl, id, shape, depth, seen) {
  const { checker } = ctx
  const sym = checker.getSymbolAtLocation(id)
  const scope = ts.findAncestor(decl, n => ts.isFunctionLike(n) || ts.isSourceFile(n))
  if (!sym || !scope) return shape
  const props = new Map(shape.props)
  const visit = n => {
    if (ts.isBinaryExpression(n) && n.operatorToken.kind === ts.SyntaxKind.EqualsToken) {
      const l = n.left
      let key = null
      if (ts.isPropertyAccessExpression(l)) key = l.name.text
      else if (ts.isElementAccessExpression(l) && ts.isStringLiteralLike(l.argumentExpression)) key = l.argumentExpression.text
      if (key !== null && ts.isIdentifier(l.expression) && checker.getSymbolAtLocation(l.expression) === sym) props.set(key, valueShape(ctx, n.right, depth - 1, seen))
    }
    ts.forEachChild(n, visit)
  }
  visit(scope)
  return { t: 'object', props, open: shape.open }
}

function callShape(ctx, call, depth, seen) {
  const { checker } = ctx
  const callee = call.expression
  const text = callee.getText()
  if (text === 'JSON.stringify') return call.arguments.length ? { t: 'json', of: valueShape(ctx, call.arguments[0], depth - 1, seen) } : UNKNOWN
  if (text === 'JSON.parse') return UNKNOWN
  if (/^(String|Number|Boolean)$/.test(text)) return LEAF
  const sig = checker.getResolvedSignature(call)
  const d = sig && sig.declaration
  if (!d || !ts.isFunctionLike(d) || !d.body || seen.has(d)) return UNKNOWN
  seen.add(d)
  try {
    let s = null
    for (const r of returnsOf(d)) s = mergeShapes(s, valueShape(ctx, r, depth - 1, seen))
    return s || UNKNOWN
  } finally { seen.delete(d) }
}

function propShape(ctx, pa, depth, seen) {
  const base = valueShape(ctx, pa.expression, depth - 1, seen)
  if (base.t !== 'object') return UNKNOWN
  let key = null
  if (ts.isPropertyAccessExpression(pa)) key = pa.name.text
  else if (ts.isStringLiteralLike(pa.argumentExpression)) key = pa.argumentExpression.text
  if (key === null || !base.props.has(key)) return UNKNOWN
  return base.props.get(key)
}

// 实参 -> 它装的 JSON 的形状
function payloadShape(ctx, arg) {
  const s = valueShape(ctx, arg, MAX_DEPTH, new Set())
  if (s.t === 'json') return s.of
  if (s.t === 'leaf' && typeof s.lit === 'string') {
    try { return fromPlain(JSON.parse(s.lit)) } catch { return UNKNOWN }
  }
  return UNKNOWN
}

function describe(s, depth = 2) {
  if (!s) return 'null'
  if (s.t === 'object') return '{' + [...s.props].map(([k, v]) => depth > 0 && v.t === 'object' ? k + ':' + describe(v, depth - 1) : k).join(',') + (s.open ? ',…' : '') + '}'
  if (s.t === 'array') return '[' + (s.elem ? describe(s.elem, depth - 1) : '') + ']'
  if (s.t === 'json') return 'json(' + describe(s.of, depth) + ')'
  return s.t
}

// ---------- 对 Go schema 检查 ----------
function check(shape, schema, p, report) {
  if (!shape || shape.t === 'unknown' || shape.t === 'nil' || !schema || schema.kind === 'any') return
  const kindName = shape.t === 'json' ? '字符串' : shape.t === 'leaf' ? '标量' : shape.t === 'array' ? '数组' : '对象'
  switch (schema.kind) {
    case 'object': {
      if (shape.t !== 'object') { report({ path: p, msg: p + ': Go 要对象(' + (schema.name || '') + ')，前端给的是' + kindName }); return }
      const lower = new Map(Object.keys(schema.fields || {}).map(k => [k.toLowerCase(), k])) // encoding/json 按不区分大小写匹配
      for (const [k, child] of shape.props) {
        STATS.keys++
        const gk = lower.get(k.toLowerCase())
        if (gk === undefined) report({ path: p + '.' + k, msg: p + '.' + k + ': Go 的 ' + (schema.name || '结构体') + ' 没有这个字段（会被悄悄丢掉）；Go 认的 key：' + Object.keys(schema.fields || {}).join(', ') })
        else check(child, schema.fields[gk], p + '.' + k, report)
      }
      return
    }
    case 'array':
      if (shape.t !== 'array') { report({ path: p, msg: p + ': Go 要数组，前端给的是' + kindName }); return }
      if (shape.elem) check(shape.elem, schema.elem, p + '[]', report)
      return
    case 'map':
      if (shape.t !== 'object') { report({ path: p, msg: p + ': Go 要 map，前端给的是' + kindName }); return }
      for (const [k, child] of shape.props) check(child, schema.elem, p + '{' + k + '}', report)
      return
    case 'scalar':
      if (shape.t === 'object' || shape.t === 'array') report({ path: p, msg: p + ': Go 要标量(' + (schema.name || '') + ')，前端给的是' + kindName })
  }
}

// ---------- 遍历调用点 ----------
function analyzeProject(proj, byMethod, root = ROOT) {
  const cfgPath = path.join(root, proj.tsconfig)
  const program = createProgramFor(cfgPath)
  const checker = program.getTypeChecker()
  const ctx = { checker }
  const srcRoots = proj.src.map(s => path.join(root, s) + path.sep)
  const out = []
  for (const sf of program.getSourceFiles()) {
    if (!srcRoots.some(r => path.normalize(sf.fileName).startsWith(r))) continue
    const rel = path.relative(root, sf.fileName).replace(/\\/g, '/')
    const visit = node => {
      if (ts.isCallExpression(node) && node.arguments.length && ts.isStringLiteralLike(node.arguments[0]) && byMethod.has(node.arguments[0].text)) {
        const name = calleeName(node.expression)
        const skip = Object.hasOwn(CALLEES, name) ? CALLEES[name] : name === INDIRECT ? 0 : -1
        if (skip >= 0) {
          const method = node.arguments[0].text
          const rest = [...node.arguments].slice(1 + skip)
          const { line } = sf.getLineAndCharacterOfPosition(node.getStart())
          for (const spec of byMethod.get(method)) {
            STATS.sites++
            const where = rel + ':' + (line + 1)
            if (!spec.schema) { STATS.free++; continue }
            const a = rest[spec.index]
            if (!a || rest.slice(0, spec.index + 1).some(x => ts.isSpreadElement(x))) { out.push({ level: 'unverifiable', where, method, param: spec.param, msg: '实参缺失或含展开，无法定位 ' + spec.param }); STATS.unverifiable++; continue }
            const shape = payloadShape(ctx, a)
            if (process.env.IPC_JSON_DEBUG) console.log('  [debug] ' + where + ' ' + method + '.' + spec.param + ' => ' + describe(shape))
            if (shape.t === 'unknown') { out.push({ level: 'unverifiable', where, method, param: spec.param, msg: '解析不出 ' + spec.param + ' 的结构：' + a.getText().slice(0, 60) }); STATS.unverifiable++; continue }
            check(shape, spec.schema, '$', r => out.push({ level: 'error', where, method, param: spec.param, path: r.path, msg: r.msg }))
          }
        }
      }
      ts.forEachChild(node, visit)
    }
    visit(sf)
  }
  return out
}

function analyze() {
  const by = loadJsonParams()
  const all = PROJECTS.flatMap(p => analyzeProject(p, by))
  const seen = new Set()
  return all.filter(f => { const k = f.where + f.method + f.param + (f.path || '') + f.msg; if (seen.has(k)) return false; seen.add(k); return true })
}

module.exports = { analyze, analyzeProject, loadJsonParams, check, fromPlain, STATS }

if (require.main === module) {
  const findings = analyze()
  console.log('JSON 参数调用点 ' + STATS.sites + '（自由格式 ' + STATS.free + '），核对 key ' + STATS.keys + ' 个')
  for (const f of findings) console.log(f.level + '  ' + f.where + '  ' + f.method + '.' + f.param + '  ' + f.msg)
}
