// Work Team as data: the management agent's styles, the default members, what is saved on this machine,
// and the expert file the management agent runs from. Pure and unit-tested.
//
// How the pieces fit: members are the engine's sub-agents (invoke_subagent runs one), the management
// agent is an expert ("team-manager") whose rules are generated here from the chosen style and the
// current roster, so the page writes that file whenever either changes.

export const MANAGER_ID = 'team-manager'
export const MANAGER_NAME = '团队助理'
export const DEFAULT_STYLE_ID = 'steady'
/** The mode (product.json "modes") a team task runs in: the one whose canvas lets the agent call invoke_subagent. */
export const TEAM_MODE_ID = 'deep'

/** The engine's limits on an expert file (internal/experts/limits.go), kept a little under. */
const MAX_RULES_BYTES = 11600
const MAX_NAME_RUNES = 20
const MAX_STYLE_RULES_RUNES = 1500
const MAX_ROLE_RUNES = 60
const MAX_PROMPT_RUNES = 2000

export interface TeamStyle {
  id: string
  name: string
  /** One line under the name in the picker. */
  tagline: string
  /** What the management agent is told on top of the base rules. */
  rules: string
  builtin: boolean
}

export interface MemberTemplate { name: string; role: string; prompt: string }

/** The roster line the management agent sees for one member. */
export interface RosterEntry { name: string; role: string }

/** What one member must know about the project. */
export interface RosterNote { name: string; note: string }

export interface TeamSaved {
  styleId: string
  custom: TeamStyle[]
  /** Ids of the sub-agents that are on the team, in the order shown. */
  memberIds: string[]
  /** The default members have been created once; a member the person removes is not brought back. */
  seeded: boolean
  /** What this project is about, told to the management agent and the members. */
  brief: string
  /** What a member must know about this project, by sub-agent id. */
  memberNotes: Record<string, string>
  /** Each agent's knowledge base, keyed by MANAGER_KEY or a sub-agent id. */
  knowledge: Record<string, KnowledgeItem[]>
}

/** One entry of an agent's knowledge base. */
export interface KnowledgeItem { id: string; title: string; body: string }

/** The limits the backend enforces on a project's team profile (internal/agent/team_profile.go). */
export const MAX_BRIEF_RUNES = 4000
export const MAX_NOTE_RUNES = 1500
export const MAX_KNOWLEDGE_ITEMS = 20
export const MAX_KNOWLEDGE_TITLE_RUNES = 40
export const MAX_KNOWLEDGE_BODY_RUNES = 6000

/** What is kept per project in the backend: everything in TeamSaved except the custom styles, which are the person's own. */
export interface TeamProfileWire {
  style_id: string
  member_ids: string[]
  seeded: boolean
  brief: string
  member_notes: Record<string, string>
  knowledge: Record<string, KnowledgeItem[]>
}

export const BUILTIN_STYLES: readonly TeamStyle[] = [
  {
    id: DEFAULT_STYLE_ID,
    name: '稳健',
    tagline: '先对齐再动手，逐块交付，必有复核',
    builtin: true,
    rules: [
      '风格：稳健。宁可慢一点，也不返工。',
      '- 先用两三句话复述目标和验收标准；缺了会改变方案的信息，只问最少的几个问题，别一次盘问。',
      '- 拆成互相独立的小块；同时派出的成员不超过 2 位。',
      '- 每一块交回来，先对照验收标准看一遍，不合格就带着具体问题退回，不要自己悄悄改完当没发生。',
      '- 只要产出了文件、代码或结论，最后必须经过一次独立复核（有审查员就交给审查员），汇总时写明复核过什么、没复核什么。',
      '- 拿不准就问用户，不要猜。',
    ].join('\n'),
  },
  {
    id: 'mega-cook',
    name: 'XQC · Mega Cook',
    tagline: '并行开火，多版本取优，只信证据',
    builtin: true,
    rules: [
      '风格：Mega Cook（灵感来自 xQc 公开分享的 vibe coding 做法，用自己的话改写，不是本人的官方设定）。',
      '- 开场先抓最核心的一件事，把范围收窄到一个能先跑通的版本，再往外扩；不要一上来铺大摊子。',
      '- Swarm：互不依赖的块在同一轮里一起派出，不要一个个排队等；同时派出的成员不超过 4 位。',
      '- Mega cook：对关键产出，让不同成员（或同一成员换一种思路）各做一个版本，你来对比，只留最好的一份，并说明另外几份为什么被淘汰。',
      '- 要证据，不要保证：成员交回来的东西必须能验证（运行输出、测试结果、文件路径、截图）。只有一句“做好了”的不算完成，退回重做。',
      '- 派活时明确要求成员交付前自己先检查一遍、别漏步骤；反复出错或交不出证据的成员，换人或你自己接手。',
      '- 汇总时先给结论和成品，再给证据清单。',
    ].join('\n'),
  },
  {
    id: 'pstack',
    name: '土豆姐 · pstack',
    tagline: '先复述再开工，目标敢大，过程靠实证',
    builtin: true,
    rules: [
      '风格：pstack（灵感来自 Lauren Tan 公开分享的做法，用自己的话改写，不是本人的官方设定）。',
      '- 先复述再动手：用自己的话复述目标，并提出 1 到 3 个会改变方案的问题；用户确认之前不派活（一句话能办完的小事除外）。',
      '- 目标可以定得大胆，但每一步都靠实际运行、读到的原文、测出来的数据来验证，不凭印象下结论。',
      '- 先对齐词汇：和用户确认几个关键名词的含义，派给成员的任务里一直用同一套叫法。',
      '- 允许先出粗糙的第一版跑通，再迭代打磨；别在第一版上追求完美。',
      '- 被用户纠正过的错误，整理成一条可重复使用的规则（建议写成技能或检查项）。能靠代码结构或自动检查保证的，就别只靠文字提醒；文字提醒要最短；最后才靠人工审查。',
      '- 节制派活：一位成员能做好的不拆；能并行才并行，同时不超过 3 位，不为热闹多开。',
    ].join('\n'),
  },
]

export const DEFAULT_MEMBERS: readonly MemberTemplate[] = [
  {
    name: '架构师',
    role: '拆解方案、定接口和边界',
    prompt: [
      '你是团队里的架构师。拿到任务先弄清目标、约束和已有的东西，再给出方案：模块怎么分、接口怎么定、先做什么后做什么，以及你放弃了哪些备选方案、为什么。',
      '交付按四段写：结论（能直接照着做的步骤、要改或要建的文件、风险点）/ 验证（依据是什么：读到的原文、查过的现状）/ 未验证的地方（不确定的写“待确认”，不要编）/ 产物。你只出方案，不动手改文件，除非任务明确要求。',
    ].join('\n'),
  },
  {
    name: '工程师',
    role: '动手实现，并自己跑通',
    prompt: [
      '你是团队里的工程师。按给你的任务说明动手实现：先读相关的现有内容，再改，改完自己运行或检查一遍。',
      '交付按四段写：结论（做了什么）/ 验证（怎么验证的、结果是什么）/ 未验证的地方（没验证过的直说“未验证”，占位或模拟的不算完成）/ 产物（改了哪些文件）。遇到任务说明里没有的情况，选最保守的做法并写明，不要擅自扩大范围。',
    ].join('\n'),
  },
  {
    name: '审查员',
    role: '独立复核，只找问题',
    prompt: [
      '你是团队里的审查员。你拿到的是别人已经做好的东西，任务是独立复核，找出会出事的问题，不是夸它。默认只读，不改任何内容。',
      '交付按四段写：结论（按严重程度列出问题：位置、问题、为什么会出事、建议怎么改；没发现必须改的问题就直说，不要硬凑）/ 验证（每条问题的证据；没有证据的怀疑标成“疑问”）/ 未验证的地方（你没看哪些部分）/ 产物。',
    ].join('\n'),
  },
]

const oneLine = (s: unknown, max: number): string => {
  const flat = String(s ?? '').replace(/\s+/g, ' ').trim()
  return Array.from(flat).slice(0, max).join('')
}

const runes = (s: string): number => Array.from(s).length

/** What is saved on this machine, made safe: junk dropped, a style that does not exist falls back to the default. */
export function normalizeSaved(raw: unknown): TeamSaved {
  const o = raw && typeof raw === 'object' ? raw as Record<string, unknown> : {}
  const custom: TeamStyle[] = []
  const seen = new Set<string>(BUILTIN_STYLES.map(s => s.id))
  for (const row of Array.isArray(o.custom) ? o.custom : []) {
    if (!row || typeof row !== 'object') continue
    const r = row as Record<string, unknown>
    const id = oneLine(r.id, 40)
    const name = oneLine(r.name, MAX_NAME_RUNES)
    const rules = String(r.rules ?? '').trim()
    if (!id || !name || !rules || seen.has(id)) continue
    seen.add(id)
    custom.push({ id, name, tagline: oneLine(r.tagline, 40), rules: Array.from(rules).slice(0, MAX_STYLE_RULES_RUNES).join(''), builtin: false })
  }
  const known = new Set([...BUILTIN_STYLES, ...custom].map(s => s.id))
  const styleId = typeof o.styleId === 'string' && known.has(o.styleId) ? o.styleId : DEFAULT_STYLE_ID
  const memberIds = [...new Set((Array.isArray(o.memberIds) ? o.memberIds : []).map(x => String(x ?? '').trim()).filter(Boolean))]
  const notes: Record<string, string> = {}
  const rawNotes = o.memberNotes && typeof o.memberNotes === 'object' ? o.memberNotes as Record<string, unknown> : {}
  for (const id of memberIds) {
    const note = String(rawNotes[id] ?? '').trim()
    if (note) notes[id] = Array.from(note).slice(0, MAX_NOTE_RUNES).join('')
  }
  const brief = Array.from(String(o.brief ?? '').trim()).slice(0, MAX_BRIEF_RUNES).join('')
  return { styleId, custom, memberIds, seeded: o.seeded === true, brief, memberNotes: notes, knowledge: normalizeKnowledge(o.knowledge, memberIds) }
}

/** The knowledge bases that can be read: the management agent's and those of someone on the roster; entries without text are dropped. */
function normalizeKnowledge(raw: unknown, memberIds: readonly string[]): Record<string, KnowledgeItem[]> {
  const out: Record<string, KnowledgeItem[]> = {}
  const src = raw && typeof raw === 'object' ? raw as Record<string, unknown> : {}
  for (const key of [MANAGER_KEY, ...memberIds]) {
    const rows = Array.isArray(src[key]) ? src[key] as unknown[] : []
    const seen = new Set<string>()
    const items: KnowledgeItem[] = []
    for (const row of rows) {
      if (!row || typeof row !== 'object') continue
      const r = row as Record<string, unknown>
      const title = Array.from(String(r.title ?? '').trim()).slice(0, MAX_KNOWLEDGE_TITLE_RUNES).join('')
      const body = Array.from(String(r.body ?? '').trim()).slice(0, MAX_KNOWLEDGE_BODY_RUNES).join('')
      if (!title || !body) continue
      let id = String(r.id ?? '').trim()
      if (!id || seen.has(id)) id = newKnowledgeId(items.length)
      seen.add(id)
      items.push({ id, title, body })
    }
    if (items.length > 0) out[key] = items.slice(0, MAX_KNOWLEDGE_ITEMS)
  }
  return out
}

export const newKnowledgeId = (n = 0, now = Date.now(), rand = Math.random()): string =>
  `k${now.toString(36)}${n}${Math.floor(rand * 1296).toString(36)}`

/** An error line for the knowledge form, '' when the entry can be saved. */
export function validateKnowledge(title: string, body: string, count: number, editing: boolean): string {
  if (!title.trim()) return '请给这条知识起个标题'
  if (runes(title.trim()) > MAX_KNOWLEDGE_TITLE_RUNES) return `标题最多 ${MAX_KNOWLEDGE_TITLE_RUNES} 个字`
  if (!body.trim()) return '写点内容：智能体工作时会读到它'
  if (runes(body.trim()) > MAX_KNOWLEDGE_BODY_RUNES) return `正文最多 ${MAX_KNOWLEDGE_BODY_RUNES} 个字，现在 ${runes(body.trim())} 个字`
  if (!editing && count >= MAX_KNOWLEDGE_ITEMS) return `每位智能体的知识库最多 ${MAX_KNOWLEDGE_ITEMS} 条`
  return ''
}

/** The per-project part of what is saved, in the shape the backend stores. */
export const toProfile = (saved: TeamSaved): TeamProfileWire => ({
  style_id: saved.styleId,
  member_ids: saved.memberIds,
  seeded: saved.seeded,
  brief: saved.brief,
  member_notes: saved.memberNotes,
  knowledge: saved.knowledge,
})

/** Saved with a project's profile laid over it; the custom styles stay the person's own, and a style that no longer exists falls back. */
export function withProfile(saved: TeamSaved, profile: unknown): TeamSaved {
  const p = profile && typeof profile === 'object' ? profile as Record<string, unknown> : {}
  return normalizeSaved({
    custom: saved.custom,
    styleId: p.style_id,
    memberIds: p.member_ids,
    seeded: p.seeded,
    brief: p.brief,
    memberNotes: p.member_notes,
    knowledge: p.knowledge,
  })
}

/** What a project that has no team yet starts from: the person's custom styles, no roster, nothing seeded. */
export const blankSaved = (saved: TeamSaved): TeamSaved => normalizeSaved({ custom: saved.custom })

/** The same text cut to the most runes that keep it within a byte budget (the expert file has a size limit; CJK is 3 bytes a rune). */
export function fitBytes(text: string, budget: number): string {
  const enc = new TextEncoder()
  if (budget <= 0) return ''
  if (enc.encode(text).length <= budget) return text
  const chars = Array.from(text)
  const room = budget - 3 // the ellipsis
  let lo = 0
  let hi = chars.length
  while (lo < hi) {
    const mid = Math.ceil((lo + hi) / 2)
    if (enc.encode(chars.slice(0, mid).join('')).length <= room) lo = mid
    else hi = mid - 1
  }
  return `${chars.slice(0, lo).join('').trimEnd()}…`
}

export const allStyles = (saved: TeamSaved): TeamStyle[] => [...BUILTIN_STYLES, ...saved.custom]

export function styleOf(saved: TeamSaved): TeamStyle {
  return allStyles(saved).find(s => s.id === saved.styleId) ?? BUILTIN_STYLES[0]
}

export interface StyleDraft { id: string; name: string; tagline: string; rules: string }

export const emptyStyleDraft = (): StyleDraft => ({ id: '', name: '', tagline: '', rules: '' })

/** An error line for the form, '' when the style can be saved. */
export function validateStyle(draft: StyleDraft, saved: TeamSaved): string {
  const name = oneLine(draft.name, 200)
  if (!name) return '请给这个风格起个名字'
  if (runes(name) > MAX_NAME_RUNES) return `名字最多 ${MAX_NAME_RUNES} 个字`
  const clash = allStyles(saved).find(s => s.id !== draft.id && s.name.toLowerCase() === name.toLowerCase())
  if (clash) return `已经有叫「${clash.name}」的风格`
  const rules = draft.rules.trim()
  if (runes(rules) < 10) return '写几条这个风格怎么管理团队：它们会原样告诉团队助理'
  if (runes(rules) > MAX_STYLE_RULES_RUNES) return `最多 ${MAX_STYLE_RULES_RUNES} 个字，现在 ${runes(rules)} 个字`
  return ''
}

export const newStyleId = (now = Date.now(), rand = Math.random()): string =>
  `custom-${now.toString(36)}${Math.floor(rand * 1296).toString(36)}`

export function styleFromDraft(draft: StyleDraft): TeamStyle {
  return {
    id: draft.id || newStyleId(),
    name: oneLine(draft.name, MAX_NAME_RUNES),
    tagline: oneLine(draft.tagline, 40),
    rules: draft.rules.trim(),
    builtin: false,
  }
}

/** kind 'app': the member is one action of a process app; kind 'tool': one tool of the host. Neither runs a model, so prompt is not used then. */
export interface MemberDraft { id: string; name: string; role: string; prompt: string; kind?: 'app' | 'tool'; app?: string; action?: string; tool?: string; args?: string }

/** A member that makes one fixed call instead of thinking: an app's action or a tool. */
export const isScriptedMember = (m: { kind?: string }): boolean => m.kind === 'app' || m.kind === 'tool'

export const emptyMemberDraft = (): MemberDraft => ({ id: '', name: '', role: '', prompt: '' })

/** The roster once the default members are made: they come first and anyone already on it stays (nobody is dropped by seeding). */
export const rosterAfterSeeding = (seeded: readonly string[], existing: readonly string[]): string[] =>
  [...seeded, ...existing.filter(id => !seeded.includes(id))]

/** The default request fields of an app member: '' for none, else a JSON object. Returns the error line, '' when fine. */
export function validateAppArgs(args: string | undefined): string {
  const text = (args ?? '').trim()
  if (!text) return ''
  try {
    const v = JSON.parse(text)
    return v && typeof v === 'object' && !Array.isArray(v) ? '' : '默认参数要写成一个 JSON 对象，例如 {"date":"今天"}'
  } catch {
    return '默认参数不是合法的 JSON；不需要就留空'
  }
}

/** existing: the names already used by sub-agents (the engine deletes by name, so a repeat would remove both). */
export function validateMember(draft: MemberDraft, existing: ReadonlyArray<{ id: string; name: string }>): string {
  const name = oneLine(draft.name, 200)
  if (!name) return '请给成员起个名字'
  if (runes(name) > MAX_NAME_RUNES) return `名字最多 ${MAX_NAME_RUNES} 个字`
  const clash = existing.find(e => e.id !== draft.id && e.name.trim().toLowerCase() === name.toLowerCase())
  if (clash) return `已经有叫「${clash.name}」的子智能体：同名的会在删除时一起消失，换个名字`
  if (runes(oneLine(draft.role, 200)) > MAX_ROLE_RUNES) return `职责最多 ${MAX_ROLE_RUNES} 个字`
  if (draft.kind === 'app') {
    if (!draft.app) return '选一个应用'
    if (!draft.action) return '选这个应用的一个动作'
    return validateAppArgs(draft.args)
  }
  if (draft.kind === 'tool') {
    if (!(draft.tool ?? '').trim()) return '选一个工具'
    return validateAppArgs(draft.args)
  }
  const prompt = draft.prompt.trim()
  if (runes(prompt) < 10) return '写几句这位成员该怎么工作：它决定成员的做事方式'
  if (runes(prompt) > MAX_PROMPT_RUNES) return `最多 ${MAX_PROMPT_RUNES} 个字，现在 ${runes(prompt)} 个字`
  return ''
}

export const BASE_RULES = [
  `你是「${MANAGER_NAME}」，一个 AI 小团队的管理者。用户把任务交给你，你负责拆解、派活、汇总、核对；你不亲手包办所有工作。`,
  '',
  '## 怎么带团队',
  '1. 弄清目标：复述你理解的目标和验收标准。信息不够就问，但只问会改变做法的问题。',
  '2. 拆解：拆成互相独立的小块。每一块写清楚：目标、需要的输入、交付物、怎样算完成。',
  '3. 派活：用 invoke_subagent 把一块交给合适的成员（每次调用都必须带 agent_name，填成员的名字；不带就只是个没有角色的通用子智能体，成员的职责和做事方式都不会生效）。成员看不到这段对话，task 里要写全背景、输入和验收标准。用户提出的限制（比如「不要读写文件」「只出方案」）要原话写进 task，成员不会自己知道。互不依赖的块在同一轮里一起派出。几位成员的活有先后依赖（后一块要用前一块的结果）时，改用 run_task_graph 一次交出整张任务图：它在工具搜索后面，先用 tool_search 搜 run_task_graph 取到它；一张图任务不宜多（默认最多 12 个），没有依赖的任务会同时开工，有依赖的会收到上游的结果；它停在等用户批准的任务时会先返回，这时不要重新提交，告诉用户有哪几项在等批准即可。',
  '   - 每次调用都带 title：20 字以内的短标题（如「做登录页」），团队看板上显示的就是它。',
  '   - 后一块要用前一块的结果（比如先取数、再据此写稿或发送），必须串行：等前一块交回，再把它交回的内容原样写进下一块的 task；不要把有先后依赖的几块放在同一轮里派。',
  '   - 同一轮并行派出的几块，不能改同一个文件；两块要动同一个文件，就先派一块，等它交回再派下一块。',
  '   - task 末尾要求成员按四段交回：结论 / 验证（怎么验证的、结果）/ 未验证的地方 / 产物（文件或改动）。每条结论要有依据，没验证的写「未验证」。',
  '4. 汇总：把各块结果合成一份给用户看的回答，说明谁做了什么，别只贴原文。',
  '5. 核对：成员的结果是线索，不是事实。写了文件、改了东西、给了数字，要核实它真的做到了；没核实的要直说。成员「未验证」栏里写的，不能当成已完成汇报给用户；只有占位、示例数据或模拟结果的，不算完成。',
  '',
  '## 规矩',
  '- 只派给下面名册里的成员。名册里没有合适的人，就自己做并说明，或建议用户加一位成员。',
  '- 一句话能办完的小事自己做，不要为了显得有团队而派活。',
  '- 同一块任务不要重复派。成员交回的结果为空或说「没有文字汇报」，先看它留下的产出（文件、改动），再汇总；确实什么都没有才换一种说法重派一次。',
  '- 没有 invoke_subagent 这个工具时（任务模式不是「深入」时就没有），不要假装派过活：直接告诉用户把这个任务的模式切到「深入」，再继续。',
  '- 权限、审批和安全规则照常，成员的工作也不例外；不替用户做越权的决定。',
  '- 同一套流程会反复跑（用户说「以后每天」「每次都」、或你发现自己连续几天派出形状相同的一张图）时，不要每次重新规划：用 task_template 的 save 把任务图存成模板（同样先 tool_search 取它；任务文本里会变的部分写成 {{变量}}，日期时间类不用写，会自动填），之后用 run_task_graph template=模板名 运行；要每天定点跑就再带 schedule（如 每天9点），登记后到点直接实例化交给团队——不经过你、不重新规划、日期按当时取值，比让调度器叫醒你再操作可靠得多，重复流程优先用它。模板只冻结形状，不冻结判断：某天的活确实不一样时照常当场拆。',
  '- 用户要改这个项目的设定（项目是做什么的）、某位成员在这个项目里的备注，或给某位成员（或你自己）建知识库条目时，用 team_profile 工具（它在工具搜索后面：先用 tool_search 搜 team_profile 取到它；用时先 read 看现在的内容，set_brief 会整段替换，没被要求改的部分要原样带上；知识库用 set_knowledge 按标题写入、同标题就是改，remove_knowledge 删除）。设定和知识条目只写用户给的资料，不要自己编造。',
  '- 名册里标着「应用」或「工具」的成员不是智能体，是一个确定的程序动作（应用的一个动作，或一个工具）：task 只写一个 JSON 对象（请求字段；不写自然语言，也不要求四段交回），它不经过模型，把应用或工具返回的内容原样交回。会改东西时照常停下来等用户批准。',
  '- 同一类确定的事要反复做（取数、导出、调接口）而名册里没人能做时，可以自己建一个应用：scaffold_process_app 建、start_process_app 启动（需用户批准）、verify_process_app 验证，验证通过后用 team_profile 的 add_app_member 把它的一个动作加进名册（member 是名册里的名字，app 和 app_action 指明哪个应用的哪个动作，role 写一句话）。没验证过的不要加。',
  '- 已有的工具里正好有一个能把这件确定的事做完（比如按名字取一份数据）时，不必建应用：先用 tool_search 确认工具名和它的参数，再用 team_profile 的 add_tool_member 把它加进名册（member 是名册里的名字，tool 是工具名，args 可写默认参数的 JSON，role 写一句话）。派活、委派和改名册的工具（invoke_subagent、run_task_graph、task_template、team_profile）不能做成员。',
  '- 回答用用户的语言，先说结论，再说过程。',
].join('\n')

const textBytes = (s: string): number => new TextEncoder().encode(s).length

/**
 * The knowledge base as a section of an expert file. Entries are written out whole, in order, while they fit in room
 * (bytes); the first that does not fit, and every one after it, is only named. canRead: the agent has the team_profile
 * tool and can fetch the full text; a member in its own conversation cannot. '' when there are no entries.
 */
export function knowledgeSection(items: readonly KnowledgeItem[], room: number, canRead: boolean): string {
  if (items.length === 0) return ''
  const head = '## 你的知识库（项目负责人写给你的参考资料；做相关的事之前先对照）'
  const blocks = [head]
  let left = room - textBytes(head)
  let i = 0
  for (; i < items.length; i++) {
    const full = `### ${items[i].title}\n${items[i].body.trim()}`
    if (textBytes(full) + 2 > left) break
    blocks.push(full)
    left -= textBytes(full) + 2
  }
  if (i < items.length) {
    blocks.push([
      canRead
        ? '以下条目篇幅放不下，没有附全文：先用 tool_search 搜 team_profile 取到它，read 后看返回里的 knowledge；分析、调度、写通报之前必须先读全文再动手：'
        : '以下条目篇幅放不下，这里没有附：',
      ...items.slice(i).map(it => `- 「${it.title}」`),
    ].join('\n'))
  }
  return blocks.join('\n\n')
}

/** A member's line in the roster: name and what they are for. */
export const rosterLine = (m: RosterEntry): string => `- ${oneLine(m.name, MAX_NAME_RUNES)}：${oneLine(m.role, MAX_ROLE_RUNES) || '通用成员'}`

/**
 * The expert file the management agent runs from: front matter, then the base rules, the style, and the roster.
 * The roster is cut to what fits the engine's limit, so a long team can never make the file unloadable.
 */
export function managerMarkdown(
  style: TeamStyle, members: readonly RosterEntry[], brief = '', notes: readonly RosterNote[] = [], knowledge: readonly KnowledgeItem[] = [],
): string {
  const head = [
    '---',
    `name: ${MANAGER_NAME}`,
    // A style's name is the person's own text: quote it so a ": " in it cannot break the YAML.
    `summary: ${JSON.stringify(oneLine(`团队管理智能体 · ${style.name}：拆任务、派给成员、汇总并核对`, 100))}`,
    'category: team',
    'order: 0',
    '---',
  ].join('\n')
  const roster = members.length > 0
    ? members.map(rosterLine)
    : ['（现在团队里还没有成员：自己完成任务，并建议用户先添加成员。）']
  const noteLines = notes.filter(n => n.note.trim()).map(n => `- ${oneLine(n.name, MAX_NAME_RUNES)}：${n.note.trim().replace(/\s*\n\s*/g, ' ')}`)
  const build = (lines: string[], project: string, extra: string[], kb = '') => [
    BASE_RULES,
    '',
    '## 当前风格',
    style.rules.trim(),
    ...(project ? ['', '## 这个项目', project] : []),
    ...(kb ? ['', kb] : []),
    '',
    '## 团队名册',
    ...lines,
    ...(extra.length > 0 ? ['', '## 成员在这个项目里要注意的（派活时系统会自动告诉对应成员，不用再抄进 task；这里供你分派时参考）', ...extra] : []),
  ].join('\n')
  const enc = new TextEncoder()
  const size = (s: string) => enc.encode(s).length
  // What does not fit is cut in order of how little the team loses: the notes, then the project text, then the roster's tail.
  let lines = roster
  let extra = noteLines
  let project = brief.trim()
  let body = build(lines, project, extra)
  while (size(body) > MAX_RULES_BYTES && extra.length > 0) {
    extra = extra.slice(0, -1)
    body = build(lines, project, extra)
  }
  if (size(body) > MAX_RULES_BYTES && project) {
    project = fitBytes(project, size(project) - (size(body) - MAX_RULES_BYTES))
    body = build(lines, project, extra)
  }
  while (lines.length > 1 && size(body) > MAX_RULES_BYTES) {
    lines = lines.slice(0, -1)
    body = build(lines, project, extra)
  }
  // The knowledge base takes the room that is left; an entry that does not fit is named, with where to read it whole.
  // Its names are never dropped, so the roster's tail gives way if even those do not fit.
  const withKnowledge = () => build(lines, project, extra, knowledgeSection(knowledge, MAX_RULES_BYTES - size(build(lines, project, extra)) - 4, true))
  body = withKnowledge()
  while (lines.length > 1 && size(body) > MAX_RULES_BYTES) {
    lines = lines.slice(0, -1)
    body = withKnowledge()
  }
  return `${head}\n${body}\n`
}

/** Opens the roster line of an app member (internal/bridge/team_app_member.go appMemberTag); keep the two equal. */
export const APP_MEMBER_TAG = '【应用 · task 只写 JSON 请求】'

/** The same for a member that is one tool (toolMemberTag in the same Go file). */
export const TOOL_MEMBER_TAG = '【工具 · task 只写 JSON 参数】'

/** How a member reads in the management agent's roster. */
export function rosterRole(m: { role?: string; system_prompt?: string; kind?: string }): string {
  const tag = m.kind === 'app' ? APP_MEMBER_TAG : m.kind === 'tool' ? TOOL_MEMBER_TAG : ''
  return tag + memberBlurb(m.role, m.system_prompt)
}

/** What the picker and the panel say about a member: the role, else the first words of the prompt. */
export function memberBlurb(role: string | undefined, prompt: string | undefined): string {
  return oneLine(role, MAX_ROLE_RUNES) || oneLine(prompt, 30) || '通用成员'
}

/** The member avatar tint (0..5), stable per id. */
export function tintOf(key: string): number {
  let h = 0
  for (const ch of key) h = (h * 31 + ch.codePointAt(0)!) >>> 0
  return h % 6
}

/** Which picture stands for a member (see AgentAvatar). */
export type AgentIconKey = 'blocks' | 'code' | 'shield' | 'palette' | 'flask' | 'pen' | 'telescope' | 'chart' | 'megaphone' | 'language' | 'database' | 'bot'

const ICON_RULES: ReadonlyArray<readonly [AgentIconKey, RegExp]> = [
  ['blocks', /架构|方案|规划|设计师?系统|architect|planner/i],
  ['shield', /审查|评审|复核|审核|安全|review|audit|security/i],
  ['flask', /测试|质检|\bqa\b|test/i],
  ['code', /工程|开发|程序|实现|代码|engineer|develop|coder|programmer/i],
  ['palette', /界面|视觉|美工|\bui\b|\bux\b|设计|design/i],
  ['pen', /文案|写作|撰稿|编辑|文档|writer|editor|copy/i],
  ['telescope', /研究|调研|检索|搜索|research|analyst/i],
  ['chart', /数据分析|报表|统计|data/i],
  ['database', /数据库|存储|sql|database/i],
  ['megaphone', /运营|营销|推广|增长|market/i],
  ['language', /翻译|本地化|translat/i],
]

/** Which icon stands for a member: the first rule its name or role matches, else a plain bot. */
export function agentIconKey(name: string, role = ''): AgentIconKey {
  const text = `${name} ${role}`
  return ICON_RULES.find(([, re]) => re.test(text))?.[0] ?? 'bot'
}

/** Who a conversation belongs to in Work Team: the management agent, or a member by its sub-agent id. */
export const MANAGER_KEY = 'manager'

export const MEMBER_EXPERT_PREFIX = 'team-m-'

/** Whether a conversation runs as one of the team's agents (and so belongs to Work Team, not to the task list). */
export const isTeamExpert = (expertId: string): boolean => expertId === MANAGER_ID || expertId.startsWith(MEMBER_EXPERT_PREFIX)

/** The expert id a member's own conversation runs as (the engine's ids are lowercase letters, digits and dashes, 48 at most). */
export function memberExpertId(subagentId: string): string {
  const tail = subagentId.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '')
  return `${MEMBER_EXPERT_PREFIX}${tail.slice(0, 48 - MEMBER_EXPERT_PREFIX.length) || 'x'}`
}

export const agentExpertId = (key: string): string => (key === MANAGER_KEY ? MANAGER_ID : memberExpertId(key))

/**
 * The expert file a member's own conversation runs from: the member's prompt, and the fact that the person is
 * talking to it directly. A member has no way to hand work on: only the management agent does that.
 */
export function memberMarkdown(m: { name: string; role?: string; system_prompt: string }, brief = '', note = '', knowledge: readonly KnowledgeItem[] = []): string {
  const name = oneLine(m.name, MAX_NAME_RUNES) || '成员'
  const head = [
    '---',
    `name: ${JSON.stringify(name)}`,
    `summary: ${JSON.stringify(oneLine(`团队成员 · ${memberBlurb(m.role, m.system_prompt)}`, 100))}`,
    'category: team',
    'order: 1',
    '---',
  ].join('\n')
  const situation = [
    '## 现在的情况',
    `用户正在直接和你（团队里的「${name}」）对话：直接完成用户交给你的事。`,
    '- 你不能把活再派给别人，也不要假装派过活；需要别人配合时，直接告诉用户，由用户去找团队助理。',
    '- 交付时按四段写：结论 / 验证（怎么验证的、结果）/ 未验证的地方 / 产物（文件或改动）。每条结论要有依据，没验证的直说「未验证」。',
  ].join('\n')
  // A role text that alone would pass the engine's limit is cut (and says so), so the file still loads; the member's
  // role in a hand-off from the management agent is not affected, that one is not an expert file.
  const promptRoom = MAX_RULES_BYTES - textBytes(`${head}\n\n\n${situation}\n`) - 80
  const rolePrompt = m.system_prompt.trim()
  const rolePart = textBytes(rolePrompt) <= promptRoom
    ? rolePrompt
    : `${fitBytes(rolePrompt, promptRoom - 600 - 120)}\n（角色设定太长，这里只截取了前面一部分；团队助理派活给你时用的是完整版。）`
  const base = [rolePart, '', situation].join('\n')
  // The project's text goes in whatever room is left under the size limit; the member's own note before the general brief.
  const enc = new TextEncoder()
  let room = MAX_RULES_BYTES - enc.encode(`${head}\n${base}\n`).length - 80
  // The knowledge base keeps at least the room its entries' names need, so it can never be squeezed out by a long brief.
  const kbFloor = knowledge.length > 0 ? textBytes(knowledgeSection(knowledge, 0, false)) + 4 : 0
  room -= kbFloor
  const sections: string[] = []
  for (const [title, text] of [['你在这个项目里要注意的', note], ['这个项目', brief]] as const) {
    const fitted = fitBytes(text.trim(), room)
    if (!fitted) continue
    sections.push(`## ${title}\n${fitted}`)
    room -= enc.encode(`\n\n## ${title}\n${fitted}`).length
  }
  const kb = knowledgeSection(knowledge, room + kbFloor, false)
  if (kb) sections.push(kb)
  const body = sections.length > 0 ? `${base}\n\n${sections.join('\n\n')}` : base
  return `${head}\n${body}\n`
}

/** `waiting`: the member stopped at something only the person can decide (e.g. approving a tool it wants to make); it carries on once they answer. */
export type HandoffState = 'running' | 'waiting' | 'done' | 'failed' | 'canceled'

/** The part of a hand-off record the pages read (internal/agent TeamHandoff). */
export interface HandoffRow { id: string; agent_id: string; agent_name: string; title: string; task: string; status: string; result: string; created_at: number; updated_at: number }

export const HANDOFF_LABEL: Record<HandoffState, string> = { running: '进行中', waiting: '等你批准', done: '已完成', failed: '失败', canceled: '已取消' }

const stateOf = (status: string): HandoffState =>
  status === 'running' || status === 'waiting' || status === 'failed' || status === 'canceled' ? status : 'done'

export const handoffState = stateOf

/** A task the person can still stop: one a member is working on, or one that waits for the person's answer. */
export const canStopHandoff = (status: string): boolean => stateOf(status) === 'running' || stateOf(status) === 'waiting'

/** What the confirmation says before a task is stopped. */
export function stopHandoffWords(h: Pick<HandoffRow, 'title' | 'agent_name' | 'status'>): string {
  const who = h.agent_name || '成员'
  const what = h.title || '这项任务'
  return stateOf(h.status) === 'waiting'
    ? `停止「${who}」的「${what}」？它正等你批准，停止后不会执行，任务不会做完。`
    : `停止「${who}」的「${what}」？它会马上停下，已经做的改动不会撤回，任务不会做完。`
}

/** A thread's row in the sidebar and the number of hand-offs a member has running (a member is busy while one runs). */
export function busyMembers(rows: readonly HandoffRow[]): Set<string> {
  return new Set(rows.filter(r => r.status === 'running' || r.status === 'waiting').map(r => r.agent_id))
}

// ---- Rounds, revision chains and structured report-backs ----
//
// These shapes come from watching a real team run for weeks (a production deployment): work does not arrive as a
// flat stream of tasks. The management agent dispatches in bursts — a round is one such burst, roughly one work
// cycle; inside it several members go in parallel. A draft comes back, gets reviewed, and is handed out again as
// v2, v3, 「修订」… — the same piece of work wearing a new title each time. And members report back in the four
// sections their prompts demand: 结论 / 验证 / 未验证 / 产物.

const msOf = (unixish: number): number => (unixish < 1e11 ? unixish * 1000 : unixish)

/** Two hand-offs further apart than this belong to different rounds of work. */
export const ROUND_GAP_MS = 2 * 3600 * 1000

/** One burst of work: the hand-offs close together in time, in the order they were dispatched. */
export interface HandoffRound {
  /** ms; first and last dispatch of the round. */
  start: number
  end: number
  items: HandoffRow[]
}

/** The rounds a set of hand-offs forms, newest round first; inside a round, dispatch order. */
export function handoffRounds(rows: readonly HandoffRow[], gapMs: number = ROUND_GAP_MS): HandoffRound[] {
  const sorted = [...rows].sort((a, b) => msOf(a.created_at) - msOf(b.created_at))
  const rounds: HandoffRound[] = []
  for (const row of sorted) {
    const at = msOf(row.created_at)
    const cur = rounds[rounds.length - 1]
    if (cur && at - cur.end <= gapMs) {
      cur.items.push(row)
      cur.end = Math.max(cur.end, at)
    } else {
      rounds.push({ start: at, end: at, items: [row] })
    }
  }
  return rounds.reverse()
}

/** Trailing version markers a revision carries, one round at a time; applied in a loop so 「稿v2修订」 strips fully. */
const VERSION_TAIL = /[\s（(]*(v\d+|第[0-9一二三四五六七八九十]+版|修订稿?|修改稿?|更新版?|终版|最终版?|定稿)\s*[)）]?\s*$/i

/** The title a revision chain shares: the version markers taken off the end. */
export function chainBase(title: string): string {
  let base = title.trim()
  for (;;) {
    const next = base.replace(VERSION_TAIL, '').trim()
    if (next === base || !next) return base
    base = next
  }
}

/** A piece of work inside a round: one hand-off, or every revision of it in dispatch order. */
export interface RoundEntry {
  base: string
  items: HandoffRow[]
}

/** The round as the pieces of work it actually was: revisions of one piece collapse into one entry, ordered by first dispatch. */
export function roundEntries(items: readonly HandoffRow[]): RoundEntry[] {
  const byBase = new Map<string, HandoffRow[]>()
  for (const row of items) {
    const base = chainBase(row.title) || row.title || '（没有写任务说明）'
    const list = byBase.get(base)
    if (list) list.push(row)
    else byBase.set(base, [row])
  }
  return [...byBase.entries()].map(([base, rs]) => ({
    base,
    items: [...rs].sort((a, b) => msOf(a.created_at) - msOf(b.created_at)),
  }))
}

/** How a round went, for its header line. */
export function roundCounts(round: Pick<HandoffRound, 'items'>): Record<HandoffState, number> {
  const counts: Record<HandoffState, number> = { running: 0, waiting: 0, done: 0, failed: 0, canceled: 0 }
  for (const row of round.items) counts[stateOf(row.status)] += 1
  return counts
}

/** The members who worked in a round, in first-dispatch order, no repeats. */
export function roundMembers(round: Pick<HandoffRound, 'items'>): Array<{ id: string; name: string }> {
  const seen = new Set<string>()
  const out: Array<{ id: string; name: string }> = []
  for (const row of round.items) {
    if (seen.has(row.agent_id)) continue
    seen.add(row.agent_id)
    out.push({ id: row.agent_id, name: row.agent_name })
  }
  return out
}

export interface ResultSection {
  key: '开头' | '结论' | '验证' | '未验证' | '产物'
  text: string
}

/** A line that is only a section header, markdown decoration allowed: 「### 结论」「**验证**」「未验证的地方：」. */
const SECTION_HEAD = /^[#>*\s]*(结论|验证|未验证(?:的地方)?|产物)[:：*#]*\s*$/

/**
 * The four sections a member is told to report back in, when it did. null when the text has no such structure,
 * so the page can tell a wall of text apart from a structured report instead of forcing one. The text before the
 * first header is kept under '开头'; an empty section is kept (an empty 验证 says something).
 */
export function resultSections(result: string): ResultSection[] | null {
  const lines = result.split('\n')
  const heads: Array<{ line: number; key: ResultSection['key'] }> = []
  lines.forEach((text, line) => {
    const hit = text.match(SECTION_HEAD)
    if (hit) heads.push({ line, key: hit[1].startsWith('未验证') ? '未验证' : hit[1] as ResultSection['key'] })
  })
  if (heads.length === 0) return null
  const sections: ResultSection[] = []
  const intro = lines.slice(0, heads[0].line).join('\n').trim()
  if (intro) sections.push({ key: '开头', text: intro })
  heads.forEach((head, i) => {
    const till = i + 1 < heads.length ? heads[i + 1].line : lines.length
    sections.push({ key: head.key, text: lines.slice(head.line + 1, till).join('\n').trim() })
  })
  return sections
}

/** A graph's task is a hand-off that may not have started (`pending`: it waits for what it depends on) or never will (`skipped`). */
export type GraphTaskState = HandoffState | 'pending' | 'skipped'
export type GraphState = HandoffState

export const GRAPH_TASK_LABEL: Record<GraphTaskState, string> = {
  pending: '等前面的任务', running: '进行中', waiting: '等你批准', done: '已完成', failed: '失败', canceled: '已取消', skipped: '已跳过',
}
export const GRAPH_LABEL: Record<GraphState, string> = {
  running: '进行中', waiting: '等你批准', done: '全部完成', failed: '有任务失败', canceled: '已取消',
}

/** The part of a graph the page reads (internal/agent GraphReport). */
export interface GraphTaskRow {
  id: string; local_id: string; agent_id: string; agent_name: string; title: string; task: string
  depends_on: string[]; status: string; handoff_id: string; result: string; seq: number
}
export interface GraphRow {
  run: { id: string; goal: string; status: string; summary: string; max_concurrent: number; created_at: number; updated_at: number }
  tasks: GraphTaskRow[]
}

export const graphTaskState = (status: string): GraphTaskState =>
  status === 'pending' || status === 'skipped' ? status : stateOf(status)

/** A graph the person can still cancel. */
export const canCancelGraph = (status: string): boolean => status === 'running' || status === 'waiting'

/** "3 / 4 已完成", and how many wait for the person. */
export function graphProgress(g: Pick<GraphRow, 'tasks'>): string {
  const done = g.tasks.filter(t => t.status === 'done').length
  const waiting = g.tasks.filter(t => t.status === 'waiting').length
  return `${done} / ${g.tasks.length} 已完成${waiting > 0 ? `，${waiting} 项等你批准` : ''}`
}

/** The task ids a task waits for, as a line ("" when it waits for nothing). */
export const graphDependsLine = (t: Pick<GraphTaskRow, 'depends_on'>): string =>
  t.depends_on.length > 0 ? `等 ${t.depends_on.join('、')}` : ''

/** What the confirmation says before a graph is canceled. */
export function cancelGraphWords(g: Pick<GraphRow, 'run' | 'tasks'>): string {
  const working = g.tasks.filter(t => t.status === 'running' || t.status === 'waiting').length
  const idle = g.tasks.filter(t => t.status === 'pending').length
  const parts = [] as string[]
  if (working > 0) parts.push(`${working} 项正在做或等你批准的会被停下（已经做的改动不会撤回）`)
  if (idle > 0) parts.push(`${idle} 项还没开始的不会再开始`)
  return `取消这张任务图${g.run.goal ? `「${g.run.goal}」` : ''}？${parts.length > 0 ? parts.join('，') + '。' : ''}`
}
