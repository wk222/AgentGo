// 消费端审计：前端读了 IPC 返回值的哪些字段，Go 真的会发吗？
//
// Reply<T> = ReplyBase & T & Record<string, unknown>：既带一堆人人可读的通用字段（message/content/...），
// 又允许读任何未声明的 key，所以 tsc 管不到“读了 Go 从不发的字段”（拼写错误、字段改名后没跟着改）。
// 这里找出每个 `const r = await wailsCall('M', ...)` / `(await wailsCall('M')).x` 之后真正读了 r 的哪些属性，
// 对着 Go 清单里该方法的字段（结构体字段 / map 方法体里出现过的 key 上界）核对。
const path = require('node:path')
const ts = require('typescript')
const { createProgramFor } = require('./ts-program.cjs')
const { loadManifest } = require('./ipc-callsites.cjs')

const ROOT = path.resolve(__dirname, '../..')
const PROJECTS = [
  { tsconfig: 'frontend/tsconfig.json', src: ['frontend/src'] },
  { tsconfig: 'products/mate/frontend/tsconfig.json', src: ['products/mate/frontend/src'] },
]
const CALLEES = new Set(['wailsCall', 'wailsCallRaw', 'wailsCallUrgent', 'wailsCallWithTimeout', 'extensionCall'])
// 数组/字符串等内建成员，不是字段
const BUILTIN = new Set(['length', 'map', 'filter', 'forEach', 'find', 'some', 'every', 'slice', 'join', 'includes', 'push', 'indexOf', 'reduce', 'sort', 'concat', 'toString', 'trim', 'then', 'catch'])

const STATS = { sites: 0, reads: 0 }

function calleeName(expr) {
  if (ts.isIdentifier(expr)) return expr.text
  if (ts.isPropertyAccessExpression(expr)) return expr.name.text
  return ''
}

function scopeOf(n) {
  let s = n
  while (s.parent && !(ts.isBlock(s) || ts.isSourceFile(s))) s = s.parent
  return s
}

// 从调用表达式向外走，找到“结果被绑定到哪里”。
function bindings(call, checker) {
  const out = []
  let node = call
  while (node.parent && (ts.isAwaitExpression(node.parent) || ts.isParenthesizedExpression(node.parent) || ts.isNonNullExpression(node.parent) || ts.isAsExpression(node.parent))) node = node.parent
  const p = node.parent
  if (!p) return out
  if (ts.isVariableDeclaration(p) && p.initializer === node) {
    if (ts.isIdentifier(p.name)) {
      const sym = checker.getSymbolAtLocation(p.name)
      if (sym) out.push({ kind: 'var', symbol: sym, scope: scopeOf(p) })
    } else if (ts.isObjectBindingPattern(p.name)) {
      for (const el of p.name.elements) {
        const prop = el.propertyName ? el.propertyName.text : ts.isIdentifier(el.name) ? el.name.text : ''
        if (prop) out.push({ kind: 'direct', name: prop, node: el })
      }
    }
  } else if (ts.isPropertyAccessExpression(p) && p.expression === node) {
    out.push({ kind: 'direct', name: p.name.text, node: p })
  } else if (ts.isElementAccessExpression(p) && p.expression === node && ts.isStringLiteralLike(p.argumentExpression)) {
    out.push({ kind: 'direct', name: p.argumentExpression.text, node: p })
  }
  return out
}

function readsOf(binding, checker) {
  if (binding.kind === 'direct') return [{ name: binding.name, node: binding.node }]
  const names = []
  const visit = n => {
    if (ts.isIdentifier(n) && checker.getSymbolAtLocation(n) === binding.symbol) {
      const p = n.parent
      if (ts.isPropertyAccessExpression(p) && p.expression === n) names.push({ name: p.name.text, node: p })
      else if (ts.isElementAccessExpression(p) && p.expression === n && ts.isStringLiteralLike(p.argumentExpression)) names.push({ name: p.argumentExpression.text, node: p })
    }
    ts.forEachChild(n, visit)
  }
  visit(binding.scope)
  return names
}

function goFieldNames(m) {
  const r = m.returns
  if (!r || typeof r === 'string') return null
  if (r.kind === 'object') return { names: new Set(r.fields.map(f => f.name)), exact: true }
  if (r.kind === 'map' && Array.isArray(m.mapKeys)) return { names: new Set(m.mapKeys), exact: false }
  return null
}

function analyzeReads(root = ROOT, projects = PROJECTS, manifest = loadManifest()) {
  const findings = []
  const seen = new Set()
  for (const proj of projects) {
    const cfgPath = path.join(root, proj.tsconfig)
    const program = createProgramFor(cfgPath)
    const checker = program.getTypeChecker()
    const srcRoots = proj.src.map(s => path.join(root, s) + path.sep)
    for (const sf of program.getSourceFiles()) {
      if (!srcRoots.some(r => path.normalize(sf.fileName).startsWith(r))) continue
      const visit = node => {
        if (ts.isCallExpression(node)) {
          const callee = calleeName(node.expression)
          const first = node.arguments[0]
          if (CALLEES.has(callee) && first && ts.isStringLiteralLike(first) && manifest.has(first.text)) {
            const go = goFieldNames(manifest.get(first.text))
            STATS.sites++
            if (go) {
              for (const b of bindings(node, checker)) {
                for (const r of readsOf(b, checker)) {
                  if (BUILTIN.has(r.name)) continue
                  STATS.reads++
                  if (!go.names.has(r.name)) {
                    const { line } = sf.getLineAndCharacterOfPosition(r.node.getStart())
                    const where = path.relative(root, sf.fileName).replace(/\\/g, '/') + ':' + (line + 1)
                    const key = where + first.text + r.name
                    if (seen.has(key)) continue
                    seen.add(key)
                    findings.push({ where, method: first.text, field: r.name, exact: go.exact })
                  }
                }
              }
            }
          }
        }
        ts.forEachChild(node, visit)
      }
      visit(sf)
    }
  }
  return findings
}

module.exports = { analyzeReads, STATS }

if (require.main === module) {
  const f = analyzeReads()
  console.log('审计 ' + STATS.sites + ' 个调用点，核对了 ' + STATS.reads + ' 次字段读取；' + f.length + ' 处读了 Go 不会发的字段')
  for (const x of f) console.log('  ' + x.where + '  ' + x.method + ' 读 .' + x.field + (x.exact ? '（Go 结构体没有此字段）' : '（Go 方法体里从没出现过这个 key）'))
}
