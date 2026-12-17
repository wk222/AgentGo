// 审批卡该说哪句话：后端给的是"等待审批: 工具名"或英文 "[HIGH RISK] Tool call detected: ..."，
// 这两种对批准的人没有信息量，换成人话；后端已经写好的策略理由（如"访问工作区以外的路径"）原样保留。
const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const Module = require('node:module')
const ts = require('typescript')

// TypeScript sources import siblings without an extension ("../../shared/approvalPhrase"); resolve
// those to the .ts file the way tsc and Vite do, instead of failing in Node's CommonJS loader.
const originalResolve = Module._resolveFilename
Module._resolveFilename = function (request, parent, ...rest) {
  if (typeof request === 'string' && (request.startsWith('./') || request.startsWith('../'))) {
    const base = path.resolve(parent?.filename ? path.dirname(parent.filename) : process.cwd(), request)
    for (const candidate of [base, base + '.ts', base + '.tsx']) {
      if (fs.existsSync(candidate) && fs.statSync(candidate).isFile()) {
        return candidate
      }
    }
  }
  return originalResolve.call(this, request, parent, ...rest)
}

function loadTs(rel) {
  const file = path.resolve(__dirname, '..', rel)
  const out = ts.transpileModule(fs.readFileSync(file, 'utf8'), {
    compilerOptions: {
      module: ts.ModuleKind.CommonJS,
      target: ts.ScriptTarget.ES2020,
      // The transcript is a .tsx component; transpile its JSX away instead of failing on it.
      jsx: ts.JsxEmit.ReactJSX,
    },
    fileName: file,
  }).outputText
  const mod = new Module(file)
  mod.filename = file
  mod._modulePaths = Module._nodeModulePaths(path.dirname(file))
  mod._compile(out, file)
  return mod.exports
}

const { approvalPhrase } = loadTs('src/shared/approvalPhrase.ts')
// Keep the fallback rules (which raw form gets replaced) in their own pure module so they can be
// tested without loading the Vue component that renders them.
const { approvalDisplayText } = loadTs('src/features/chat/approvalDisplay.ts')

const j = o => JSON.stringify(o)

test('命令显示成命令本身，含删除时点名', () => {
  assert.equal(approvalPhrase('execute_bash', j({ command: 'git status' })), '要在你的电脑上运行命令：git status')
  assert.match(approvalPhrase('execute_bash', j({ command: 'rm -rf dist' })), /删除操作/)
  assert.doesNotMatch(approvalPhrase('execute_bash', j({ command: 'git config user.email model' })), /删除/)
  const long = approvalPhrase('execute_bash', j({ command: 'echo ' + 'x'.repeat(300) }))
  assert.ok(long.length < 140 && !long.includes('\n'))
})

test('代码编辑工具说的是哪个文件，多行和多处改动带数量', () => {
  assert.equal(approvalPhrase('code_edit', j({ path: 'src/a.go', old_string: 'a', new_string: 'b' })), '要修改文件：src/a.go')
  assert.equal(
    approvalPhrase('code_edit', j({ path: 'src/a.go', old_string: 'a', new_string: 'x\ny\nz' })),
    '要修改文件：src/a.go（替换 3 行）',
  )
  assert.equal(approvalPhrase('code_write', j({ path: 'docs/new.md', content: 'hi' })), '要新建或覆盖文件：docs/new.md')
  assert.equal(
    approvalPhrase('code_multiedit', j({ path: 'src/b.ts', edits: [{}, {}, {}] })),
    '要修改文件：src/b.ts（3 处改动）',
  )
  // 没有路径就没有句子，卡片回退到自己的措辞，而不是编一句。
  assert.equal(approvalPhrase('code_edit', j({ old_string: 'a', new_string: 'b' })), '')
  // the Go tools name the argument file_path
  assert.equal(approvalPhrase('code_edit', j({ file_path: 'src/a.go', old_string: 'a', new_string: 'b' })), '要修改文件：src/a.go')
  const patch = (...ls) => ['*** Begin Patch', ...ls, '*** End Patch'].join('\n')
  assert.equal(approvalPhrase('code_apply_patch', j({ patch: patch('*** Update File: src/a.go', '-a', '+b') })), '要按补丁修改文件：src/a.go')
  assert.equal(
    approvalPhrase('code_apply_patch', j({ patch: patch('*** Add File: n.txt', '+x', '*** Update File: o.txt', '*** Move to: p.txt', '-a', '+b') })),
    '要按补丁修改 3 个文件：n.txt、o.txt、p.txt',
  )
  assert.equal(approvalPhrase('code_apply_patch', j({ patch: 'nonsense' })), '')
})

test('改名和撤销说清后果', () => {
  assert.match(approvalPhrase('lsp_rename', j({ path: 'src/a.go', symbol: 'Old', new_name: 'New' })), /重命名「Old」.*引用会一起更新/)
  assert.match(approvalPhrase('revert_file_changes', j({ path: 'src/a.go' })), /撤销对 src\/a\.go 的改动/)
})

test('认不出的工具不给句子，不编话', () => {
  for (const name of ['', 'unknown_tool', 'render_ui', 'search_documents']) {
    assert.equal(approvalPhrase(name, '{}'), '')
  }
  assert.equal(approvalPhrase('execute_bash', 'not json'), '')
})

test('原始工具名换成人话，策略理由原样保留', () => {
  const args = j({ command: 'git log --oneline' })
  assert.equal(
    approvalDisplayText('等待审批: execute_bash', 'execute_bash', args),
    '要在你的电脑上运行命令：git log --oneline',
  )
  assert.equal(
    approvalDisplayText('[HIGH RISK] Tool call detected: execute_bash with arguments {}. Review required.', 'execute_bash', args),
    '要在你的电脑上运行命令：git log --oneline',
  )
  const reason = '访问工作区以外的路径: G:\\out。同意后，本次运行期间可读写这些位置所在的文件夹: G:\\'
  assert.equal(approvalDisplayText(reason, 'code_write', j({ path: 'G:\\out\\a.txt' })), reason)
})

test('空内容有兜底，越狱确认卡不改写', () => {
  assert.equal(approvalDisplayText('', 'unknown_tool', '{}'), '需要您的批准才能继续')
  assert.equal(approvalDisplayText('等待审批: unknown_tool', 'unknown_tool', '{}'), '需要您的批准才能继续')
  assert.equal(approvalDisplayText('等待审批: armor_break', 'armor_break', '{}'), '需要您的批准才能继续')
})
