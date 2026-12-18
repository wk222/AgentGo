// Experts and skills as the page shows them: the engine's lists tidied up, grouped by category, searched.
// Pure and unit-tested.

export interface ExpertCard {
  id: string
  name: string
  summary: string
  category: string
  categoryLabel: string
  /** '' for the built-in ones, so only the ones the person made or the project brought get a tag. */
  sourceLabel: string
  starters: string[]
  skillCount: number
  /** What the round badge shows: the first character of the name (retained as fallback). */
  initial: string
  /** Semantic Lucide icon name mapped per expert role or category. */
  icon: string
  /** 0..5: which of the six soft tints the badge takes, stable per expert. */
  tint: number
  order: number
}

export interface SkillCard {
  /** The engine's id ("skill:office-xlsx"): unique, for keys. */
  id: string
  /** The engine's own name ("office-xlsx"): what the model finds the skill by, and what product.json's lists use. */
  ref: string
  /** What the person reads: the catalog's label, else the engine's name. */
  name: string
  description: string
  scopeLabel: string
  /** Semantic Lucide icon name mapped per skill ref or prefix. */
  icon: string
  /** 0..5: soft tint index, stable per skill ref. */
  tint: number
}

export interface CategoryChip { id: string; label: string; count: number }

const CATEGORY_LABELS: Record<string, string> = {
  office: '办公',
  writing: '写作',
  research: '研究',
  automation: '自动化',
  code: '编程',
  agentgo: '平台',
}
const CATEGORY_ORDER = ['office', 'writing', 'research', 'automation', 'code', 'agentgo']

const EXPERT_ICONS: Record<string, string> = {
  'office-assistant': 'FileText',
  'data-analyst': 'BarChart3',
  'dashboard-builder': 'LayoutDashboard',
  'financial-modeler': 'Calculator',
  'pitch-deck-designer': 'Presentation',
  'paper-writer': 'GraduationCap',
  'document-analyst': 'BookOpenCheck',
  'writing-editor': 'PenTool',
  translator: 'Languages',
  'research-analyst': 'Microscope',
  'automation-planner': 'Workflow',
  'web-operator': 'Globe',
  'connector-engineer': 'Plug',
  'software-engineer': 'Code2',
  'code-reviewer': 'GitPullRequest',
  'bug-hunter': 'Bug',
  'skill-author': 'Wand2',
  'agentgo-guide': 'Compass',
}

const CATEGORY_ICONS: Record<string, string> = {
  office: 'Briefcase',
  writing: 'Feather',
  research: 'Search',
  automation: 'Zap',
  code: 'Terminal',
  agentgo: 'Sparkles',
}

const SKILL_ICONS: Record<string, string> = {
  'office-docx': 'FileText',
  'office-xlsx': 'Table2',
  'office-pptx': 'Presentation',
  'office-report': 'BarChart3',
  'office-dashboard': 'LayoutDashboard',
  'office-financial-model': 'Calculator',
  'office-paper': 'BookOpen',
  'office-pitch-deck': 'Layers',
  'office-minutes': 'NotebookPen',
  'document-qa': 'FileSearch',
  'batch-work': 'Layers',
  'writing-email': 'Mail',
  'writing-plain': 'Feather',
  'resume-tailor': 'UserCheck',
  'webpage-builder': 'Globe',
  'browser-capture': 'MousePointerClick',
}

const SOURCE_LABELS: Record<string, string> = { user: '我的', workspace: '项目', extension: '扩展' }
const SCOPE_LABELS: Record<string, string> = { builtin: '内置', official: '内置', user: '我的', workspace: '项目', project: '项目' }

export const categoryLabel = (category: string): string => CATEGORY_LABELS[category] ?? (category || '其他')

export function expertIconKey(id: string, category: string): string {
  return EXPERT_ICONS[id] ?? CATEGORY_ICONS[category] ?? 'Sparkles'
}

export function skillIconKey(ref: string): string {
  return SKILL_ICONS[ref] ?? 'Wand2'
}

/** Where a category sits in the lists: the known ones in a fixed order, unknown ones after them. */
const categoryRank = (id: string): number => {
  const i = CATEGORY_ORDER.indexOf(id)
  return i < 0 ? CATEGORY_ORDER.length : i
}

function hashOf(s: string): number {
  let h = 0
  for (const ch of s) h = (h * 31 + ch.codePointAt(0)!) >>> 0
  return h
}

/**
 * The reply of ListExperts (or its `experts` array) as cards, without the ids this product leaves out (product.json
 * `experts.hide`). Grouped by category in the usual order (office first), the engine's `order`, then the name, within
 * each group: a flat list then reads as sections instead of mixing writers in among analysts.
 */
export function normalizeExperts(raw: unknown, hide: readonly string[] = []): ExpertCard[] {
  const list = Array.isArray(raw) ? raw : Array.isArray((raw as { experts?: unknown } | null)?.experts) ? (raw as { experts: unknown[] }).experts : []
  const hidden = new Set(hide)
  const out: ExpertCard[] = []
  for (const row of list) {
    if (!row || typeof row !== 'object') continue
    const o = row as Record<string, unknown>
    const id = String(o.id ?? '').trim()
    const name = String(o.name ?? '').trim() || id
    if (!id || hidden.has(id)) continue
    const category = String(o.category ?? '').trim()
    if (category === 'team') continue // Work Team's own agents; they live in that mode, not in this list
    out.push({
      id,
      name,
      summary: String(o.summary ?? '').trim(),
      category,
      categoryLabel: categoryLabel(category),
      sourceLabel: SOURCE_LABELS[String(o.source ?? '')] ?? '',
      starters: Array.isArray(o.starters) ? o.starters.map(s => String(s).trim()).filter(Boolean) : [],
      skillCount: Array.isArray(o.skills) ? o.skills.length : 0,
      initial: (Array.from(name)[0] ?? '?').toUpperCase(),
      icon: expertIconKey(id, category),
      tint: hashOf(id) % 6,
      order: Number.isFinite(Number(o.order)) ? Number(o.order) : 0,
    })
  }
  return out.sort((a, b) =>
    categoryRank(a.category) - categoryRank(b.category) || a.order - b.order || a.name.localeCompare(b.name, 'zh-Hans-CN'))
}

/** "全部" first, then the categories that have experts, in a fixed order with unknown ones at the end. */
export function categoriesOf(cards: ExpertCard[]): CategoryChip[] {
  const counts = new Map<string, number>()
  for (const c of cards) counts.set(c.category, (counts.get(c.category) ?? 0) + 1)
  const chips = [...counts.entries()]
    .sort((a, b) => categoryRank(a[0]) - categoryRank(b[0]) || a[0].localeCompare(b[0]))
    .map(([id, count]) => ({ id, label: categoryLabel(id), count }))
  return [{ id: '', label: '全部', count: cards.length }, ...chips]
}

const matches = (query: string, ...fields: string[]) => {
  const q = query.trim().toLowerCase()
  return !q || fields.some(f => f.toLowerCase().includes(q))
}

export function filterExperts(cards: ExpertCard[], category: string, query: string): ExpertCard[] {
  return cards.filter(c => (!category || c.category === category) && matches(query, c.name, c.summary, c.categoryLabel))
}

/** product.json `skills`: which of the engine's skills to leave out, and a readable name and line for the rest. Keyed by the engine's name. */
export interface SkillCatalog {
  hide?: readonly string[]
  labels?: readonly { id: string; name: string; summary: string }[]
}

/**
 * The reply of ListSkills as cards. The engine's names are ids and its descriptions are written for the model, so a
 * skill the catalog labels shows the label's name and summary (its `ref` stays the engine's name), and one it hides is
 * left out. Any other skill (one the person wrote) shows what the engine says. The labelled ones come first, in the
 * order the catalog lists them (the common office files first); the rest follow by name.
 */
export function normalizeSkills(raw: unknown, catalog: SkillCatalog = {}): SkillCard[] {
  if (!Array.isArray(raw)) return []
  const hidden = new Set(catalog.hide ?? [])
  const labelList = catalog.labels ?? []
  const labels = new Map(labelList.map((l, i) => [l.id, { ...l, rank: i }]))
  const rank = new Map<string, number>()
  const out: SkillCard[] = []
  for (const row of raw) {
    if (!row || typeof row !== 'object') continue
    const o = row as Record<string, unknown>
    const id = String(o.id ?? '').trim()
    if (!id) continue
    const ref = String(o.name ?? '').trim() || id.replace(/^skill:/, '')
    if (hidden.has(ref)) continue
    const label = labels.get(ref)
    rank.set(id, label ? label.rank : labelList.length)
    out.push({
      id,
      ref,
      name: label?.name || ref,
      description: label?.summary || String(o.description ?? '').trim(),
      scopeLabel: SCOPE_LABELS[String(o.scope ?? '').toLowerCase()] ?? '',
      icon: skillIconKey(ref),
      tint: hashOf(ref) % 6,
    })
  }
  return out.sort((a, b) => rank.get(a.id)! - rank.get(b.id)! || a.name.localeCompare(b.name, 'zh-Hans-CN'))
}

/** By words in the name, the description or the engine's name (someone who knows it as "xlsx" can still find it). */
export function filterSkills(cards: SkillCard[], query: string): SkillCard[] {
  return cards.filter(c => matches(query, c.name, c.description, c.ref))
}
