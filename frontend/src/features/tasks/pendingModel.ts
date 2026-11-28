// 「等你处理」的纯逻辑：没人点的审批、没人回答的提问。
//
// 这两类东西都会让一轮对话停在那里。正常情况下卡片就在对话里；但换了会话、重开窗口之后，
// 人就找不到它了——对话看上去"卡死"，其实是在等一个没人看见的按钮。这里把它们集中列出来。
//
// 数据形状照后端实际返回（internal/bridge）：
//   - ListPendingApprovals() -> [{approval_id, summary, prompt, tool_name?, arguments?, status}]
//   - ListPendingQuestions() -> [{ID, SessionID, Prompt}]   （注意：这个 DTO 没有 json 标签，字段是大写开头）

export interface ApprovalRow {
  approval_id: string
  summary?: string
  prompt?: string
  tool_name?: string
  arguments?: string
  status?: string
}

export interface QuestionRow {
  ID: string
  SessionID?: string
  Prompt?: string
}

export type PendingKind = 'approval' | 'question'

export interface PendingItem {
  kind: PendingKind
  id: string
  /** 提问所在的会话，审批没有这个信息。 */
  sessionId: string
  /** 给人看的原始文字（审批的 prompt/summary，或提问本身）。 */
  text: string
  toolName: string
  rawArgs: string
}

/** 合并两类，审批排前面：审批一般更急，而且同意/拒绝一步就能解决。 */
export function normalizePending(
  approvals: ApprovalRow[] | null | undefined,
  questions: QuestionRow[] | null | undefined,
): PendingItem[] {
  const out: PendingItem[] = []
  for (const a of Array.isArray(approvals) ? approvals : []) {
    const id = String(a?.approval_id || '').trim()
    if (!id) continue
    // 已经有结论的不算"等你处理"；后端只列 pending，这里再防一次，免得显示一个点了没用的按钮。
    const status = String(a?.status || '').trim().toLowerCase()
    if (status && status !== 'pending') continue
    out.push({
      kind: 'approval',
      id,
      sessionId: '',
      text: String(a?.prompt || a?.summary || '').trim(),
      toolName: String(a?.tool_name || '').trim(),
      rawArgs: String(a?.arguments || ''),
    })
  }
  for (const q of Array.isArray(questions) ? questions : []) {
    const id = String(q?.ID || '').trim()
    if (!id) continue
    out.push({
      kind: 'question',
      id,
      sessionId: String(q?.SessionID || '').trim(),
      text: String(q?.Prompt || '').trim(),
      toolName: '',
      rawArgs: '',
    })
  }
  return out
}

export function pendingHeadline(items: PendingItem[]): string {
  const a = items.filter(i => i.kind === 'approval').length
  const q = items.length - a
  if (items.length === 0) return '没有在等你的东西。'
  const parts: string[] = []
  if (a > 0) parts.push(`${a} 个审批`)
  if (q > 0) parts.push(`${q} 个提问`)
  return `${parts.join('、')}在等你处理，对应的对话会一直停着。`
}

/** 参数很长时只给个开头，完整内容在审批卡里看。 */
export function previewArgs(raw: string, max = 160): string {
  const s = String(raw || '').replace(/\s+/g, ' ').trim()
  if (s.length <= max) return s
  return s.slice(0, max) + '…'
}
