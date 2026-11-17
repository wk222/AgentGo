// Loads one dependency-free TypeScript source file for node:test, the way the stock UI's tests do:
// transpile it to CommonJS and evaluate it. Type-only imports are erased, so the pure models under
// src/models can import their types from the shared UI without a bundler.
const fs = require('node:fs')
const path = require('node:path')
const Module = require('node:module')
const ts = require('typescript')

function loadTs(relativeToFrontend) {
  const file = path.resolve(__dirname, '..', relativeToFrontend)
  const out = ts.transpileModule(fs.readFileSync(file, 'utf8'), {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020, esModuleInterop: true },
    fileName: file,
  }).outputText
  const mod = new Module(file)
  mod.filename = file
  mod.paths = Module._nodeModulePaths(path.dirname(file))
  mod._compile(out, file)
  return mod.exports
}

module.exports = { loadTs }
