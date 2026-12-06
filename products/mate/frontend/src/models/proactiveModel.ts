// Pure formatting, filtering and privacy helpers for Mate's proactive page and settings.
import type { ProactiveDelivery } from '@agentgo/shared/ipc/types'

export type ProactiveTab = 'pending' | 'autonomous' | 'handled'
export type ProactivePreset = 'observe' | 'prepare' | 'autonomous'
export type ProactiveStatusKind = 'off' | 'paused' | 'active'

export interface ProactivePresetDef {
  id: ProactivePreset
  label: string
  hint: string
}

export const PROACTIVE_PRESETS: ReadonlyArray<ProactivePresetDef> = [
  { id: 'observe', label: '安静观察', hint: '只整理建议到提醒页，不预改文件、不自主执行' },
  { id: 'prepare', label: '提前备稿', hint: '可逆事项先在隔离沙盒做好草稿，等你一键合并' },
  { id: 'autonomous', label: '自主搭档', hint: '高把握低风险事项后台自动完成，每日限额且可撤销' },
]

export interface PauseOption {
  id: string
  label: string
  shortLabel: string
  action: 'pause' | 'pause_tomorrow'
  minutes: number
}

export const PAUSE_OPTIONS: ReadonlyArray<PauseOption> = [
  { id: '30m', label: '暂停 30 分钟', shortLabel: '30分钟', action: 'pause', minutes: 30 },
  { id: '1h', label: '暂停 1 小时', shortLabel: '1小时', action: 'pause', minutes: 60 },
  { id: '2h', label: '暂停 2 小时', shortLabel: '2小时', action: 'pause', minutes: 120 },
  { id: 'tomorrow', label: '暂停到明早 9:00', shortLabel: '明早9点', action: 'pause_tomorrow', minutes: 0 },
  { id: 'manual', label: '手动暂停（直到我恢复）', shortLabel: '手动暂停', action: 'pause', minutes: 0 },
]

export function currentPreset(input: { maxStage?: string; prepareEnabled?: boolean; autonomousEnabled?: boolean }): ProactivePreset {
  if (input.autonomousEnabled) return 'autonomous'
  if (input.maxStage === 'prepare' || input.prepareEnabled) return 'prepare'
  return 'observe'
}

export function formatClockTime(unixSec?: number): string {
  if (!unixSec || unixSec <= 0) return ''
  const d = new Date(unixSec * 1000)
  const hh = String(d.getHours()).padStart(2, '0')
  const mm = String(d.getMinutes()).padStart(2, '0')
  return `${hh}:${mm}`
}

export function proactiveStatus(
  input: { enabled: boolean; paused?: boolean; pausedUntil?: number },
  nowSec = Math.floor(Date.now() / 1000),
): { kind: ProactiveStatusKind; label: string; shortLabel: string; detail: string } {
  if (!input.enabled) {
    return { kind: 'off', label: '已关闭', shortLabel: '未开启', detail: '后台观察与主动发现已关闭' }
  }
  const until = Number(input.pausedUntil || 0)
  if (until > nowSec) {
    return {
      kind: 'paused',
      label: '已暂停',
      shortLabel: '暂停中',
      detail: `暂停至 ${formatClockTime(until)}，到期自动恢复`,
    }
  }
  if (input.paused && until <= 0) {
    return { kind: 'paused', label: '已手动暂停', shortLabel: '已暂停', detail: '保留原有配置，随时一键恢复' }
  }
  return { kind: 'active', label: '运行中', shortLabel: '运行中', detail: '正在后台留意进展与高价值事项' }
}

const SOURCE_LABELS: Record<string, string> = {
  pattern: '习惯发现',
  model: '主动观察',
  open_loop: '未完待办',
  cron: '定时任务',
  trigger: '事件触发',
  heartbeat: '目标跟进',
  workspace: '文件变化',
  approval: '等你确认',
  state: '状态感知',
  im: '聊天消息',
  terminal: '终端监控',
  workflow: '工作流',
  habit: '习惯沉淀',
  durable: '长程任务',
  brief: '每日简报',
}

const STAGE_LABELS: Record<string, string> = {
  prepare: '已做好草稿',
  notify: '优先提醒',
  inbox: '待你确认',
  digest: '轻量摘要',
}

const PROP_CATEGORY_LABELS: Record<string, string> = {
  goal: '目标',
  habit: '习惯',
  preference: '偏好',
  knowledge: '背景',
  progress: '进展',
}

const VERDICT_LABELS: Record<string, string> = {
  accepted: '已采纳',
  rejected: '已否定',
  ignored: '已忽略',
}

export function sourceLabel(source?: string): string {
  const k = (source || '').trim()
  return SOURCE_LABELS[k] || '主动提醒'
}

export function stageLabel(stage?: string): string {
  const k = (stage || '').trim()
  return STAGE_LABELS[k] || ''
}

export function propCategoryLabel(category?: string): string {
  const k = (category || '').trim()
  return PROP_CATEGORY_LABELS[k] || '其他'
}

export function verdictLabel(verdict?: string): string {
  const k = (verdict || '').trim().toLowerCase()
  return VERDICT_LABELS[k] || k
}

export function isAutonomousItem(item: ProactiveDelivery): boolean {
  return item.category === 'autonomous_done' || item.payload?.autonomous === 'true'
}

export function isHandledItem(item: ProactiveDelivery): boolean {
  const v = (item.verdict || '').trim().toLowerCase()
  return Boolean(v && v !== 'none' && v !== 'pending')
}

export function isExpiredItem(item: ProactiveDelivery, nowSec = Math.floor(Date.now() / 1000)): boolean {
  const exp = Number(item.payload?.expires_at || 0)
  return Number.isFinite(exp) && exp > 0 && exp < nowSec
}

export function filterProactiveItems(items: ProactiveDelivery[], tab: ProactiveTab): ProactiveDelivery[] {
  return items.filter(it => {
    const handled = isHandledItem(it)
    if (tab === 'handled') return handled
    if (handled) return false
    const auto = isAutonomousItem(it)
    return tab === 'autonomous' ? auto : !auto
  })
}

export function countProactiveTabs(items: ProactiveDelivery[]): Record<ProactiveTab, number> {
  const counts: Record<ProactiveTab, number> = { pending: 0, autonomous: 0, handled: 0 }
  for (const it of items) {
    if (isHandledItem(it)) counts.handled += 1
    else if (isAutonomousItem(it)) counts.autonomous += 1
    else counts.pending += 1
  }
  return counts
}

export function formatRelTime(unixSec?: number, nowSec = Math.floor(Date.now() / 1000)): string {
  if (!unixSec || unixSec <= 0) return ''
  const diff = Math.max(0, Math.floor(nowSec) - Math.floor(unixSec))
  if (diff < 60) return '刚刚'
  if (diff < 3600) return `${Math.floor(diff / 60)} 分钟前`
  if (diff < 86400) return `${Math.floor(diff / 3600)} 小时前`
  return `${Math.floor(diff / 86400)} 天前`
}

export function parsePrivacyList(text: string): string[] {
  const seen = new Set<string>()
  const out: string[] = []
  for (const raw of text.split(/[,，\n]/)) {
    const token = raw.trim()
    if (!token || seen.has(token)) continue
    seen.add(token)
    out.push(token)
  }
  return out
}

export function formatPrivacyList(list?: string[]): string {
  return Array.isArray(list) ? list.filter(Boolean).join(', ') : ''
}

export type ProactiveBindingAction =
  | 'run_workflow'
  | 'spawn_expert'
  | 'open_app'
  | 'promote_workflow'
  | 'promote_cron'
  | 'promote_app'
  | 'start_durable_task'

export function isHabitPromoteItem(item: ProactiveDelivery): boolean {
  const b = (item.payload?.action_binding || '').trim().toLowerCase()
  return item.category === 'habit_promote' || b === 'habit_promote'
}

export function bindingMeta(item: ProactiveDelivery): {
  action: ProactiveBindingAction
  label: string
  target: string
} | null {
  const b = (item.payload?.action_binding || '').trim().toLowerCase()
  const target = (item.payload?.action_target || '').trim()
  if (isHabitPromoteItem(item)) {
    return { action: 'promote_workflow', label: '一键固化为工作流', target }
  }
  if (b === 'start_durable_task') {
    return { action: 'start_durable_task', label: '启动长程执行', target: target || 'durable' }
  }
  if (!target) return null
  if (b === 'run_workflow') return { action: 'run_workflow', label: '运行工作流', target }
  if (b === 'spawn_expert') return { action: 'spawn_expert', label: '启动专家处理', target }
  if (b === 'open_app') return { action: 'open_app', label: '打开微应用', target }
  return null
}
