// 单条记忆的编辑与关联：草稿、校验、补丁、关联校验。
//
// 后端语义（internal/memory/graph_ops.go、store.go），先于界面写在这里，免得凭想象：
//   - UpdateMemory(json)：只覆盖「非零」字段——content / scope / modality / importance(>0) / metadata。
//     没带的字段保持原样，所以只发改过的字段最安全；importance 不能被设成 0。
//   - LinkMemories(source, target, relation)：relation 是自由文本；(source,target) 是主键，
//     重复关联不会新增，只会把权重 +0.1 并换成新的 relation。后端不检查两个 id 是否存在。
//   - 重要度的取值范围是 (0, 1]：内置写入全在 0.4~1 之间。

export interface MemoryLike {
  id: string
  content: string
  modality?: string
  scope?: string
  importance?: number
}

/** 引擎注释里列出的类型（internal/memory/engine.go）。 */
export const MODALITIES = ['fact', 'episode', 'reflection', 'insight', 'journal']

/** 关联类型的常用写法，仅作建议，后端不限制。 */
export const RELATION_SUGGESTIONS = ['related', 'supports', 'derived_from', 'contradicts']

export interface MemoryEditDraft {
  id: string
  content: string
  modality: string
  /** 输入框里的原文；校验时才转数字。 */
  importance: string
}

export function draftFromRecord(r: MemoryLike): MemoryEditDraft {
  const imp = Number(r.importance)
  return {
    id: r.id,
    content: r.content || '',
    modality: r.modality || 'fact',
    importance: Number.isFinite(imp) && imp > 0 ? String(Math.round(imp * 100) / 100) : '0.5',
  }
}

export function validateEdit(d: MemoryEditDraft): string {
  if (!d.content.trim()) return '内容不能为空：空内容后端会当成「没改」，保存不会生效'
  const imp = Number(d.importance)
  if (!Number.isFinite(imp) || imp <= 0 || imp > 1) return '重要度要在 0 到 1 之间（不含 0）'
  return ''
}

export interface MemoryPatch {
  /** 改了哪些字段，给界面说「改了什么」。 */
  changed: string[]
  json: string
}

/** 只带改过的字段；什么都没改返回 null（界面据此不发请求）。 */
export function buildPatch(original: MemoryLike, d: MemoryEditDraft): MemoryPatch | null {
  const patch: Record<string, unknown> = { id: original.id }
  const changed: string[] = []
  const content = d.content.trim()
  if (content !== String(original.content || '').trim()) { patch.content = content; changed.push('内容') }
  if (d.modality && d.modality !== (original.modality || '')) { patch.modality = d.modality; changed.push('类型') }
  const imp = Number(d.importance)
  if (Number.isFinite(imp) && Math.abs(imp - Number(original.importance || 0)) > 1e-9) {
    patch.importance = imp
    changed.push('重要度')
  }
  if (changed.length === 0) return null
  return { changed, json: JSON.stringify(patch) }
}

/** 关联校验；knownIds 是界面里能选到的记忆，后端不查 id 是否存在，所以这里只允许选已知的。 */
export function validateLink(sourceId: string, targetId: string, relation: string, knownIds: string[]): string {
  if (!targetId) return '请选择要关联的记忆'
  if (targetId === sourceId) return '不能把一条记忆关联到它自己'
  if (!knownIds.includes(targetId)) return '目标记忆不在当前列表里'
  if (!relation.trim()) return '请填写关联类型，例如 related'
  return ''
}

/** 候选目标：去掉自己，最近更新的在前，截断到 limit。 */
export function linkCandidates(all: MemoryLike[] | null | undefined, sourceId: string, limit = 60): MemoryLike[] {
  if (!Array.isArray(all)) return []
  return all.filter(r => r && r.id && r.id !== sourceId).slice(0, limit)
}
