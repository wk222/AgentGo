// Right panel, "概览": Unified Task Context Cockpit uniting run configuration, active
// expert/extension capability stack, pending open-loop items, and quick workflows/micro-apps.
import { computed, defineComponent, onMounted, ref, watch } from 'vue'
import { Blocks, Check, ChevronDown, ChevronRight, History, LayoutGrid, Play, RotateCcw, Sparkles, Terminal, Workflow, X } from 'lucide-vue-next'
import { useChatContext } from '@agentgo/features/chat/chatContext'
import { sessionIdOf, sessionTitle } from '@agentgo/stores/useChat'
import { useWorkspace } from '@agentgo/stores/useWorkspace'
import { useLlmSettings } from '@agentgo/stores/useLlmSettings'
import { wailsCall } from '@agentgo/shared/wails'
import { confirmDialog, notify } from '@agentgo/shared/ui/notify'
import type { ContextReport, UnifiedCapabilityHubReply } from '@agentgo/shared/ipc/types'
import type { RollbackPreview, TurnCheckpoint } from '@agentgo/stores/turnCheckpointModel'
import { isHandledItem } from '../models/proactiveModel'
import { modeForPreset, permissionById } from '../product'
import { visibleMessages } from '../models/transcript'
import { usePermission } from '../state/usePermission'
import { useMate } from '../state/useMate'
import { pickWorkspaceFolder } from '../state/workspaceActions'

function fmtTime(v: unknown): string {
  const t = Date.parse(String(v || ''))
  if (Number.isNaN(t)) return ''
  const d = new Date(t)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

export default defineComponent({
  name: 'MateOverview',
  setup() {
    const ctx = useChatContext()
    const ws = useWorkspace()
    const llm = useLlmSettings()
    const perm = usePermission()
    const mate = useMate()

    const hub = ref<UnifiedCapabilityHubReply | null>(null)
    const ctxReport = ref<ContextReport | null>(null)
    const showCtxReport = ref(false)
    const checkpoints = ref<TurnCheckpoint[]>([])
    const showCheckpoints = ref(false)
    const previewMap = ref<Record<string, RollbackPreview>>({})
    const busyRollback = ref('')

    const loadHub = async () => {
      try {
        const res = await wailsCall('GetUnifiedCapabilityHub').catch(() => null)
        if (res && typeof res === 'object') {
          hub.value = res
        }
        if (ctx.sessionId) {
          const [rep, cps] = await Promise.all([
            wailsCall('GetContextReport', ctx.sessionId).catch(() => null),
            wailsCall('ListTurnCheckpoints', ctx.sessionId).catch(() => null),
          ])
          ctxReport.value = rep?.available && rep.report ? rep.report : null
          checkpoints.value = Array.isArray(cps?.checkpoints) ? cps.checkpoints : []
        } else {
          ctxReport.value = null
          checkpoints.value = []
        }
      } catch {
        hub.value = null
      }
    }
    onMounted(() => { void loadHub() })
    watch(() => ctx.sessionId, () => { void loadHub() })

    const session = computed(() => ctx.sessions.find(s => sessionIdOf(s) === ctx.sessionId))
    const status = computed(() => (ctx.awaitingInteract ? '等你确认' : ctx.sending ? '进行中' : '空闲'))

    const activePacks = computed(() => (hub.value?.extension_packs || []).filter(p => p.enabled))
    const openLoops = computed(() => (hub.value?.open_loops || []).filter(it => !isHandledItem(it)).slice(0, 3))
    const quickWorkflows = computed(() => (hub.value?.workflows || []).slice(0, 3))
    const quickApps = computed(() => (hub.value?.apps || []).slice(0, 3))

    const actLoop = async (id: string, action: 'accept' | 'ignore') => {
      try {
        const res = await wailsCall('ActOnProactiveItem', id, action, '')
        if (res?.success === false) {
          notify.error(res.error || '操作失败')
          return
        }
        await loadHub()
      } catch (e: any) {
        notify.error(`操作失败：${e?.message || e}`)
      }
    }

    const triggerWorkflow = async (id: string, name: string) => {
      try {
        const res = await wailsCall('RunWorkflow', id, '')
        if (res?.success === false) {
          notify.warning(`工作流提示：${res.error || '请在自动化页面查看'}`)
          mate.openPage('schedule')
        } else {
          notify.success(`已运行工作流「${name}」`)
        }
      } catch (e: any) {
        notify.error(`运行失败：${e?.message || e}`)
      }
    }

    const switchingHarness = ref(false)
    const switchHarness = async (harnessId: string) => {
      if (!harnessId || switchingHarness.value) return
      switchingHarness.value = true
      try {
        const res = await wailsCall('SetSessionHarness', ctx.sessionId, harnessId)
        if (res?.success === false) {
          notify.error(res.error || '切换运行 Harness 失败')
          return
        }
        notify.success('已切换当前会话运行形态')
        await loadHub()
      } catch (e: any) {
        notify.error(`切换失败：${e?.message || e}`)
      } finally {
        switchingHarness.value = false
      }
    }

    const previewRollback = async (cpId: string) => {
      if (!ctx.sessionId) return
      try {
        const res = await wailsCall('PreviewTurnRollback', ctx.sessionId, cpId)
        if (res?.busy) {
          notify.warning(res.busy)
          return
        }
        if (res?.success === false) {
          notify.error(res.error || '读取回滚预览失败')
          return
        }
        if (res?.preview) {
          previewMap.value[cpId] = res.preview
        }
      } catch (e: any) {
        notify.error(`预览失败：${e?.message || e}`)
      }
    }

    const rollbackTurn = async (cp: TurnCheckpoint) => {
      if (!ctx.sessionId || busyRollback.value) return
      const ok = await confirmDialog(
        `将工作区文件恢复到第 ${cp.seq} 轮之前的快照（系统会先自动备份当前状态以便撤销）？`,
        { title: '确认按轮回滚工作区', okText: '确认回滚', danger: true },
      )
      if (!ok) return
      busyRollback.value = cp.id
      try {
        const res = await wailsCall('RollbackToTurn', ctx.sessionId, cp.id)
        if (res?.busy) {
          notify.warning('任务运行或待审批中，暂不可回滚')
          return
        }
        if (res?.success === false) {
          notify.error(res.error || '回滚部分或全部失败')
        } else {
          const r = res?.result
          notify.success(`已回滚：恢复 ${r?.restored ?? 0} 个、重建 ${r?.recreated ?? 0} 个、删除 ${r?.deleted ?? 0} 个文件`)
        }
        await loadHub()
      } catch (e: any) {
        notify.error(`回滚失败：${e?.message || e}`)
      } finally {
        busyRollback.value = ''
      }
    }

    const row = (label: string, value: string, sub = '') => (
      <div class="mt-kv">
        <dt>{label}</dt>
        <dd>
          <span class="mt-kv-value">{value}</span>
          {sub && <span class="mt-kv-sub" title={sub}>{sub}</span>}
        </dd>
      </div>
    )

    return () => {
      const mode = modeForPreset(ctx.modeProfile, ctx.modeCanvas)
      const updated = fmtTime(session.value?.updated_at ?? session.value?.updated)
      const boundExpert = mate.ui.boundExpert?.sessionId === ctx.sessionId
        ? mate.ui.boundExpert.name
        : mate.ui.expert?.name || ''

      return (
        <div class="mt-overview">
          <h3 class="mt-sec">这个任务</h3>
          <dl class="mt-kvs">
            {row('名称', ctx.sessionId ? sessionTitle(session.value) : '新任务')}
            {row('状态', status.value)}
            {row('对话', `${visibleMessages(ctx.messages).length} 条消息`, updated ? `最近更新 ${updated}` : '')}
          </dl>

          <h3 class="mt-sec">运行方式</h3>
          <dl class="mt-kvs">
            {row('任务模式', mode?.label ?? '自定义', mode?.hint ?? '不是这个产品提供的档位，在设置里改过')}
            {row('操作前确认', permissionById(perm.control.value).label, permissionById(perm.control.value).hint)}
            {row('模型', llm.status.value.ok === false ? '未配置' : llm.form.value.model)}
          </dl>

          <h3 class="mt-sec">当前生效能力栈</h3>
          <div class="mt-cockpit-card">
            <div class="mt-cockpit-line">
              <Sparkles size={13} />
              <span>当前专家：<strong>{boundExpert || '通用搭档'}</strong></span>
            </div>
            {hub.value?.effective_harness && (
              <div class="mt-cockpit-harness">
                <div class="mt-cockpit-line">
                  <span>
                    Harness：<strong>{hub.value.effective_harness.harness_label || hub.value.effective_harness.harness_id}</strong>
                  </span>
                  <span class={['mt-tag', hub.value.effective_harness.proactive_enabled ? 'ok' : 'soft']}>
                    {hub.value.effective_harness.proactive_enabled ? '主动感知开启' : '按需触发'}
                  </span>
                </div>
                {Array.isArray(hub.value.harnesses) && hub.value.harnesses.length > 0 && (
                  <select
                    class="mt-cockpit-select"
                    aria-label="切换运行 Harness"
                    disabled={switchingHarness.value}
                    value={hub.value.effective_harness.harness_id}
                    onChange={(e: Event) => { void switchHarness((e.target as HTMLSelectElement).value) }}
                  >
                    {hub.value.harnesses.map(h => (
                      <option key={h.id} value={h.id}>{h.label || h.name || h.id}</option>
                    ))}
                  </select>
                )}
              </div>
            )}
            <div class="mt-cockpit-line">
              <Blocks size={13} />
              <span>激活扩展包：<strong>{activePacks.value.length}</strong> 个 · 连接器：<strong>{hub.value?.connectors_count ?? 0}</strong></span>
            </div>
            {activePacks.value.length > 0 && (
              <div class="mt-cockpit-pills">
                {activePacks.value.map(pk => <span key={pk.id} class="mt-tag soft">{pk.name}</span>)}
              </div>
            )}
            <div class="mt-cockpit-actions">
              <button type="button" class="mt-btn" onClick={() => mate.openPalette('')}>
                <Terminal size={12} />召唤全部能力 (Ctrl+K)
              </button>
              <button type="button" class="mt-btn" onClick={() => mate.openPage('extensions')}>扩展中心</button>
            </div>
          </div>

          {openLoops.value.length > 0 && (
            <>
              <h3 class="mt-sec">待闭环提醒<em>{openLoops.value.length}</em></h3>
              <div class="mt-cockpit-list">
                {openLoops.value.map(item => (
                  <div key={item.id} class="mt-cockpit-item">
                    <div class="mt-cockpit-item-text">
                      <strong>{item.task}</strong>
                      {item.reason && <span>{item.reason}</span>}
                    </div>
                    <div class="mt-cockpit-item-btns">
                      <button type="button" class="mt-icon-btn" title="采用" aria-label="采用" onClick={() => void actLoop(item.id, 'accept')}>
                        <Check size={13} />
                      </button>
                      <button type="button" class="mt-icon-btn" title="忽略" aria-label="忽略" onClick={() => void actLoop(item.id, 'ignore')}>
                        <X size={13} />
                      </button>
                    </div>
                  </div>
                ))}
              </div>
            </>
          )}

          {(quickApps.value.length > 0 || quickWorkflows.value.length > 0) && (
            <>
              <h3 class="mt-sec">快捷工作流与微应用</h3>
              <div class="mt-cockpit-list">
                {quickWorkflows.value.map(wf => (
                  <button key={`wf:${wf.id}`} type="button" class="mt-cockpit-quick" onClick={() => void triggerWorkflow(wf.id, wf.name)}>
                    <Workflow size={13} />
                    <span>{wf.name}</span>
                    <Play size={12} class="mt-cockpit-go" />
                  </button>
                ))}
                {quickApps.value.map(app => (
                  <button key={`app:${app.name}`} type="button" class="mt-cockpit-quick" onClick={() => mate.openApp(app.name)}>
                    <LayoutGrid size={13} />
                    <span>{app.name}</span>
                  </button>
                ))}
              </div>
            </>
          )}

          <h3 class="mt-sec">工作文件夹</h3>
          <dl class="mt-kvs">
            {row('当前', ws.info.value?.name || '未选择', ws.info.value?.warning || ws.info.value?.root || '')}
          </dl>
          <div class="mt-overview-actions">
            <button type="button" class="mt-btn" disabled={ctx.sending} title={ctx.sending ? '任务进行中，暂不能更换' : ''} onClick={() => { void pickWorkspaceFolder() }}>更换文件夹</button>
            <button type="button" class="mt-btn" onClick={() => mate.openSettings('model')}>打开设置</button>
          </div>

          {ctxReport.value && (
            <>
              <button type="button" class="mt-overview-fold" onClick={() => { showCtxReport.value = !showCtxReport.value }}>
                <span>上下文预算 · {ctxReport.value.total_tokens} tokens</span>
                {showCtxReport.value ? <ChevronDown size={13} /> : <ChevronRight size={13} />}
              </button>
              {showCtxReport.value && (
                <div class="mt-cockpit-card">
                  <div class="mt-cockpit-line">
                    <span>总用量：<strong>{ctxReport.value.total_tokens}</strong> / {ctxReport.value.budget_limit || ctxReport.value.model_context_window || '-'}</span>
                  </div>
                  {(ctxReport.value.segments || []).slice(0, 6).map(seg => (
                    <div key={seg.source} class="mt-cockpit-seg">
                      <span>{seg.source}</span>
                      <span>{seg.token_count} ({seg.percentage.toFixed(0)}%)</span>
                    </div>
                  ))}
                </div>
              )}
            </>
          )}

          {checkpoints.value.length > 0 && (
            <>
              <button type="button" class="mt-overview-fold" onClick={() => { showCheckpoints.value = !showCheckpoints.value }}>
                <span><History size={12} /> 按轮回滚点 · {checkpoints.value.length} 个</span>
                {showCheckpoints.value ? <ChevronDown size={13} /> : <ChevronRight size={13} />}
              </button>
              {showCheckpoints.value && (
                <div class="mt-cockpit-list">
                  {[...checkpoints.value].reverse().slice(0, 6).map(cp => {
                    const prev = previewMap.value[cp.id]
                    return (
                      <div key={cp.id} class="mt-cockpit-card">
                        <div class="mt-cockpit-line">
                          <strong>第 {cp.seq} 轮</strong>
                          <span>{cp.files} 个文件 · {fmtTime(cp.created_at * 1000)}</span>
                        </div>
                        {cp.prompt && <div class="mt-cockpit-sub">{cp.prompt}</div>}
                        {prev && (
                          <div class="mt-cockpit-sub">
                            预计：恢复 {prev.restore} · 重建 {prev.recreate} · 删除 {prev.delete}
                          </div>
                        )}
                        <div class="mt-cockpit-actions">
                          <button type="button" class="mt-btn" onClick={() => void previewRollback(cp.id)}>预览</button>
                          <button
                            type="button"
                            class="mt-btn"
                            disabled={busyRollback.value === cp.id || ctx.sending}
                            onClick={() => void rollbackTurn(cp)}
                          >
                            <RotateCcw size={12} />回滚至此轮
                          </button>
                        </div>
                      </div>
                    )
                  })}
                </div>
              )}
            </>
          )}
        </div>
      )
    }
  },
})
