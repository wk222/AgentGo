// 预览模式（浏览器直接打开前端）下的操作记录，形状与 Go 的 ListGovernanceAudit 一致：
// 覆盖各种结果（已执行 / 出错 / 等你确认 / 你批准 / 你拒绝 / 已拦下），方便看清界面。
import type { GovernanceAuditEntry, GovernanceAuditReply } from '../types'

const MIN = 60
const HOUR = 3600
const DAY = 86400

type Row = [secondsAgo: number, session: string, action: string, tool: string, args: string, result: string, risk: string, explanation: string]

const ROWS: Row[] = [
  [3 * MIN, 'preview-1', 'tool_invoke', 'create_docx', '{"path":"本周周报.docx"}', 'success', 'LOW', 'Executed bypass (low risk, no approval required)'],
  [4 * MIN, 'preview-1', 'tool_invoke', 'code_view', '{"path":"D:\\\\资料\\\\周报模板.docx"}', 'success', 'LOW', 'Executed bypass (low risk, no approval required)'],
  [9 * MIN, 'preview-1', 'approval_approve', 'code_write', '{"path":"D:\\\\资料\\\\预算汇总.xlsx"}', 'success', 'MEDIUM', 'Resume executed after user approval'],
  [10 * MIN, 'preview-1', 'approval_create', 'code_write', '{"path":"D:\\\\资料\\\\预算汇总.xlsx"}', 'interrupted', 'MEDIUM', '[MEDIUM RISK] Tool call detected: code_write with arguments {"path":"D:\\\\资料\\\\预算汇总.xlsx"}. Review required.'],
  [50 * MIN, 'preview-2', 'approval_reject', 'execute_bash', '{"command":"del /s /q D:\\\\资料\\\\旧文件"}', 'rejected', 'HIGH', 'Rejected by user'],
  [51 * MIN, 'preview-2', 'approval_create', 'execute_bash', '{"command":"del /s /q D:\\\\资料\\\\旧文件"}', 'interrupted', 'HIGH', '[HIGH RISK] Tool call detected: execute_bash with arguments {"command":"del /s /q D:\\\\资料\\\\旧文件"}. Review required.'],
  [2 * HOUR, 'preview-2', 'tool_invoke', 'web_fetch', '{"url":"https://example.com/report"}', 'error: 访问超时', 'LOW', 'Executed bypass (low risk, no approval required)'],
  [5 * HOUR, 'preview-3', 'policy_deny', 'run_elevated', '{"command":"net user"}', 'denied', 'CRITICAL', 'Tool strictly blocked by static policy'],
  [26 * HOUR, 'preview-3', 'tool_invoke', 'code_glob', '{"pattern":"*.xlsx"}', 'success', 'LOW', 'Executed bypass (low risk, no approval required)'],
  [27 * HOUR, 'preview-3', 'approval_remembered', 'code_edit', '{"path":"D:\\\\资料\\\\会议纪要.docx"}', 'success', 'MEDIUM', 'Executed under an earlier approval remembered for this session'],
  [3 * DAY, 'preview-4', 'tool_invoke', 'search_documents', '{"query":"差旅报销标准"}', 'success', 'LOW', 'Executed bypass (low risk, no approval required)'],
]

export function mockGovernanceAudit(limit: number, sinceUnix: number): GovernanceAuditReply {
  const now = Math.floor(Date.now() / 1000)
  const cap = limit > 0 ? limit : 500
  const all: GovernanceAuditEntry[] = ROWS
    .map(([ago, session, action, tool, args, result, risk, explanation], i) => ({
      id: `preview-audit-${i}`, timestamp: now - ago, channel: 'governance', session_id: session, action,
      tool_name: tool, arguments: args, result, risk_level: risk, explanation,
    }))
    .filter(e => !(sinceUnix > 0) || e.timestamp >= sinceUnix)
  return { success: true, entries: all.slice(0, cap), truncated: all.length > cap }
}
