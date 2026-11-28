// 内联补全（ghost text）的决策逻辑：什么时候去问模型、什么时候不问。
//
// 为什么单独抽出来：自动补全最容易变成"每敲一个字发一次请求"。模型慢、按量
// 计费、而且补全质量随上下文窗口变化，所以"什么时候问"本身就是产品决策，
// 应该能被单测钉住，而不是埋在编辑器回调里。
//
// 这里只做纯判断，不发请求、不碰 Monaco。

/** 一次补全请求需要的东西。 */
export interface CompletionInput {
  /** 光标前的文本（不含选区）。 */
  prefix: string
  /** 光标后的文本。 */
  suffix: string
  /** 触发方式：手按 Tab 要补全，还是打完字自动提示。 */
  trigger: 'manual' | 'auto'
  /** 距离上次请求过去了多少毫秒。 */
  sinceLastRequestMs: number
  /** 光标是否在一行中间（suffix 同一行内还有代码）。 */
  midLine: boolean
  /** 当前行从行首到光标的文本。 */
  lineSoFar: string
  /** 当前是否已经有一段 ghost text 在显示。 */
  hasSuggestion: boolean
}

export type CompletionVerdict =
  | { ask: true; prefix: string; suffix: string }
  | { ask: false; reason: string }

const MIN_PREFIX_CHARS = 3
const AUTO_IDLE_MS = 450
const MAX_PREFIX = 4000
const MAX_SUFFIX = 1000

/**
 * 一行里出现这些结尾时，模型很难给出有用的续写，问一次也是浪费。
 * 这是保守清单：只在明确无帮助时跳过。
 */
const DEAD_ENDS = /(?:^|\s)(?:import|package|func|function|class|const|let|var|type|return|if|else|for|while|switch|case)\s*$/

/** 注释行末尾也不问：模型会把注释续写下去，不是代码。 */
const COMMENT_END = /(?:\/\/|\/\*|^\s*\*|#{1,6}\s|^\s*--\s).*$/

/**
 * decide 回答"这一次要不要问模型"。
 *
 * 手动触发（Tab）几乎总是问：用户明确要求了；只有当光标处没有任何上下文
 * 可依据时才放弃。自动触发要克制得多：光标停在字中间、刚问过、行尾是个
 * 没有意义的片段，都不问。
 */
export function decide(inp: CompletionInput): CompletionVerdict {
  const prefix = inp.prefix || ''
  const suffix = inp.suffix || ''

  if (inp.hasSuggestion) {
    // 已经有建议时再问会把界面上正在显示的那段冲掉。
    return { ask: false, reason: 'a suggestion is already showing' }
  }

  // 手动触发时允许更短的上下文：用户按了 Tab，就是想看。
  const minChars = inp.trigger === 'manual' ? 1 : MIN_PREFIX_CHARS
  if (prefix.trim().length < minChars) {
    return { ask: false, reason: 'not enough code before the cursor' }
  }

  if (inp.trigger === 'auto' && inp.sinceLastRequestMs < AUTO_IDLE_MS) {
    return { ask: false, reason: 'typed again before the idle window elapsed' }
  }

  // 光标在行中间：补全要同时对齐前后文，模型经常把后面的代码重复一遍。
  if (inp.midLine && inp.trigger === 'auto') {
    return { ask: false, reason: 'cursor is in the middle of a line' }
  }

  if (DEAD_ENDS.test(inp.lineSoFar || '')) {
    return { ask: false, reason: 'the line ends where a declaration starts, nothing useful to continue' }
  }
  if (COMMENT_END.test(inp.lineSoFar || '')) {
    return { ask: false, reason: 'the cursor is in a comment' }
  }

  return {
    ask: true,
    prefix: prefix.length > MAX_PREFIX ? prefix.slice(prefix.length - MAX_PREFIX) : prefix,
    suffix: suffix.length > MAX_SUFFIX ? suffix.slice(0, MAX_SUFFIX) : suffix,
  }
}

/**
 * 清理模型返回的文本，让它能直接插进编辑器。
 * 去掉包裹的反引号、以及模型爱加的前缀说明。
 */
export function normalizeSuggestion(raw: string): string {
  if (!raw) return ''
  let out = raw
  // 整段被 ```lang ... ``` 包起来
  const fenced = out.match(/^\s*```[^\n]*\n([\s\S]*?)\n?```\s*$/)
  if (fenced) out = fenced[1]
  // 零散的反引号
  out = out.replace(/^\s*`{1,3}\s*/, '').replace(/\s*`{1,3}\s*$/, '')
  // 模型常加的说明行
  out = out.replace(/^(?:here(?:'s| is)[^\n]*|suggestion:?|completion:?)\s*\n/i, '')
  // 尾随空白没有意义，但保留行首缩进
  out = out.replace(/[ \t]+$/gm, '')
  return out.replace(/^\n+/, '').replace(/\n+$/, '')
}

/**
 * 建议是否值得显示。空的和只有空白的都不显示；和光标前已有内容重复的也不显示
 * （模型有时会把 prefix 尾巴再吐一遍）。
 */
export function worthShowing(suggestion: string, prefix: string): boolean {
  const s = suggestion || ''
  if (!s.trim()) return false
  const tail = (prefix || '').slice(-40)
  if (tail && s.startsWith(tail)) return false
  return true
}
