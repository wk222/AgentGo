const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const ts = require('typescript')
const { createProgramFor } = require('./ts-program.cjs')

// 审计脚本分析的 products/mate/frontend 没有自己的 node_modules（本地靠链接，CI 里没有）。
// 在一个祖先目录里完全没有 node_modules 的临时项目里 import 'vue'，仍然要能解析出真实类型，而不是 any。
test('bare module imports fall back to frontend/node_modules, so CI sees the same types as a linked checkout', () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ts-program-'))
  try {
    fs.mkdirSync(path.join(dir, 'src'))
    fs.writeFileSync(path.join(dir, 'tsconfig.json'), JSON.stringify({
      compilerOptions: { target: 'ES2020', module: 'ESNext', moduleResolution: 'bundler', strict: false, noEmit: true, lib: ['ES2020', 'DOM'], skipLibCheck: true },
      include: ['src/**/*.ts'],
    }))
    fs.writeFileSync(path.join(dir, 'src', 'probe.ts'), "import { ref } from 'vue'\nexport const counter = ref(1)\nimport { nothing } from './missing-relative'\nexport const n = nothing\n")
    const program = createProgramFor(path.join(dir, 'tsconfig.json'))
    const checker = program.getTypeChecker()
    const sf = program.getSourceFile(path.join(dir, 'src', 'probe.ts'))
    const decl = {}
    ts.forEachChild(sf, n => {
      if (ts.isVariableStatement(n)) for (const d of n.declarationList.declarations) decl[d.name.text] = d
    })
    const typeOf = name => checker.typeToString(checker.getTypeAtLocation(decl[name].name))
    assert.match(typeOf('counter'), /Ref/, 'vue 没解析出来，类型退化成了：' + typeOf('counter'))
    assert.equal(typeOf('n'), 'any', '相对路径找不到就该保持 any，不能被回退“救活”')
  } finally { fs.rmSync(dir, { recursive: true, force: true }) }
})
