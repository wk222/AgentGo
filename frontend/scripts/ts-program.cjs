// 把某个 tsconfig 建成 TypeScript Program，供 ipc-*.cjs 审计脚本做静态分析。
//
// 为什么不直接 ts.createProgram：products/mate/frontend 自己没有 node_modules（本地靠 scripts/link-deps.mjs
// 链到 frontend/node_modules），而 CI 的前端任务只在 frontend/ 下 npm ci。Mate 源码里的 `import ... from 'vue'`
// 在 CI 里会解析不到，所有来自 vue 的类型退化成 any，审计就会因为“any 实参”大面积误报，本地却全绿。
// 这里给“解析不到的裸模块名”加一条回退：把它当作从 frontend/ 里 import 的再解析一次（走标准算法，含 exports 映射），
// 本地与 CI 的类型就一致了；不碰文件系统。
const path = require('node:path')
const ts = require('typescript')

const ROOT = path.resolve(__dirname, '../..')
// 任意一个位于 frontend 下的路径：只用来让 TS 从 frontend/node_modules 起算。文件本身不需要存在。
const FRONTEND_ANCHOR = path.join(ROOT, 'frontend/src/__ipc_audit_anchor__.ts')

function createProgramFor(cfgPath) {
  const cfg = ts.readConfigFile(cfgPath, ts.sys.readFile)
  const parsed = ts.parseJsonConfigFileContent(cfg.config, ts.sys, path.dirname(cfgPath))
  const options = { ...parsed.options, noEmit: true }
  const host = ts.createCompilerHost(options)
  host.resolveModuleNameLiterals = (literals, containingFile, _redirected, opts) =>
    literals.map(lit => {
      const name = lit.text
      let r = ts.resolveModuleName(name, containingFile, opts, host)
      if (!r.resolvedModule && !name.startsWith('.') && !path.isAbsolute(name)) r = ts.resolveModuleName(name, FRONTEND_ANCHOR, opts, host)
      return r
    })
  return ts.createProgram({ rootNames: parsed.fileNames, options, host })
}

module.exports = { createProgramFor }
