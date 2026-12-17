// What an approval card says it is about to do, in plain words: "要在你的电脑上运行命令：git status" instead of the tool
// name and a block of JSON. The idea (one reviewed sentence per action, written for the person who has to say yes) is
// the "approval phrase" of Muse's connector manifests. Pure, so it is unit-tested.
//
// Only tools that actually reach for approval get a sentence. For any other tool the answer is '' and the card keeps
// its own wording, so nothing is invented about a call this file does not understand.
//
// Shared by the desktop app and the mate product: the engine's control presets are the same, so the words a person
// reads before approving should be too.

const MAX = 90

const LANGUAGE: Record<string, string> = {
  python: 'Python', javascript: 'JavaScript', js: 'JavaScript', node: 'JavaScript', go: 'Go', java: 'Java', ruby: 'Ruby',
  php: 'PHP', r: 'R', powershell: 'PowerShell',
}

// A command that removes things: worth one more line, because that is the part nobody wants to miss.
const DELETES = /(^|[\s;&|(])(rm|rmdir|rd|del|erase|remove-item|unlink|shred|format)(\s|$)/i

function parse(raw?: string): Record<string, unknown> {
  if (!raw) return {}
  try {
    const v = JSON.parse(raw)
    return v && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>) : {}
  } catch {
    return {}
  }
}

function str(v: unknown): string {
  return typeof v === 'string' ? v.trim() : ''
}

function clip(s: string, max = MAX): string {
  const one = s.replace(/\s+/g, ' ').trim()
  return one.length > max ? one.slice(0, max - 1) + '…' : one
}

function lines(code: string): number {
  return code ? code.split(/\r?\n/).filter(l => l.trim()).length : 0
}

// The files an apply_patch text names, in order, each once.
function patchFiles(patch: string): string[] {
  const out: string[] = []
  for (const line of patch.split(/\r?\n/)) {
    const m = /^\*\*\* (?:Add File|Update File|Delete File|Move to): (.+)$/.exec(line)
    if (m && !out.includes(m[1].trim())) out.push(m[1].trim())
  }
  return out
}

function langName(v: unknown): string {
  const k = str(v).toLowerCase()
  return LANGUAGE[k] || (k ? k : 'Python')
}

function envPhrase(a: Record<string, unknown>, language: string, anyLanguage: boolean): string {
  const action = str(a.action).toLowerCase()
  const pkgs = Array.isArray(a.packages) ? a.packages.map(p => str(p)).filter(Boolean) : []
  switch (action) {
    case 'status':
      return anyLanguage ? '要查看这台电脑上装了哪些编程语言环境' : '要查看办公用的 Python 环境是否就绪'
    case 'setup':
      return '要建立办公用的 Python 环境（放在软件自己的数据目录里，不动系统里的 Python）'
    case 'install':
      return pkgs.length ? `要安装${language ? ` ${language} ` : ' Python '}包：${clip(pkgs.join('、'))}` : `要安装${language ? ` ${language} ` : ' Python '}包`
    case 'run':
      return `要运行一段 ${language || 'Python'} 代码（${lines(str(a.code)) || 1} 行）`
    default:
      return ''
  }
}

/** The sentence for a pending (or answered) approval, or '' when the tool is not one this knows how to describe. */
export function approvalPhrase(tool: string | undefined, rawArgs?: string): string {
  const name = String(tool || '').trim()
  const a = parse(rawArgs)
  switch (name) {
    case 'execute_bash': {
      const cmd = str(a.command)
      if (!cmd) return ''
      const warn = DELETES.test(cmd) ? '。命令里有删除操作，请看清再批准' : ''
      return `要在你的电脑上运行命令：${clip(cmd)}${warn}`
    }
    case 'shell_start': {
      const cmd = str(a.command)
      return cmd ? `要启动一个需要来回问答的程序：${clip(cmd)}。批准后我会按它的提问逐步回答，需要你决定的我会先问你` : ''
    }
    case 'execute_code': {
      const n = lines(str(a.code))
      return n ? `要运行一段 Python 脚本（${n} 行），它会一次调用多个工具。批准前可以点“改参 / 附言”看完整脚本` : ''
    }
    case 'manage_python_env':
      return envPhrase(a, '', false)
    case 'manage_code_env': {
      const lang = str(a.language) ? langName(a.language) : ''
      return envPhrase(a, lang, true)
    }
    case 'run_elevated': {
      const cmd = str(a.command)
      return cmd ? `要以管理员权限运行：${clip(cmd)}。这会改动系统，请确认你认识这条命令` : ''
    }
    case 'computer_use':
      return '要接管鼠标和键盘，直接操作你的电脑'
    case 'create_workspace_file': {
      const p = str(a.path)
      return p ? `要新建文件：${clip(p)}` : ''
    }
    case 'replace_workspace_text': {
      const p = str(a.path)
      return p ? `要修改文件：${clip(p)}` : ''
    }
    // The code-tool layer's editors: same meaning as the workspace pair above, under the names the
    // desktop app's toolbox actually registers.
    case 'code_write': {
      const p = str(a.path) || str(a.file_path)
      return p ? `要新建或覆盖文件：${clip(p)}` : ''
    }
    case 'code_edit': {
      const p = str(a.path) || str(a.file_path)
      const n = lines(str(a.new_string))
      if (!p) return ''
      return n > 1 ? `要修改文件：${clip(p)}（替换 ${n} 行）` : `要修改文件：${clip(p)}`
    }
    case 'code_apply_patch': {
      const files = patchFiles(str(a.patch))
      if (!files.length) return ''
      return files.length === 1 ? `要按补丁修改文件：${clip(files[0])}` : `要按补丁修改 ${files.length} 个文件：${clip(files.slice(0, 3).join('、'), 80)}`
    }
    case 'code_multiedit': {
      const p = str(a.path) || str(a.file_path)
      const edits = Array.isArray(a.edits) ? a.edits.length : 0
      if (!p) return ''
      return edits > 1 ? `要修改文件：${clip(p)}（${edits} 处改动）` : `要修改文件：${clip(p)}`
    }
    case 'lsp_rename': {
      const p = str(a.path) || str(a.file_path)
      const symbol = str(a.symbol) || str(a.new_name)
      if (!p) return ''
      return symbol ? `要在 ${clip(p, 50)} 里重命名「${clip(symbol, 30)}」，改动的引用会一起更新` : `要在 ${clip(p, 50)} 里重命名符号`
    }
    case 'lsp_replace_symbol': {
      const p = str(a.path) || str(a.file_path)
      return p ? `要按符号整体改写文件：${clip(p)}` : ''
    }
    case 'revert_file_changes': {
      const p = str(a.path) || str(a.file_path)
      return p ? `要撤销对 ${clip(p)} 的改动，还原成原来的内容` : '要撤销最近一次文件改动'
    }
    case 'create_tool':
    case 'create_tool_from_template': {
      const n = str(a.tool_name) || str(a.name)
      const d = str(a.description)
      return n ? `要新建一个自制工具「${clip(n, 40)}」${d ? '：' + clip(d, 60) : ''}` : ''
    }
    case 'deliver_file': {
      const t = str(a.title) || str(a.path)
      return t ? `要把文件「${clip(t, 60)}」交给你` : ''
    }
    case 'send_file': {
      const t = str(a.name) || str(a.path)
      return t ? `要把文件「${clip(t, 60)}」发送出去` : ''
    }
    case 'schedule_task': {
      const action = str(a.action).toLowerCase()
      const title = str(a.title) || clip(str(a.prompt), 30)
      if (action === 'create') return `要创建定时任务${title ? `「${clip(title, 40)}」` : ''}${str(a.spec) ? `，时间：${clip(str(a.spec), 40)}` : ''}`
      if (action === 'delete') return '要删除一个定时任务'
      if (action === 'pause') return '要暂停一个定时任务'
      if (action === 'resume') return '要恢复一个定时任务'
      if (action === 'run_now') return '要立刻运行一次定时任务'
      return ''
    }
    case 'evolve_skill': {
      const action = str(a.action).toLowerCase()
      const n = clip(str(a.skill_name), 40)
      if (action === 'review') return '要查看哪些自己保存的技能已经很久没用过'
      if (action === 'retire') return n ? `要把技能「${n}」收起来：只是移到回收文件夹，不删除，随时能取回` : ''
      if (action === 'restore') return n ? `要把收起来的技能「${n}」取回来` : ''
      if (action === 'save') return n ? `要保存一个技能：${n}` : ''
      return ''
    }
    case 'notify_preferences': {
      const action = str(a.action).toLowerCase()
      if (action === 'get') return '要查看你设置过的推送偏好'
      if (action === 'clear') return '要清除你设置过的推送偏好'
      if (action !== 'set') return ''
      // The note is added to every later scheduled run, so it is shown whole (up to a cap), not abbreviated to nothing.
      const quiet = str(a.quiet_start) && str(a.quiet_end) ? `${str(a.quiet_start)} 到 ${str(a.quiet_end)} 不要打扰` : ''
      const note = str(a.note) ? clip(str(a.note), 200) : ''
      const said = [quiet, note].filter(Boolean).join('；')
      return said ? `要记下你的推送偏好：${said}。以后的定时任务都会按这条来` : '要把推送偏好改成“没有特别要求”'
    }
    case 'session_message':
      return str(a.action).toLowerCase() === 'send' ? '要给另一个任务发一条消息' : ''
    default:
      return ''
  }
}
