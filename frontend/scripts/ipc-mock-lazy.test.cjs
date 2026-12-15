// P0 复核：mock 后端（约 2000 行）只能动态 import，打包产物不做静态加载。
const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const ts = require('typescript')

const ROOT = path.resolve(__dirname, '../src')

function listSources(dir, out = []) {
  for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
    const p = path.join(dir, e.name)
    if (e.isDirectory()) listSources(p, out)
    else if (/\.(ts|tsx)$/.test(e.name)) out.push(p)
  }
  return out
}

function parse(file) {
  return ts.createSourceFile(file, fs.readFileSync(file, 'utf8'), ts.ScriptTarget.ES2020, true, file.endsWith('x') ? ts.ScriptKind.TSX : ts.ScriptKind.TS)
}

const isMockSpecifier = s => /(^|\/)mock\//.test(s)

function staticImports(sf) {
  const out = []
  ts.forEachChild(sf, n => {
    if (ts.isImportDeclaration(n) && ts.isStringLiteral(n.moduleSpecifier)) out.push(n.moduleSpecifier.text)
    if (ts.isExportDeclaration(n) && n.moduleSpecifier && ts.isStringLiteral(n.moduleSpecifier)) out.push(n.moduleSpecifier.text)
  })
  return out
}

function dynamicImports(sf) {
  const out = []
  const visit = n => {
    if (ts.isCallExpression(n) && n.expression.kind === ts.SyntaxKind.ImportKeyword && n.arguments.length > 0 && ts.isStringLiteralLike(n.arguments[0])) {
      out.push(n.arguments[0].text)
    }
    ts.forEachChild(n, visit)
  }
  visit(sf)
  return out
}

test('没有任何模块静态 import mock/（只允许 import()）', () => {
  const bad = []
  for (const file of listSources(ROOT)) {
    for (const spec of staticImports(parse(file))) {
      if (isMockSpecifier(spec)) bad.push(path.relative(ROOT, file) + ' ← ' + spec)
    }
  }
  assert.deepEqual(bad, [])
})

test('call.ts 用动态 import 加载 mockCall；runtime.ts 的事件总线不依赖 mock/', () => {
  const ipc = path.join(ROOT, 'shared/ipc')
  assert.ok(dynamicImports(parse(path.join(ipc, 'call.ts'))).includes('./mock/call'))
  const runtime = parse(path.join(ipc, 'runtime.ts'))
  assert.deepEqual(staticImports(runtime).filter(isMockSpecifier), [])
  assert.ok(staticImports(runtime).includes('./event-bus'))
})
