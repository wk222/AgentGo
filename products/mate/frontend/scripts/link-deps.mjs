// products/mate/frontend has no node_modules of its own: this links it to frontend/node_modules.
//
// Both UIs then run on exactly the same Vue, Vite and plugin versions, and the shared code in
// frontend/src resolves the same copies as the product code. Two copies of Vue would not work:
// components from one copy do not react to state created by the other.
import { existsSync, lstatSync, realpathSync, symlinkSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const here = dirname(fileURLToPath(import.meta.url))
const link = resolve(here, '../node_modules')
const target = resolve(here, '../../../../frontend/node_modules')

function fail(message) {
  console.error('[mate] ' + message)
  process.exit(1)
}

if (!existsSync(target)) {
  fail('frontend/node_modules 不存在：请先在仓库的 frontend 目录运行 npm install。')
}

let present = false
try {
  lstatSync(link)
  present = true
} catch {
  // not there yet
}

if (present) {
  if (!existsSync(link) || realpathSync(link) !== realpathSync(target)) {
    fail('products/mate/frontend/node_modules 已存在，但不是指向 frontend/node_modules 的链接：请删除它后重试。')
  }
} else {
  // 'junction' needs no administrator rights on Windows; elsewhere it is an ordinary directory symlink.
  symlinkSync(target, link, 'junction')
  console.log('[mate] 已把 node_modules 链接到 frontend/node_modules')
}
