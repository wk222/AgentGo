// 批准“造工具”时要给人看的全部内容：代码原文、要读的环境变量、以及代码里值得多看一眼的地方。
// 纯函数，不依赖 UI，所以能单测。审批卡不能只给一句摘要：工具一旦批准就会在本机执行，
// 人看不到代码就等于没法批准。

export interface ToolMakingDetail {
  name: string
  template: string
  description: string
  usageGuide: string
  code: string
  envVars: string[]
  /** 读了会泄露的名字（KEY / TOKEN / SECRET / PASSWORD …）。 */
  secretEnvVars: string[]
  /** 代码里出现的、会碰网络 / 进程 / 文件 / 动态执行的写法，逐条给人看。 */
  signals: string[]
}

const TOOL_MAKING = new Set(['create_tool', 'create_tool_from_template'])
const SECRET_NAME = /(KEY|TOKEN|SECRET|PASSW|CREDENTIAL|COOKIE|AUTH)/i

const SIGNALS: Array<[RegExp, string]> = [
  [/\b(requests|urllib|httpx|aiohttp|socket|http\.client|ftplib|smtplib|websocket)\b/, '访问网络'],
  [/\b(subprocess|os\.system|os\.popen|pty|Popen)\b/, '启动其它进程'],
  [/\b(eval|exec|compile|__import__)\s*\(/, '动态执行代码'],
  [/\b(base64|b64decode|bytes\.fromhex|marshal|pickle|zlib\.decompress)\b/, '解码/反序列化（可能藏有看不见的内容）'],
  [/\b(shutil\.rmtree|os\.remove|os\.unlink|os\.rmdir|rmtree)\b/, '删除文件'],
  [/\bopen\s*\([^)]*['"][wa]b?\+?['"]/, '写文件'],
  [/\b(os\.environ|getenv)\b/, '读环境变量'],
  [/\b(ctypes|winreg|win32api)\b/, '调用系统接口'],
]

function parseArgs(raw: string | undefined): Record<string, unknown> | null {
  if (!raw) return null
  try {
    const v = JSON.parse(raw)
    return v && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>) : null
  } catch {
    return null
  }
}

function text(v: unknown): string {
  return typeof v === 'string' ? v : ''
}

export function isToolMakingCall(toolName: string | undefined): boolean {
  return !!toolName && TOOL_MAKING.has(toolName)
}

export function splitEnvVars(raw: unknown): string[] {
  const list = Array.isArray(raw) ? raw.map(String) : text(raw).split(/[,\s;]+/)
  return list.map((s) => s.trim()).filter(Boolean)
}

export function codeSignals(code: string): string[] {
  const out: string[] = []
  for (const [re, label] of SIGNALS) if (re.test(code) && !out.includes(label)) out.push(label)
  return out
}

export interface MemberToolLike {
  name: string
  created_by?: string
}

/** 删除前的二次确认文案：说清删的是谁造的什么、影响多大、能不能撤。 */
export function memberToolDeleteWords(tool: MemberToolLike): string {
  const who = tool.created_by ? `「${tool.created_by}」自己造的` : '成员自己造的'
  return `删除${who}工具「${tool.name}」？删除后任何对话都不能再调用它，也无法撤销；需要的话可以让成员重新造一个。`
}

/** 审批卡上的“造工具”调用造出的是哪个已存在的成员工具；没造成、没有名字（模板里才有）或已被删，返回 null。 */
export function createdMemberTool<T extends MemberToolLike>(toolName: string | undefined, rawArgs: string | undefined, tools: T[]): T | null {
  const d = toolMakingDetail(toolName, rawArgs)
  if (!d || !d.name) return null
  return tools.find((t) => t.name === d.name) ?? null
}

/** 不是造工具的调用，或参数读不出来，返回 null（审批卡退回通用的参数预览）。 */
export function toolMakingDetail(toolName: string | undefined, rawArgs: string | undefined): ToolMakingDetail | null {
  if (!isToolMakingCall(toolName)) return null
  const a = parseArgs(rawArgs)
  if (!a) return null
  const code = text(a.code)
  const envVars = splitEnvVars(a.env_vars)
  return {
    name: text(a.tool_name) || text(a.name),
    template: text(a.template),
    description: text(a.description),
    usageGuide: text(a.usage_guide),
    code,
    envVars,
    secretEnvVars: envVars.filter((n) => SECRET_NAME.test(n)),
    signals: codeSignals(code),
  }
}
