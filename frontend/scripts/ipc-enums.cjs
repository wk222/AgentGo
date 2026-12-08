// 字符串枚举参数对拍：清单 enums（Go 登记表导出） vs contract.ts 的字面量联合 vs 调用点字面量。
// 类型对拍查不出拼错的枚举值（如 mode='opne'）；Go 侧已保证非法值显式报错，前端这一层把
// “能传什么”收紧成字面量联合，并在这里逐个核对，防止 contract.ts 与 Go 漂移。
const fs = require('node:fs')
const path = require('node:path')
const ts = require('typescript')
const { CALLEES, INDIRECT, PROJECTS, calleeName, loadManifest } = require('./ipc-callsites.cjs')
const { createProgramFor } = require('./ts-program.cjs')

const ROOT = path.resolve(__dirname, '../..')
const CONTRACT = path.join(ROOT, 'frontend/src/shared/ipc/contract.ts')

function loadEnums() {
  const man = JSON.parse(fs.readFileSync(path.join(ROOT, 'frontend/src/shared/ipc/ipc-manifest.json'), 'utf8'))
  return man.enums || []
}

/** 两个取值集的差异（人工可读）；空数组表示一致。 */
function diffEnum(label, want, got) {
  const w = new Set(want)
  const g = new Set(got)
  const out = []
  for (const v of w) if (!g.has(v)) out.push(label + ' 缺少 ' + JSON.stringify(v))
  for (const v of g) if (!w.has(v)) out.push(label + ' 多出 ' + JSON.stringify(v))
  return out
}

function allowedOf(e) {
  return e.allowEmpty ? ['', ...e.values] : [...e.values]
}

/** 从 contract.ts 的 IpcContract 里取出每个方法的参数元组类型节点。 */
function contractArgTypes() {
  const sf = ts.createSourceFile(CONTRACT, fs.readFileSync(CONTRACT, 'utf8'), ts.ScriptTarget.Latest, true)
  const out = new Map()
  const visit = n => {
    if (ts.isInterfaceDeclaration(n) && n.name.text === 'IpcContract') {
      for (const m of n.members) {
        if (!ts.isPropertySignature(m) || !m.type || !ts.isTypeReferenceNode(m.type)) continue
        const tuple = m.type.typeArguments && m.type.typeArguments[0]
        if (tuple && ts.isTupleTypeNode(tuple)) out.set(m.name.text, tuple.elements)
      }
    }
    ts.forEachChild(n, visit)
  }
  visit(sf)
  return out
}

/** 类型节点若是字符串字面量联合，返回取值数组；否则返回 null。 */
function unionLiterals(node) {
  if (node && ts.isNamedTupleMember(node)) node = node.type // 带标签的元组成员先解包
  const one = t => (ts.isLiteralTypeNode(t) && ts.isStringLiteral(t.literal) ? t.literal.text : undefined)
  if (!node) return null
  if (ts.isUnionTypeNode(node)) {
    const vals = node.types.map(one)
    return vals.some(v => v === undefined) ? null : vals
  }
  const v = one(node)
  return v === undefined ? null : [v]
}

function checkContract(enums) {
  const args = contractArgTypes()
  const findings = []
  for (const e of enums) {
    const tuple = args.get(e.method)
    if (!tuple) { findings.push(e.method + ': contract.ts 里没有这个方法'); continue }
    const got = unionLiterals(tuple[e.index])
    if (!got) { findings.push(e.method + '.' + e.param + ': contract.ts 里不是字面量联合（枚举会被当成任意 string）'); continue }
    // 契约必须覆盖全部非空取值；可以比 Go 更严（不收 ""），但不许超出 Go 的允许集。
    findings.push(...diffEnum(e.method + '.' + e.param, e.values, got.filter(v => v !== '')))
    for (const v of got) if (!allowedOf(e).includes(v)) findings.push(e.method + '.' + e.param + ' 多出 ' + JSON.stringify(v))
  }
  return findings
}

const STATS = { sites: 0, literals: 0, typedUnions: 0, loose: 0 }

function checkCallSites(enums) {
  const byMethod = new Map()
  for (const e of enums) {
    if (!byMethod.has(e.method)) byMethod.set(e.method, [])
    byMethod.get(e.method).push(e)
  }
  const manifest = loadManifest()
  const findings = []
  for (const p of PROJECTS) {
    const program = createProgramFor(path.join(ROOT, p.tsconfig))
    const checker = program.getTypeChecker()
    for (const sf of program.getSourceFiles()) {
      if (sf.isDeclarationFile || sf.fileName.includes('node_modules')) continue
      const rel = path.relative(ROOT, sf.fileName).replace(/\\/g, '/')
      if (!p.src.some(s => rel.startsWith(s))) continue
      const visit = node => {
        if (ts.isCallExpression(node) && node.arguments.length) {
          const name = calleeName(node.expression)
          let method = null
          let skip = 0
          if (Object.hasOwn(CALLEES, name)) {
            const a0 = node.arguments[0]
            if (ts.isStringLiteralLike(a0)) { method = a0.text; skip = CALLEES[name] }
          } else if (name === INDIRECT) {
            const a0 = node.arguments[0]
            if (ts.isStringLiteralLike(a0) && manifest.has(a0.text)) method = a0.text
          }
          if (method && byMethod.has(method)) {
            const rest = [...node.arguments].slice(1 + skip)
            for (const e of byMethod.get(method)) {
              const arg = rest[e.index]
              if (!arg) continue
              STATS.sites++
              const { line } = sf.getLineAndCharacterOfPosition(node.getStart())
              const where = rel + ':' + (line + 1)
              const allowed = allowedOf(e)
              if (ts.isStringLiteralLike(arg)) {
                STATS.literals++
                if (!allowed.includes(arg.text)) findings.push(where + ' ' + method + '.' + e.param + ' 字面量 ' + JSON.stringify(arg.text) + ' 不在 ' + JSON.stringify(allowed) + ' 里')
              } else {
                const t = checker.getTypeAtLocation(arg)
                const parts = t.isUnion() ? t.types : [t]
                if (parts.length && parts.every(x => x.isStringLiteral())) {
                  STATS.typedUnions++
                  for (const x of parts) if (!allowed.includes(x.value)) findings.push(where + ' ' + method + '.' + e.param + ' 类型含 ' + JSON.stringify(x.value) + '，不在 ' + JSON.stringify(allowed) + ' 里')
                } else {
                  STATS.loose++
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

function analyze() {
  const enums = loadEnums()
  return { enums, contract: checkContract(enums), sites: checkCallSites(enums), stats: { ...STATS } }
}

module.exports = { analyze, loadEnums, diffEnum, allowedOf, unionLiterals, contractArgTypes, checkContract, STATS }

if (require.main === module) {
  const r = analyze()
  console.log(JSON.stringify(r, null, 1))
}
