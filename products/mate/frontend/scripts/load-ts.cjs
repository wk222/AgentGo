// Loads one dependency-free TypeScript source file for node:test, the way the stock UI's tests do:
// transpile it to CommonJS and evaluate it. Type-only imports are erased, so the pure models under
// src/models can import their types from the shared UI without a bundler. A model may also import a
// sibling model (a relative path without an extension): those resolve to the .ts file the same way.
const fs = require('node:fs')
const path = require('node:path')
const Module = require('node:module')
const ts = require('typescript')

// Same alias as vite.config.ts and tsconfig.json: @agentgo/* is the desktop app's shared source.
// __dirname is <repo>/products/mate/frontend/scripts, so the repo root is four levels up.
const AGENTGO_ROOT = path.resolve(__dirname, '..', '..', '..', '..', 'frontend', 'src')

function transpile(file) {
  return ts.transpileModule(fs.readFileSync(file, 'utf8'), {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020, esModuleInterop: true },
    fileName: file,
  }).outputText
}

Module._extensions['.ts'] = (mod, filename) => mod._compile(transpile(filename), filename)

// Resolve @agentgo/<path> to the desktop app's shared .ts/.tsx source and load it the same way.
const originalResolve = Module._resolveFilename
Module._resolveFilename = function (request, parent, ...rest) {
  if (typeof request === 'string' && request.startsWith('@agentgo/')) {
    const base = path.join(AGENTGO_ROOT, request.slice('@agentgo/'.length))
    for (const candidate of [base, base + '.ts', base + '.tsx', path.join(base, 'index.ts')]) {
      if (fs.existsSync(candidate) && fs.statSync(candidate).isFile()) {
        return candidate
      }
    }
  }
  return originalResolve.call(this, request, parent, ...rest)
}

function loadTs(relativeToFrontend) {
  const file = path.resolve(__dirname, '..', relativeToFrontend)
  const mod = new Module(file)
  mod.filename = file
  mod.paths = Module._nodeModulePaths(path.dirname(file))
  mod._compile(transpile(file), file)
  return mod.exports
}

module.exports = { loadTs }
