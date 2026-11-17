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
  /** What the round badge shows: the first character of the name. */
  initial: string
  /** 0..5: which of the six soft tints the badge takes, stable per expert. */
  tint: number
  order: number
}

export interface SkillCard {
  id: string
  name: string
  description: string
  scopeLabel: string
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

const SOURCE_LABELS: Record<string, string> = { user: '我的', workspace: '项目' }
const SCOPE_LABELS: Record<string, string> = { builtin: '内置', official: '内置', user: '我的', workspace: '项目', project: '项目' }

export const categoryLabel = (category: string): string => CATEGORY_LABELS[category] ?? (category || '其他')

function hashOf(s: string): number {
  let h = 0
  for (const ch of s) h = (h * 31 + ch.codePointAt(0)!) >>> 0
  return h
}

/** The reply of ListExperts (or its `experts` array) as cards, in the engine's order (`order`, then name). */
export function normalizeExperts(raw: unknown): ExpertCard[] {
  const list = Array.isArray(raw) ? raw : Array.isArray((raw as { experts?: unknown } | null)?.experts) ? (raw as { experts: unknown[] }).experts : []
  const out: ExpertCard[] = []
  for (const row of list) {
    if (!row || typeof row !== 'object') continue
    const o = row as Record<string, unknown>
    const id = String(o.id ?? '').trim()
    const name = String(o.name ?? '').trim() || id
    if (!id) continue
    const category = String(o.category ?? '').trim()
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
      tint: hashOf(id) % 6,
      order: Number.isFinite(Number(o.order)) ? Number(o.order) : 0,
    })
  }
  return out.sort((a, b) => a.order - b.order || a.name.localeCompare(b.name, 'zh-Hans-CN'))
}

/** "全部" first, then the categories that have experts, in a fixed order with unknown ones at the end. */
export function categoriesOf(cards: ExpertCard[]): CategoryChip[] {
  const counts = new Map<string, number>()
  for (const c of cards) counts.set(c.category, (counts.get(c.category) ?? 0) + 1)
  const rank = (id: string) => {
    const i = CATEGORY_ORDER.indexOf(id)
    return i < 0 ? CATEGORY_ORDER.length : i
  }
  const chips = [...counts.entries()]
    .sort((a, b) => rank(a[0]) - rank(b[0]) || a[0].localeCompare(b[0]))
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

/** The reply of ListSkills as cards, by name. */
export function normalizeSkills(raw: unknown): SkillCard[] {
  if (!Array.isArray(raw)) return []
  const out: SkillCard[] = []
  for (const row of raw) {
    if (!row || typeof row !== 'object') continue
    const o = row as Record<string, unknown>
    const id = String(o.id ?? '').trim()
    if (!id) continue
    out.push({
      id,
      name: String(o.name ?? '').trim() || id,
      description: String(o.description ?? '').trim(),
      scopeLabel: SCOPE_LABELS[String(o.scope ?? '').toLowerCase()] ?? '',
    })
  }
  return out.sort((a, b) => a.name.localeCompare(b.name, 'zh-Hans-CN'))
}

export function filterSkills(cards: SkillCard[], query: string): SkillCard[] {
  return cards.filter(c => matches(query, c.name, c.description))
}
