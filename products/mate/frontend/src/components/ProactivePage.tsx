// Mate's Proactive Companion page: pending suggestions, autonomous executions, handled history,
// World State + Dynamic User Model inspector, Active Watches, and Muted rule restoration.
import { computed, defineComponent, onMounted, ref, watch } from 'vue'
import {
  ArrowUpRight, BellRing, Check, ChevronDown, ChevronRight, Cpu, Eye, Layers, PackageCheck,
  PauseCircle, Play, Power, RefreshCw, RotateCcw, SlidersHorizontal, Sparkles, Sun, Trash2, VolumeX, X,
} from 'lucide-vue-next'
import { notify } from '@agentgo/shared/ui/notify'
import { wailsCall } from '@agentgo/shared/wails'
import type {
  ActiveWatchesReply, ProactiveDelivery, ProactiveMuteRule, ProactiveReportDTO, ProactiveSystemOverviewReply, ProactiveWorldStateReply,
} from '@agentgo/shared/ipc/types'
import { loadGeneratedPages } from '@agentgo/stores/generatedPages'
import { useProactive, type ProactiveControlAction } from '@agentgo/stores/useProactive'
import {
  bindingMeta, countProactiveTabs, currentPreset, filterProactiveItems, formatRelTime, isAutonomousItem, isExpiredItem,
  isHabitPromoteItem, isHandledItem, PAUSE_OPTIONS, PROACTIVE_PRESETS, proactiveStatus, propCategoryLabel, sourceLabel,
  stageLabel, verdictLabel, type PauseOption, type ProactiveBindingAction, type ProactivePreset, type ProactiveTab,
} from '../models/proactiveModel'
import { useMateChat, useTaskActions } from '../state/mateChat'
import { useMate } from '../state/useMate'
import PageTop from './PageTop'
import { MenuItem, Popover } from './Popover'
import DurableTasksPanel from './DurableTasksPanel'
import KanbanFoldPanel from './KanbanFoldPanel'

const TABS: Array<{ id: ProactiveTab; label: string }> = [
  { id: 'pending', label: '待你处理' },
  { id: 'autonomous', label: '已自主完成' },
  { id: 'handled', label: '历史记录' },
]

export default defineComponent({
  name: 'MateProactivePage',
  setup() {
    const mate = useMate()
    const chat = useMateChat()
    const actions = useTaskActions(chat)
    const proactiveStore = useProactive()

    const items = ref<ProactiveDelivery[]>([])
    const muted = ref<ProactiveMuteRule[]>([])
    const report = ref<ProactiveReportDTO | null>(null)
    const watches = ref<ActiveWatchesReply | null>(null)
    const worldState = ref<ProactiveWorldStateReply | null>(null)
    const overview = ref<ProactiveSystemOverviewReply | null>(null)

    const loaded = ref(false)
    const scanning = ref(false)
    const briefing = ref(false)
    const exportingPack = ref(false)
    const busyId = ref('')
    const tab = ref<ProactiveTab>('pending')
    const expandedEvidence = ref<Record<string, boolean>>({})
    const showBackbone = ref(false)
    const ledgerText = ref('')
    const showLedger = ref(false)
    const showStateModel = ref(false)
    const showMuted = ref(false)
    const pauseMenuOpen = ref(false)

    const status = computed(() => proactiveStatus({
      enabled: proactiveStore.enabled.value,
      paused: proactiveStore.paused.value,
      pausedUntil: proactiveStore.pausedUntil.value,
    }))
    const activePreset = computed(() => currentPreset({
      maxStage: proactiveStore.maxStage.value,
      prepareEnabled: proactiveStore.prepareEnabled.value,
      autonomousEnabled: proactiveStore.autonomousEnabled.value,
    }))

    const load = async () => {
      try {
        const [inbox, rep, w, ws, ov] = await Promise.all([
          wailsCall('ListProactiveInbox', 80, true),
          wailsCall('GetProactiveReport', 7).catch(() => null),
          wailsCall('ListActiveWatches').catch(() => null),
          wailsCall('GetProactiveWorldState').catch(() => null),
          wailsCall('GetProactiveSystemOverview').catch(() => null),
        ])
        if (inbox && typeof inbox === 'object') {
          items.value = Array.isArray(inbox.items) ? inbox.items : []
          muted.value = Array.isArray(inbox.muted) ? inbox.muted : []
        }
        if (rep && typeof rep === 'object') report.value = rep
        if (w && typeof w === 'object') watches.value = w
        if (ws && typeof ws === 'object') worldState.value = ws
        if (ov && typeof ov === 'object') overview.value = ov
        await proactiveStore.refresh()
      } catch (e: any) {
        notify.error(`读取主动提醒失败：${e?.message || e}`)
      } finally {
        loaded.value = true
      }
    }

    onMounted(() => { void load() })
    // Reload when background notifications or external quick controls update state.
    watch(
      [
        () => proactiveStore.unread.value,
        () => proactiveStore.enabled.value,
        () => proactiveStore.paused.value,
        () => proactiveStore.maxStage.value,
      ],
      () => { if (loaded.value) void load() },
    )

    const runControl = async (action: ProactiveControlAction, minutes = 0, preset: '' | ProactivePreset = '', msg = '') => {
      pauseMenuOpen.value = false
      const ok = await proactiveStore.control(action, minutes, preset)
      if (!ok) {
        notify.error('切换主动搭档状态失败')
        return
      }
      if (msg) notify.success(msg)
      await load()
    }

    const pickPause = (opt: PauseOption) => {
      void runControl(opt.action, opt.minutes, '', `已${opt.label}`)
    }

    const pickPreset = (id: ProactivePreset, label: string) => {
      void runControl('preset', 0, id, `已切换为「${label}」模式`)
    }

    const triggerScan = async () => {
      if (scanning.value) return
      scanning.value = true
      try {
        const res = await wailsCall('TriggerProactiveScan')
        if (res?.success === false) {
          notify.error(res.error || '巡检失败')
        } else {
          const added = Number(res?.new_pattern || 0) + Number(res?.new_model || 0)
          notify.success(added > 0 ? `巡检完成：新增 ${added} 条建议` : '巡检完成：暂无新的待办或异常')
        }
        await load()
      } catch (e: any) {
        notify.error(`巡检失败：${e?.message || e}`)
      } finally {
        scanning.value = false
      }
    }

    const act = async (
      it: ProactiveDelivery,
      action: 'accept' | 'apply_prepare' | 'run_task' | 'undo_autonomous' | 'ignore' | 'mute' | ProactiveBindingAction,
    ) => {
      if (busyId.value) return
      busyId.value = it.id
      try {
        const res = await wailsCall('ActOnProactiveItem', it.id, action, '')
        if (res?.success === false) {
          notify.error(res.error || '操作失败')
          return
        }
        if (res?.open_app) {
          if (action === 'promote_app') await loadGeneratedPages()
          notify.success(`正在打开微应用「${res.open_app}」`)
          mate.openApp(res.open_app)
        } else if (action === 'promote_cron') {
          notify.success(`已固化工作流并设定时任务（${res?.job_spec || '定期执行'}）`)
          mate.openPage('schedule')
        } else if (action === 'promote_workflow') {
          notify.success(`已固化为工作流「${res?.workflow_name || '习惯工作流'}」`)
          mate.openPage('schedule')
        } else if (action === 'start_durable_task') {
          notify.success('已转入后台长程执行队列，完成后会归档到收件箱')
        } else if (action === 'run_workflow') {
          notify.success(res?.workflow_output ? `已运行工作流：${String(res.workflow_output).slice(0, 60)}` : '已运行关联工作流')
        } else if (action === 'spawn_expert') {
          notify.success('已启动专家处理')
          if (res?.session_id) void actions.open(res.session_id)
        } else if (action === 'apply_prepare') notify.success('已应用草稿改动')
        else if (action === 'run_task') notify.success(res?.task_id ? '已交给搭档在后台执行' : '已采纳并准备执行')
        else if (action === 'undo_autonomous') notify.info('已撤销并反馈给用户模型')
        else if (action === 'accept') notify.success('已采纳')
        else if (action === 'mute') notify.info('已静音：以后不再提醒这类事项')
        else notify.info('已忽略')
        await load()
      } catch (e: any) {
        notify.error(`操作失败：${e?.message || e}`)
      } finally {
        busyId.value = ''
      }
    }

    const manageProp = async (id: string, action: 'confirm' | 'delete') => {
      try {
        const res = await wailsCall('ManageUserProposition', id, action)
        if (res?.success === false) {
          notify.error(res.error || '操作失败')
          return
        }
        notify.success(action === 'confirm' ? '已确认并固定这条偏好/认知' : '已让搭档忘掉这条推断')
        await load()
      } catch (e: any) {
        notify.error(`操作失败：${e?.message || e}`)
      }
    }

    const exportEvolvedPack = async () => {
      if (exportingPack.value) return
      exportingPack.value = true
      try {
        const res = await wailsCall('ExportEvolvedAgentPack', 'Mate 主动沉淀能力包')
        if (res?.success === false) {
          notify.error(res.error || '导出能力包失败')
          return
        }
        const pathNote = res?.extpack_path
          ? `标准扩展包：${res.extpack_path}`
          : res?.path || ''
        notify.success(`已导出沉淀能力包（含安全扫描）：${pathNote}`)
      } catch (e: any) {
        notify.error(`导出失败：${e?.message || e}`)
      } finally {
        exportingPack.value = false
      }
    }

    const toggleLedger = async () => {
      if (showLedger.value) {
        showLedger.value = false
        return
      }
      try {
        const txt = await wailsCall('MatrixKernelLedger', 'text', 30)
        ledgerText.value = typeof txt === 'string' && txt.trim() ? txt : '暂无自主执行准入审计记录。'
        showLedger.value = true
      } catch (e: any) {
        notify.error(`读取自主账本失败：${e?.message || e}`)
      }
    }

    const generateBrief = async () => {
      if (briefing.value) return
      briefing.value = true
      try {
        const res = await wailsCall('GenerateDailyBrief', '')
        if (res?.success === false) {
          notify.error(res.error || '生成简报失败')
          return
        }
        if (res?.created) notify.success('已汇总今日上下文简报')
        else notify.info(res?.reason || '当前暂无新的简报内容')
        await load()
      } catch (e: any) {
        notify.error(`生成简报失败：${e?.message || e}`)
      } finally {
        briefing.value = false
      }
    }

    const unmute = async (key: string) => {
      try {
        await wailsCall('UnmuteProactivePattern', key)
        notify.success('已恢复提醒这类建议')
        await load()
      } catch (e: any) {
        notify.error(`恢复失败：${e?.message || e}`)
      }
    }

    const counts = computed(() => countProactiveTabs(items.value))
    const shown = computed(() => filterProactiveItems(items.value, tab.value))
    const totalWatches = computed(() => watches.value?.total ?? 0)
    const propCount = computed(() => worldState.value?.user_model?.propositions?.length ?? 0)

    const renderCard = (it: ProactiveDelivery) => {
      const handled = isHandledItem(it)
      const isAuto = isAutonomousItem(it)
      const isPrepare = it.stage === 'prepare' || it.category === 'rule_patch' || it.category === 'prepare_fork' || Boolean(it.payload?.fork_id) || Boolean(it.payload?.fork_session_id)
      const hasReadyFork = Boolean(it.payload?.fork_session_id) && it.payload?.diff_ready === 'true'
      const hasExecPrompt = Boolean(it.payload?.execution_prompt) && !isAuto
      const expired = isExpiredItem(it)
      const binding = bindingMeta(it)
      const previewText = it.payload?.diff_summary || it.payload?.draft_text || ''
      const sid = it.payload?.session_id || it.session_id || ''
      const evOpen = Boolean(expandedEvidence.value[it.id])
      const busy = busyId.value === it.id
      const stLabel = stageLabel(it.stage)

      return (
        <article key={it.id} class={['mt-pro-card', isPrepare && 'prepare', isAuto && 'auto', handled && 'handled']}>
          <header class="mt-pro-card-head">
            <div class="mt-pro-badges">
              <span class={['mt-pro-badge', isAuto ? 'auto' : isPrepare ? 'prepare' : '']}>
                {isAuto ? '已自主完成' : (stLabel || '主动建议')}
              </span>
              <span class="mt-pro-badge">{sourceLabel(it.source)}</span>
              {expired && <span class="mt-pro-badge warn">已过期</span>}
              {handled && <span class="mt-pro-badge ok">{verdictLabel(it.verdict)}</span>}
            </div>
            <span class="mt-pro-time">{formatRelTime(it.updated_at || it.at)}</span>
          </header>

          <h3 class="mt-pro-title">{it.task}</h3>
          {it.reason && <p class="mt-pro-reason">{it.reason}</p>}
          {previewText && <pre class="mt-pro-preview">{previewText}</pre>}

          <button
            type="button"
            class="mt-pro-ev-btn"
            onClick={() => { expandedEvidence.value[it.id] = !evOpen }}
          >
            {evOpen ? '收起依据' : '查看依据'}
          </button>

          {evOpen && (
            <div class="mt-pro-ev-box">
              <div><strong>把握度：</strong>可行性 {(it.can * 100).toFixed(0)}% · 期望度 {(it.want * 100).toFixed(0)}% · 预计省时 {Math.round(it.utility)}s</div>
              {it.payload?.timing_note && <div><strong>时机评估：</strong>{it.payload.timing_note}</div>}
              {it.payload?.source_reason && <div><strong>触发原因：</strong>{it.payload.source_reason}</div>}
              {Array.isArray(it.evidence) && it.evidence.length > 0 && (
                <div><strong>参考线索：</strong>{it.evidence.join('；')}</div>
              )}
            </div>
          )}

          {!handled && (
            <footer class="mt-pro-actions">
              <div class="mt-pro-actions-left">
                {isAuto ? (
                  <>
                    <button type="button" class="mt-btn primary" disabled={busy} onClick={() => void act(it, 'accept')}>
                      <Check size={13} />确认保留
                    </button>
                    <button type="button" class="mt-btn" disabled={busy} onClick={() => void act(it, 'undo_autonomous')}>
                      <RotateCcw size={13} />撤销改动
                    </button>
                  </>
                ) : isHabitPromoteItem(it) ? (
                  <>
                    <button type="button" class="mt-btn primary" disabled={busy} onClick={() => void act(it, 'promote_workflow')}>
                      <Sparkles size={13} />固化为工作流
                    </button>
                    <button type="button" class="mt-btn" disabled={busy} onClick={() => void act(it, 'promote_cron')}>
                      设为定时跑
                    </button>
                    <button type="button" class="mt-btn" disabled={busy} onClick={() => void act(it, 'promote_app')}>
                      生成微应用
                    </button>
                    <button type="button" class="mt-btn" disabled={busy} onClick={() => void act(it, 'ignore')}>
                      <X size={13} />忽略
                    </button>
                  </>
                ) : binding ? (
                  <>
                    {hasReadyFork && (
                      <button type="button" class="mt-btn primary" disabled={busy} onClick={() => void act(it, 'apply_prepare')}>
                        <Sparkles size={13} />合入沙盒草稿
                      </button>
                    )}
                    <button type="button" class={['mt-btn', !hasReadyFork && 'primary']} disabled={busy} onClick={() => void act(it, binding.action)}>
                      <Sparkles size={13} />{binding.label}
                    </button>
                    <button type="button" class="mt-btn" disabled={busy} onClick={() => void act(it, 'ignore')}>
                      <X size={13} />忽略
                    </button>
                  </>
                ) : isPrepare ? (
                  <>
                    <button type="button" class="mt-btn primary" disabled={busy} onClick={() => void act(it, 'apply_prepare')}>
                      <Sparkles size={13} />
                      {it.category === 'rule_patch' ? '写入偏好规则' : '应用草稿改动'}
                    </button>
                    <button type="button" class="mt-btn" disabled={busy} onClick={() => void act(it, 'ignore')}>
                      <X size={13} />忽略
                    </button>
                  </>
                ) : hasExecPrompt ? (
                  <>
                    <button type="button" class="mt-btn primary" disabled={busy} onClick={() => void act(it, 'run_task')}>
                      <Play size={13} />让搭档现在做
                    </button>
                    <button type="button" class="mt-btn" disabled={busy} onClick={() => void act(it, 'accept')}>
                      <Check size={13} />记为采纳
                    </button>
                    <button type="button" class="mt-btn" disabled={busy} onClick={() => void act(it, 'ignore')}>
                      <X size={13} />忽略
                    </button>
                  </>
                ) : (
                  <>
                    <button type="button" class="mt-btn primary" disabled={busy} onClick={() => void act(it, 'accept')}>
                      <Check size={13} />采纳
                    </button>
                    <button type="button" class="mt-btn" disabled={busy} onClick={() => void act(it, 'ignore')}>
                      <X size={13} />忽略
                    </button>
                  </>
                )}

                {sid && (
                  <button type="button" class="mt-link" onClick={() => void actions.open(sid)}>
                    打开关联任务 <ArrowUpRight size={12} />
                  </button>
                )}
              </div>

              <button type="button" class="mt-link danger" disabled={busy} onClick={() => void act(it, 'mute')}>
                <VolumeX size={12} />不再提醒这类
              </button>
            </footer>
          )}
        </article>
      )
    }

    const renderEmpty = () => (
      <div class="mt-empty wide">
        <BellRing size={30} strokeWidth={1.5} />
        <p>{tab.value === 'pending' ? '暂时没有需要你拍板的提醒' : tab.value === 'autonomous' ? '还没有自主完成的后台操作' : '还没有处理记录'}</p>
        <span>
          {proactiveStore.enabled.value
            ? status.value.kind === 'paused'
              ? '当前处于暂停状态，恢复后会继续留意未完待办与工作区变化。'
              : '搭档会在留意到未完待办、文件变化或可替你先做的事项时，克制地整理到这里。'
            : '当前默认关闭后台主动感知以保护隐私，点上方「一键开启（推荐）」即可开始使用。'}
        </span>
      </div>
    )

    return () => (
      <section class="mt-page">
        <PageTop />
        <div class="mt-page-scroll">
          <div class="mt-page-inner">
            <header class="mt-page-head">
              <div class="mt-page-title">
                <h1>主动提醒</h1>
                <p>搭档帮你留意的进展、提前做好的草稿，以及已自主完成的可撤销操作。</p>
              </div>
              <div class="mt-page-actions">
                <button type="button" class="mt-btn lg" onClick={() => void load()} title="刷新">
                  <RefreshCw size={14} />刷新
                </button>
                <button type="button" class="mt-btn lg" disabled={briefing.value} onClick={() => void generateBrief()} title="生成当前时段晨报/日终复盘">
                  <Sun size={14} />{briefing.value ? '汇总中…' : '今日简报'}
                </button>
                <button type="button" class="mt-btn lg" onClick={() => mate.openSettings('proactive')}>
                  <SlidersHorizontal size={14} />设置
                </button>
                <button type="button" class="mt-btn primary lg" disabled={scanning.value} onClick={() => void triggerScan()}>
                  <RefreshCw size={14} class={scanning.value ? 'mt-spin' : ''} />
                  {scanning.value ? '巡检中…' : '立即巡检'}
                </button>
              </div>
            </header>

            {loaded.value && (
              <div class={['mt-pro-ctrl', status.value.kind]} role="region" aria-label="主动搭档控制">
                <div class="mt-pro-ctrl-main">
                  <div class="mt-pro-ctrl-status">
                    <span class={['mt-pro-dot', status.value.kind]} aria-hidden="true" />
                    <strong>{status.value.label}</strong>
                    <span>· {status.value.detail}</span>
                  </div>

                  <div class="mt-pro-ctrl-actions">
                    {!proactiveStore.enabled.value ? (
                      <>
                        <button
                          type="button"
                          class="mt-btn primary"
                          disabled={proactiveStore.busy.value}
                          onClick={() => void runControl('preset', 0, 'prepare', '已开启「提前备稿」模式')}
                        >
                          <Play size={13} />一键开启（推荐）
                        </button>
                        <button type="button" class="mt-btn" onClick={() => mate.openSettings('proactive')}>
                          自定义设置
                        </button>
                      </>
                    ) : status.value.kind === 'paused' ? (
                      <>
                        <button
                          type="button"
                          class="mt-btn primary"
                          disabled={proactiveStore.busy.value}
                          onClick={() => void runControl('resume', 0, '', '主动搭档已恢复运行')}
                        >
                          <Play size={13} />立即恢复
                        </button>
                        <button
                          type="button"
                          class="mt-btn"
                          disabled={proactiveStore.busy.value}
                          onClick={() => void runControl('disable', 0, '', '已彻底关闭主动搭档')}
                        >
                          <Power size={13} />彻底关闭
                        </button>
                      </>
                    ) : (
                      <>
                        <Popover
                          open={pauseMenuOpen.value}
                          placement="bottom"
                          align="end"
                          width={220}
                          onClose={() => { pauseMenuOpen.value = false }}
                        >
                          {{
                            trigger: () => (
                              <button
                                type="button"
                                class="mt-btn"
                                aria-haspopup="menu"
                                aria-expanded={pauseMenuOpen.value}
                                disabled={proactiveStore.busy.value}
                                onClick={() => { pauseMenuOpen.value = !pauseMenuOpen.value }}
                              >
                                <PauseCircle size={13} />暂停 <ChevronDown size={12} />
                              </button>
                            ),
                            default: () => (
                              <>
                                {PAUSE_OPTIONS.map(opt => (
                                  <MenuItem key={opt.id} label={opt.label} onSelect={() => pickPause(opt)} />
                                ))}
                              </>
                            ),
                          }}
                        </Popover>
                        <button
                          type="button"
                          class="mt-btn"
                          disabled={proactiveStore.busy.value}
                          onClick={() => void runControl('disable', 0, '', '已关闭主动搭档')}
                        >
                          <Power size={13} />关闭
                        </button>
                      </>
                    )}
                  </div>
                </div>

                {proactiveStore.enabled.value && (
                  <div class="mt-pro-presets" role="radiogroup" aria-label="主动程度预设">
                    {PROACTIVE_PRESETS.map(p => {
                      const on = activePreset.value === p.id
                      return (
                        <button
                          key={p.id}
                          type="button"
                          role="radio"
                          aria-checked={on}
                          disabled={proactiveStore.busy.value}
                          class={['mt-pro-preset', on && 'on']}
                          onClick={() => pickPreset(p.id, p.label)}
                        >
                          <b>{p.label}</b>
                          <small>{p.hint}</small>
                        </button>
                      )
                    })}
                  </div>
                )}
              </div>
            )}

            <div class="mt-toolbar">
              <div class="mt-tabs" role="tablist" aria-label="提醒分类">
                {TABS.map(t => (
                  <button
                    key={t.id}
                    type="button"
                    role="tab"
                    aria-selected={tab.value === t.id}
                    class={['mt-tab', tab.value === t.id && 'active']}
                    onClick={() => { tab.value = t.id }}
                  >
                    {t.label}<em>{counts.value[t.id]}</em>
                  </button>
                ))}
              </div>
              {report.value && (
                <div class="mt-pro-stats" title="近 7 天互动校准统计">
                  近 7 天：纠偏 {report.value.friction.steers + report.value.friction.approval_rejections + report.value.friction.rollbacks} 次 · 已校准 {report.value.calibration.resolved} 条
                </div>
              )}
            </div>

            {!loaded.value ? null : shown.value.length === 0 ? renderEmpty() : (
              <div class="mt-pro-list">{shown.value.map(renderCard)}</div>
            )}

            {/* Collapsible 5-layer Proactive OS Backbone Overview (P3) */}
            {overview.value && (
              <section class="mt-pro-fold">
                <button type="button" class="mt-pro-fold-head" aria-expanded={showBackbone.value} onClick={() => { showBackbone.value = !showBackbone.value }}>
                  <span class="mt-pro-fold-title">
                    <Layers size={15} />
                    <strong>智能体 5 层体系闭环</strong>
                    <em>
                      感知 {overview.value.sensors.timeline_count} 条
                      {' · '}记忆画像 {overview.value.state.propositions_count}
                      {' · '}工作流 {overview.value.actuators.workflows_count}
                      {' · '}已沉淀 {(overview.value.evolution.habit_workflows_count || 0) + (overview.value.evolution.habit_apps_count || 0)}
                    </em>
                  </span>
                  {showBackbone.value ? <ChevronDown size={15} /> : <ChevronRight size={15} />}
                </button>

                {showBackbone.value && (
                  <div class="mt-pro-fold-body">
                    <div class="mt-pro-os-grid">
                      <div class="mt-pro-os-card">
                        <span class="mt-pro-os-step">1. 统一感知 Sensors</span>
                        <strong>{overview.value.sensors.observer_running ? '实时监测中' : '按需事件驱动'}</strong>
                        <p>
                          IM 渠道 {overview.value.sensors.im_running_count} 个 · 事件流 {overview.value.sensors.timeline_count} 条
                          {overview.value.sensors.recent_errors_count > 0 ? ` · 异常 ${overview.value.sensors.recent_errors_count}` : ''}
                        </p>
                      </div>
                      <div class="mt-pro-os-card">
                        <span class="mt-pro-os-step">2. 状态与记忆 State</span>
                        <strong>画像 {overview.value.state.propositions_count} 条</strong>
                        <p>
                          未完待办 {overview.value.state.open_loops_count} · 看板 {overview.value.state.kanban_todo_count} 待做 / {overview.value.state.kanban_done_count} 已完
                        </p>
                      </div>
                      <div class="mt-pro-os-card">
                        <span class="mt-pro-os-step">3. 价值门控 Value Gate</span>
                        <strong>{overview.value.gate.in_quiet_hours ? '静默轻量模式' : `阶段上限 ${overview.value.gate.max_stage}`}</strong>
                        <p>
                          待处理 {overview.value.gate.pending_inbox_count} 条 · 今日自主 {overview.value.gate.autonomous_today}/{overview.value.gate.autonomous_limit}
                        </p>
                      </div>
                      <div class="mt-pro-os-card">
                        <span class="mt-pro-os-step">4. 分级执行器 Actuators</span>
                        <strong>工作流 {overview.value.actuators.workflows_count} · 微应用 {overview.value.actuators.apps_count}</strong>
                        <p>
                          定时 {overview.value.actuators.crons_count} · 触发 {overview.value.actuators.triggers_count} · 专家 {overview.value.actuators.experts_count} · 长程 {overview.value.actuators.durable_tasks_active}
                        </p>
                      </div>
                      <div class="mt-pro-os-card">
                        <span class="mt-pro-os-step">5. 习惯进化 Evolution</span>
                        <strong>沉淀 {(overview.value.evolution.habit_workflows_count || 0) + (overview.value.evolution.habit_apps_count || 0)} 项资产</strong>
                        <p>
                          工作流 {overview.value.evolution.habit_workflows_count} · 微应用 {overview.value.evolution.habit_apps_count} · 已采纳 {overview.value.evolution.accepted_count} 次
                        </p>
                      </div>
                    </div>

                    <div class="mt-pro-os-bar">
                      <div class="mt-pro-os-links">
                        <button type="button" class="mt-link" onClick={() => mate.openPage('schedule')}>自动化工作流</button>
                        <button type="button" class="mt-link" onClick={() => mate.openPage('apps')}>微应用</button>
                        <button type="button" class="mt-link" onClick={() => mate.openPage('experts')}>专家与技能</button>
                        <button type="button" class="mt-link" onClick={() => void toggleLedger()}>
                          {showLedger.value ? '收起准入账本' : '查看自主准入账本'}
                        </button>
                      </div>
                      {(overview.value.evolution.habit_workflows_count + overview.value.evolution.habit_apps_count > 0) && (
                        <button type="button" class="mt-btn" disabled={exportingPack.value} onClick={() => void exportEvolvedPack()}>
                          <PackageCheck size={14} />{exportingPack.value ? '打包中…' : '导出沉淀资产包'}
                        </button>
                      )}
                    </div>
                    {showLedger.value && (
                      <pre class="mt-durable-diag">{ledgerText.value}</pre>
                    )}
                  </div>
                )}
              </section>
            )}

            {/* Collapsible Durable Background Tasks Control Panel (P3) */}
            <DurableTasksPanel />

            {/* Bidirectional Kanban Board synchronized with OpenLoops */}
            <KanbanFoldPanel onChanged={() => void load()} />

            {/* Collapsible World State + User Model + Active Watches inspector */}
            <section class="mt-pro-fold">
              <button type="button" class="mt-pro-fold-head" aria-expanded={showStateModel.value} onClick={() => { showStateModel.value = !showStateModel.value }}>
                <span class="mt-pro-fold-title">
                  <Cpu size={15} />
                  <strong>当前感知状态与搭档画像</strong>
                  <em>
                    {worldState.value?.observer_running ? '后台感知运行中' : '未开启后台感知'}
                    {' · '}关注 {totalWatches.value} 项
                    {' · '}画像 {propCount.value} 条
                  </em>
                </span>
                {showStateModel.value ? <ChevronDown size={15} /> : <ChevronRight size={15} />}
              </button>

              {showStateModel.value && (
                <div class="mt-pro-fold-body">
                  <div class="mt-pro-state-grid">
                    <div class="mt-pro-state-col">
                      <h4><Eye size={13} />环境上下文（World State）</h4>
                      <div class="mt-pro-kv"><strong>当前窗口：</strong>{worldState.value?.world.active_app || '—'} · {worldState.value?.world.active_window || '—'}</div>
                      <div class="mt-pro-kv">
                        <strong>桌面状态：</strong>
                        空闲 {worldState.value?.world.os_idle_secs ?? 0}s · {worldState.value?.world.is_fullscreen ? '全屏专注中' : '常规状态'}
                        {` · 5 分钟切窗 ${worldState.value?.world.app_switches_5m ?? 0} 次`}
                      </div>
                      <div class="mt-pro-kv">
                        <strong>工作区：</strong>
                        分支 {worldState.value?.world.workspace_branch || '—'} · 未提交改动 {worldState.value?.world.workspace_dirty_count ?? 0} 处
                      </div>
                      <div class="mt-pro-kv">
                        <strong>正在关注：</strong>
                        定时 {watches.value?.crons?.length ?? 0} 个 · 触发器 {watches.value?.triggers?.length ?? 0} 个 · 待办 {watches.value?.open_loops?.length ?? 0} 条
                        {worldState.value ? ` · 今日自主 ${worldState.value.autonomous_today}/${worldState.value.autonomous_limit}` : ''}
                      </div>
                      {(watches.value?.open_loops || []).slice(0, 4).map((loop, i) => (
                        <div key={i} class="mt-pro-sub-row"><span>待办</span>{loop}</div>
                      ))}
                    </div>

                    <div class="mt-pro-state-col">
                      <h4>搭档画像（Dynamic User Model）</h4>
                      {propCount.value === 0 ? (
                        <p class="mt-pro-muted-tip">还没有推断出偏好或目标；随着协作推进，搭档会自动总结并在空闲时淡出陈旧条目。</p>
                      ) : (
                        (worldState.value?.user_model?.propositions || []).map(p => (
                          <div key={p.id} class="mt-pro-prop">
                            <div class="mt-pro-prop-main">
                              <span class="mt-pro-badge">{propCategoryLabel(p.category)} · {(p.confidence * 100).toFixed(0)}%</span>
                              {p.pinned && <span class="mt-pro-badge ok">已确认</span>}
                              <span>{p.statement}</span>
                            </div>
                            <div class="mt-pro-prop-ctl">
                              {!p.pinned && (
                                <button type="button" class="mt-icon-btn" title="确认准确" aria-label="确认准确" onClick={() => void manageProp(p.id, 'confirm')}>
                                  <Check size={14} />
                                </button>
                              )}
                              <button type="button" class="mt-icon-btn danger" title="忘掉这条" aria-label="忘掉这条" onClick={() => void manageProp(p.id, 'delete')}>
                                <Trash2 size={14} />
                              </button>
                            </div>
                          </div>
                        ))
                      )}
                    </div>
                  </div>
                </div>
              )}
            </section>

            {/* Collapsible Muted Patterns */}
            {muted.value.length > 0 && (
              <section class="mt-pro-fold">
                <button type="button" class="mt-pro-fold-head" aria-expanded={showMuted.value} onClick={() => { showMuted.value = !showMuted.value }}>
                  <span class="mt-pro-fold-title">
                    <VolumeX size={15} />
                    <strong>已屏蔽的提醒类型</strong>
                    <em>{muted.value.length} 类</em>
                  </span>
                  {showMuted.value ? <ChevronDown size={15} /> : <ChevronRight size={15} />}
                </button>
                {showMuted.value && (
                  <div class="mt-pro-fold-body">
                    {muted.value.map(m => (
                      <div key={m.key} class="mt-pro-mute-row">
                        <span>{m.label || m.key}</span>
                        <button type="button" class="mt-btn" onClick={() => void unmute(m.key)}>恢复提醒</button>
                      </div>
                    ))}
                  </div>
                )}
              </section>
            )}
          </div>
        </div>
      </section>
    )
  },
})
