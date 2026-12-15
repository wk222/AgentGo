import { computed, defineComponent, onMounted, ref, type PropType } from 'vue'
import { Check, ChevronDown, ChevronRight, Cpu, Eye, Play, RefreshCw, RotateCcw, Sparkles, Trash2, VolumeX, X } from 'lucide-vue-next'
import { wailsCall } from '../../shared/wails'
import { notify } from '../../shared/ui/notify'
import type { ActiveWatchesReply, ProactiveDelivery, ProactiveMuteRule, ProactiveReportDTO, ProactiveWorldStateReply } from '../../shared/ipc/types'
import { useProactive } from '../../stores/useProactive'
import './proactive-inbox.css'

const SOURCE_LABELS: Record<string, string> = {
  pattern: '重复纠偏',
  model: '智能观察',
  open_loop: '未闭环待办',
  cron: '定时任务',
  trigger: '事件触发',
  heartbeat: '目标巡检',
  workspace: '工作区信号',
  approval: '等待确认',
  state: '状态发现',
}

const PROP_CATEGORY_LABELS: Record<string, string> = {
  goal: '目标',
  habit: '习惯',
  preference: '偏好',
  knowledge: '认知',
  progress: '进展',
}

const STAGE_LABELS: Record<string, string> = {
  prepare: '沙盒预做就绪',
  notify: '优先提醒',
  inbox: '收件箱',
  digest: '轻量摘要',
}

function formatRelTime(unixSec: number): string {
  if (!unixSec) return ''
  const diff = Math.max(0, Math.floor(Date.now() / 1000) - unixSec)
  if (diff < 60) return '刚刚'
  if (diff < 3600) return `${Math.floor(diff / 60)} 分钟前`
  if (diff < 86400) return `${Math.floor(diff / 3600)} 小时前`
  return `${Math.floor(diff / 86400)} 天前`
}

export default defineComponent({
  name: 'ProactiveInbox',
  props: {
    onJumpSession: { type: Function as PropType<(sessionId: string) => void>, default: undefined },
    onOpenSettings: { type: Function as PropType<() => void>, default: undefined },
  },
  setup(props) {
    const proactiveStore = useProactive()
    const items = ref<ProactiveDelivery[]>([])
    const muted = ref<ProactiveMuteRule[]>([])
    const report = ref<ProactiveReportDTO | null>(null)
    const watches = ref<ActiveWatchesReply | null>(null)
    const worldState = ref<ProactiveWorldStateReply | null>(null)
    const unread = ref(0)
    const enabled = ref(false)
    const includeHandled = ref(false)
    const scanning = ref(false)
    const busyId = ref('')
    const expandedEvidence = ref<Record<string, boolean>>({})
    const showWatches = ref(false)
    const showStateModel = ref(false)
    const showMuted = ref(false)

    const load = async () => {
      try {
        const [inbox, rep, w, ws] = await Promise.all([
          wailsCall('ListProactiveInbox', 50, includeHandled.value),
          wailsCall('GetProactiveReport', 7).catch(() => null),
          wailsCall('ListActiveWatches').catch(() => null),
          wailsCall('GetProactiveWorldState').catch(() => null),
        ])
        if (inbox && typeof inbox === 'object') {
          items.value = Array.isArray(inbox.items) ? inbox.items : []
          muted.value = Array.isArray(inbox.muted) ? inbox.muted : []
          unread.value = Number(inbox.unread || 0)
          enabled.value = Boolean(inbox.enabled)
        }
        if (rep && typeof rep === 'object') report.value = rep
        if (w && typeof w === 'object') watches.value = w
        if (ws && typeof ws === 'object') worldState.value = ws
        void proactiveStore.refresh()
      } catch (e: any) {
        notify.error(`读取收件箱失败：${e?.message || e}`)
      }
    }

    onMounted(() => { void load() })

    const triggerScan = async () => {
      scanning.value = true
      try {
        const res = await wailsCall('TriggerProactiveScan')
        if (res?.success === false) {
          notify.error(res.error || '扫描失败')
        } else {
          notify.success(`扫描完成：新增 ${Number(res?.new_pattern || 0) + Number(res?.new_model || 0)} 条建议`)
        }
        await load()
      } catch (e: any) {
        notify.error(`扫描失败：${e?.message || e}`)
      } finally {
        scanning.value = false
      }
    }

    const act = async (it: ProactiveDelivery, action: 'accept' | 'apply_prepare' | 'run_task' | 'undo_autonomous' | 'ignore' | 'mute') => {
      if (busyId.value) return
      busyId.value = it.id
      try {
        const res = await wailsCall('ActOnProactiveItem', it.id, action, '')
        if (res?.success === false) {
          notify.error(res.error || '操作失败')
          return
        }
        if (action === 'apply_prepare') notify.success('已应用沙盒预做结果')
        else if (action === 'run_task') notify.success(res?.task_id ? '已派发后台执行' : '已采纳并准备执行')
        else if (action === 'undo_autonomous') notify.info('已记录撤销并反馈用户模型')
        else if (action === 'accept') notify.success('已采纳')
        else if (action === 'mute') notify.info('已记录：不再提示此类事项')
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
        notify.success(action === 'confirm' ? '已确认并置顶该认知命题' : '已删除该推断命题')
        await load()
      } catch (e: any) {
        notify.error(`操作失败：${e?.message || e}`)
      }
    }

    const unmute = async (key: string) => {
      try {
        await wailsCall('UnmuteProactivePattern', key)
        notify.success('已恢复提示该类建议')
        await load()
      } catch (e: any) {
        notify.error(`取消屏蔽失败：${e?.message || e}`)
      }
    }

    const totalWatches = computed(() => watches.value?.total ?? 0)

    return () => (
      <div class="pi-wrap">
        <div class="pi-toolbar">
          <div class="pi-toolbar-left">
            <span class={['pi-pill', unread.value > 0 ? 'accent' : '']}>
              未处理 {unread.value} 条
            </span>
            <span class={['pi-pill', enabled.value ? 'accent' : 'warn']}>
              {enabled.value ? '主动观察已开启' : '当前为关闭（仅记录后台任务结果）'}
            </span>
            {report.value && (
              <span class="pi-pill" title="最近 7 天互动纠偏与校准情况">
                7日纠偏 {report.value.friction.steers + report.value.friction.approval_rejections + report.value.friction.rollbacks} 次
                · 校准样本 {report.value.calibration.resolved}
              </span>
            )}
          </div>
          <div class="pi-toolbar-right">
            <label class="pi-check">
              <input
                type="checkbox"
                checked={includeHandled.value}
                onChange={(e: Event) => {
                  includeHandled.value = (e.target as HTMLInputElement).checked
                  void load()
                }}
              />
              显示已处理
            </label>
            {props.onOpenSettings && (
              <button class="tm-btn sm" onClick={props.onOpenSettings}>
                主动式偏好设置
              </button>
            )}
            <button class="tm-btn sm primary" disabled={scanning.value} onClick={triggerScan}>
              <RefreshCw size={12} class={scanning.value ? 'spin' : ''} />
              {scanning.value ? '扫描中…' : '立即扫描'}
            </button>
          </div>
        </div>

        {/* Active Watches Strip */}
        <div class="pi-watches">
          <button type="button" class="pi-watches-head" onClick={() => { showWatches.value = !showWatches.value }}>
            <span>
              <Eye size={13} style={{ verticalAlign: 'middle', marginRight: '6px' }} />
              <strong>正在盯着 {totalWatches.value} 件事</strong>
              <span style={{ color: 'var(--text-dim)', marginLeft: '8px' }}>
                （哨兵触发器 {watches.value?.triggers?.length ?? 0} · 定时任务 {watches.value?.crons?.length ?? 0} · 未闭环待办 {watches.value?.open_loops?.length ?? 0}）
              </span>
            </span>
            {showWatches.value ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
          </button>
          {showWatches.value && (
            <div class="pi-watches-list">
              {(watches.value?.triggers || []).map(tr => (
                <div key={tr.id} class="pi-watch-row">
                  <span class="pi-watch-tag">触发器 · {tr.kind}</span>
                  <span>{tr.title || tr.prompt || tr.path || tr.id}</span>
                </div>
              ))}
              {(watches.value?.crons || []).map(c => (
                <div key={c.id} class="pi-watch-row">
                  <span class="pi-watch-tag">定时 · {c.spec}</span>
                  <span>{c.title}</span>
                </div>
              ))}
              {(watches.value?.open_loops || []).map((loop, idx) => (
                <div key={idx} class="pi-watch-row">
                  <span class="pi-watch-tag">GOAL 待办</span>
                  <span>{loop}</span>
                </div>
              ))}
              {totalWatches.value === 0 && <span>当前没有活跃哨兵、定时任务或未闭环待办。</span>}
            </div>
          )}
        </div>

        {/* World State & Dynamic User Model Inspector */}
        {worldState.value && (
          <div class="pi-watches">
            <button type="button" class="pi-watches-head" onClick={() => { showStateModel.value = !showStateModel.value }}>
              <span>
                <Cpu size={13} style={{ verticalAlign: 'middle', marginRight: '6px' }} />
                <strong>环境状态与动态用户模型（World State / User Model）</strong>
                <span style={{ color: 'var(--text-dim)', marginLeft: '8px' }}>
                  （{worldState.value.observer_running ? '后台感知运行中' : '按需/事件感知'}
                  · 推断命题 {worldState.value.user_model?.propositions?.length ?? 0} 条
                  · 今日自主 {worldState.value.autonomous_today}/{worldState.value.autonomous_limit}）
                </span>
              </span>
              {showStateModel.value ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
            </button>
            {showStateModel.value && (
              <div class="pi-state-grid">
                <div class="pi-state-col">
                  <h4>🌍 World State 环境上下文</h4>
                  <div class="pi-kv-row">
                    <strong>当前窗口：</strong>
                    {worldState.value.world.active_app || '—'} · {worldState.value.world.active_window || '—'}
                  </div>
                  <div class="pi-kv-row">
                    <strong>OS 空闲 / 全屏：</strong>
                    {worldState.value.world.os_idle_secs ?? 0}s · {worldState.value.world.is_fullscreen ? '全屏勿扰中' : '非全屏'}
                    {` · 5分钟切窗 ${worldState.value.world.app_switches_5m ?? 0} 次`}
                  </div>
                  <div class="pi-kv-row">
                    <strong>工作区：</strong>
                    分支 {worldState.value.world.workspace_branch || '—'} · 未提交 {worldState.value.world.workspace_dirty_count ?? 0} 项
                  </div>
                  {(worldState.value.world.timeline || []).slice(-5).reverse().map((ev, idx) => (
                    <div key={idx} class="pi-kv-row">
                      <span class="pi-watch-tag">{ev.kind}</span> {ev.app || ''} {ev.detail || ev.title || ''}
                    </div>
                  ))}
                </div>
                <div class="pi-state-col">
                  <h4>🧠 Dynamic User Model（目标 / 习惯 / 进展）</h4>
                  {(worldState.value.user_model?.propositions || []).length === 0 ? (
                    <div class="pi-kv-row">尚未推断出用户状态命题，系统会随交互和环境变化持续更新并按置信度衰减。</div>
                  ) : (
                    (worldState.value.user_model?.propositions || []).slice(0, 8).map(p => (
                      <div key={p.id} class="pi-prop-row">
                        <div class="pi-prop-main">
                          <span class="pi-watch-tag" style={{ marginRight: '6px' }}>
                            {PROP_CATEGORY_LABELS[p.category] || p.category} · {(p.confidence * 100).toFixed(0)}%
                          </span>
                          {p.pinned && <span class="pi-watch-tag" style={{ marginRight: '6px' }}>已固定</span>}
                          <span>{p.statement}</span>
                        </div>
                        <div class="pi-prop-actions">
                          {!p.pinned && (
                            <button class="tm-btn sm" title="确认并固定此命题" onClick={() => manageProp(p.id, 'confirm')}>
                              <Check size={11} />
                            </button>
                          )}
                          <button class="tm-btn sm" title="删除此命题" onClick={() => manageProp(p.id, 'delete')}>
                            <Trash2 size={11} />
                          </button>
                        </div>
                      </div>
                    ))
                  )}
                </div>
              </div>
            )}
          </div>
        )}

        {/* Inbox Cards */}
        {items.value.length === 0 ? (
          <div class="tm-empty">
            <div class="tm-empty-title">主动收件箱暂空</div>
            <div class="tm-empty-sub">
              {enabled.value
                ? 'AgentGo 会在发现重复纠偏、未闭环承诺、工作区异常或后台任务完成后，克制地归档高价值建议到这里。'
                : '你可以点击上方「立即扫描」或前往设置开启主动式观察与预做沙盒。'}
            </div>
          </div>
        ) : (
          <div class="pi-list">
            {items.value.map(it => {
              const handled = !!it.verdict && it.verdict !== 'none'
              const isAutoDone = it.category === 'autonomous_done'
              const isPrepare = it.stage === 'prepare' || it.category === 'rule_patch' || it.category === 'prepare_fork'
              const hasExecPrompt = !!it.payload?.execution_prompt && !isAutoDone
              const expSec = Number(it.payload?.expires_at || 0)
              const previewText = it.payload?.diff_summary || it.payload?.draft_text || ''
              const sid = it.payload?.session_id || it.session_id || ''
              const evOpen = !!expandedEvidence.value[it.id]

              return (
                <div key={it.id} class={['pi-card', isPrepare && 'is-prepare', handled && 'is-handled']}>
                  <div class="pi-card-head">
                    <div class="pi-card-badges">
                      <span class={['pi-badge', isAutoDone ? 'stage-auto' : `stage-${it.stage}`]}>
                        {isAutoDone ? '已自主执行' : (STAGE_LABELS[it.stage] || it.stage)}
                      </span>
                      <span class="pi-badge">{SOURCE_LABELS[it.source || ''] || it.source || '系统建议'}</span>
                      {expSec > 0 && <span class="pi-badge">时效截止 {new Date(expSec * 1000).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' })}</span>}
                      {handled && <span class="pi-badge">已处理：{it.verdict}</span>}
                    </div>
                    <span class="pi-time">{formatRelTime(it.at)}</span>
                  </div>

                  <div class="pi-card-title">{it.task}</div>

                  {previewText && <pre class="pi-preview">{previewText}</pre>}

                  <button
                    type="button"
                    class="pi-evidence-toggle"
                    onClick={() => { expandedEvidence.value[it.id] = !evOpen }}
                  >
                    {evOpen ? '收起依据与效用详情' : `查看依据与判决（Can ${(it.can * 100).toFixed(0)}% · Want ${(it.want * 100).toFixed(0)}%）`}
                  </button>

                  {evOpen && (
                    <div class="pi-evidence-box">
                      <span><strong>原因：</strong>{it.reason || '—'}</span>
                      <span><strong>预计净收益：</strong>{Math.round(it.utility)}s（Can {(it.can * 100).toFixed(0)}% · Want {(it.want * 100).toFixed(0)}%）</span>
                      {it.payload?.timing_note && <span><strong>时机与风险评估：</strong>{it.payload.timing_note}</span>}
                      {Array.isArray(it.evidence) && it.evidence.length > 0 && (
                        <span><strong>引用依据：</strong>{it.evidence.join(', ')}</span>
                      )}
                    </div>
                  )}

                  {!handled && (
                    <div class="pi-card-actions">
                      <div class="pi-actions-left">
                        {hasExecPrompt ? (
                          <button
                            class="tm-btn sm primary"
                            disabled={busyId.value === it.id}
                            onClick={() => act(it, 'run_task')}
                          >
                            <Play size={12} /> 立即执行
                          </button>
                        ) : (
                          <button
                            class="tm-btn sm primary"
                            disabled={busyId.value === it.id}
                            onClick={() => act(it, isPrepare ? 'apply_prepare' : 'accept')}
                          >
                            {isPrepare ? <Sparkles size={12} /> : <Check size={12} />}
                            {isAutoDone ? '有帮助'
                              : it.category === 'rule_patch' ? '一键写入 RULES.md'
                                : it.category === 'prepare_fork' ? '一键合并预做修改'
                                  : it.category === 'open_loop' ? '转入待办看板' : '采纳'}
                          </button>
                        )}
                        {isAutoDone && (
                          <button
                            class="tm-btn sm"
                            disabled={busyId.value === it.id}
                            onClick={() => act(it, 'undo_autonomous')}
                          >
                            <RotateCcw size={12} /> 撤销回滚
                          </button>
                        )}
                        {sid && props.onJumpSession && (
                          <button class="tm-btn sm" onClick={() => props.onJumpSession?.(sid)}>
                            ↗ 打开相关对话
                          </button>
                        )}
                        <button
                          class="tm-btn sm"
                          disabled={busyId.value === it.id}
                          onClick={() => act(it, 'ignore')}
                        >
                          <X size={12} /> 忽略
                        </button>
                      </div>
                      <button
                        class="tm-btn sm danger"
                        disabled={busyId.value === it.id}
                        onClick={() => act(it, 'mute')}
                      >
                        <VolumeX size={12} /> 别再提这类
                      </button>
                    </div>
                  )}
                </div>
              )
            })}
          </div>
        )}

        {/* Muted Rules */}
        {muted.value.length > 0 && (
          <div class="pi-muted-panel">
            <button type="button" class="pi-watches-head" onClick={() => { showMuted.value = !showMuted.value }}>
              <span>已屏蔽不再提示的类别 ({muted.value.length})</span>
              {showMuted.value ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
            </button>
            {showMuted.value && (
              <div class="pi-watches-list">
                {muted.value.map(m => (
                  <div key={m.key} class="pi-muted-row">
                    <span>{m.label || m.key}</span>
                    <button class="tm-btn sm" onClick={() => unmute(m.key)}>恢复提示</button>
                  </div>
                ))}
              </div>
            )}
          </div>
        )}
      </div>
    )
  },
})
