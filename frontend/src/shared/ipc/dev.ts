// Vite 在 dev 与 build 都会静态替换 import.meta.env.DEV。
// 单独成文件是为了让 env.ts 能被 node 测试直接加载（测试用 require 桩替换本模块），
// 避免 import.meta 出现在测试转译的 CommonJS 代码里。
export const devServer = import.meta.env.DEV
