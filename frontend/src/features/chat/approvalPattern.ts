// 「同类命令自动放行」：审批卡上显示的规则前缀。
// 与 Go 端 governance.SuggestCommandPrefix 同一套规则（真正的判定与保存在后端，这里只负责给按钮写出
// “会放行什么”）；两边的用例表保持一致，改一边要改另一边。

const SHELL_CONTROL = /[;&|<>`$()^%\r\n]/

const SAFE_FIRST = new Set([
  'git', 'npm', 'pnpm', 'yarn', 'cargo', 'go', 'dotnet',
  'dir', 'ls', 'pwd', 'echo', 'cat', 'type', 'where', 'which', 'tree', 'wc', 'head', 'tail', 'grep', 'findstr', 'rg',
  'diff', 'date', 'hostname', 'whoami',
])
const NEEDS_SUB = new Set(['git', 'npm', 'pnpm', 'yarn', 'cargo', 'go', 'dotnet'])
const CODE_RUNNING_SUB = new Set(['run', 'exec', 'x', 'dlx', 'create'])

function firstWord(tok: string): string {
  return tok.trim().toLowerCase().replace(/\.exe$/, '')
}

/** 命令能被记成规则时返回前缀（如 `git status`），否则返回空串（界面只给“批准本次”）。 */
export function suggestCommandPrefix(command: string): string {
  if (!command.trim() || SHELL_CONTROL.test(command)) return ''
  const toks = command.trim().split(/\s+/)
  const first = firstWord(toks[0])
  if (!SAFE_FIRST.has(first)) return ''
  if (NEEDS_SUB.has(first)) {
    if (toks.length < 2 || toks[1].startsWith('-')) return ''
    const sub = toks[1].toLowerCase()
    if (CODE_RUNNING_SUB.has(sub) || (sub === 'init' && first !== 'git')) return ''
    return `${first} ${toks[1]}`
  }
  return first
}

/** 审批卡参数（JSON 文本）里的 shell 命令前缀；不是 shell 调用或解析不了时返回空串。 */
export function patternFromApproval(toolName: string | undefined, argumentsJson: string | undefined): string {
  if (toolName !== 'execute_bash' || !argumentsJson) return ''
  try {
    const cmd = JSON.parse(argumentsJson)?.command
    return typeof cmd === 'string' ? suggestCommandPrefix(cmd) : ''
  } catch {
    return ''
  }
}
