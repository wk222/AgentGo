// 安全中心 → 按操作面精细授权、已授权工作区外目录、本会话记住的工具与审批摩擦统计。
import { computed, defineComponent, onMounted, ref, watch } from 'vue'
import { ChevronDown, ChevronRight, FolderKey, RefreshCw, Shield, SlidersHorizontal, Trash2 } from 'lucide-vue-next'
import { confirmDialog, notify } from '@agentgo/shared/ui/notify'
import { wailsCall } from '@agentgo/shared/wails'
import {
  buildNextSurfaces, countSurfaceOverrides, summarizeFriction, SURFACE_ITEMS, SURFACE_MODES,
  surfaceLabel, surfaceModeLabel,
} from '../../models/securitySurfacesModel'
import { useMateChat } from '../../state/mateChat'
import { usePermission } from '../../state/usePermission'
import { SetCard, SetNote, SetRow, segmented } from './atoms'

interface PathGrantRow {
  workspace: string
  path: string
}

export default defineComponent({
  name: 'MateSurfacePolicySection',
  setup() {
    const perm = usePermission()
    const chat = useMateChat()

    const surfaces = ref<Record<string, string>>({})
    const savingSurface = ref(false)
    const grants = ref<PathGrantRow[]>([])
    const rememberedTools = ref<string[]>([])
    const busyGrant = ref('')

    const showFriction = ref(false)
    const frictionDays = ref<'7' | '30' | '0'>('30')
    const frictionRaw = ref<any>(null)
    const loadingFriction = ref(false)

    const overrideCount = computed(() => countSurfaceOverrides(surfaces.value))
    const friction = computed(() => summarizeFriction(frictionRaw.value))

    const loadAll = async () => {
      const sid = chat.sessionId.value
      const [pol, pg, rem] = await Promise.all([
        wailsCall('GetGovernancePolicy').catch(() => null),
        wailsCall('ListPathGrants', '').catch(() => null),
        sid ? wailsCall('ListRememberedTools', sid).catch(() => []) : Promise.resolve([]),
      ])
      if (pol && typeof pol === 'object') {
        surfaces.value = { ...(pol.surfaces || {}) }
      }
      grants.value = Array.isArray(pg?.grants) ? pg.grants : []
      rememberedTools.value = Array.isArray(rem) ? rem : []
    }

    const loadFriction = async () => {
      loadingFriction.value = true
      try {
        const d = Number(frictionDays.value)
        const since = d > 0 ? Math.floor(Date.now() / 1000) - d * 86400 : 0
        const res = await wailsCall('GetApprovalFriction', since).catch(() => null)
        frictionRaw.value = res?.report ?? null
      } finally {
        loadingFriction.value = false
      }
    }

    onMounted(() => { void loadAll() })
    watch(() => perm.control.value, () => { void loadAll() })
    watch(() => chat.sessionId.value, () => { void loadAll() })

    const updateSurface = async (surfaceId: string, mode: string) => {
      if (savingSurface.value) return
      savingSurface.value = true
      const next = buildNextSurfaces(surfaces.value, surfaceId, mode)
      try {
        const res = await wailsCall('SetGovernanceSurfaces', next)
        if (res?.success === false) {
          notify.error(String(res.error || '保存分面策略失败'))
          return
        }
        surfaces.value = { ...(res?.surfaces || next) }
        notify.success(`「${surfaceLabel(surfaceId)}」已设为${surfaceModeLabel(mode)}`)
      } catch (e: any) {
        notify.error(`保存失败：${e?.message || e}`)
      } finally {
        savingSurface.value = false
      }
    }

    const resetSurfaces = async () => {
      if (savingSurface.value || overrideCount.value === 0) return
      savingSurface.value = true
      try {
        const res = await wailsCall('SetGovernanceSurfaces', {})
        if (res?.success === false) {
          notify.error(String(res.error || '恢复失败'))
          return
        }
        surfaces.value = {}
        notify.success('所有操作面已恢复跟随全局档位')
      } catch (e: any) {
        notify.error(`恢复失败：${e?.message || e}`)
      } finally {
        savingSurface.value = false
      }
    }

    const revokePath = async (g: PathGrantRow) => {
      const key = `${g.workspace}|${g.path}`
      if (busyGrant.value) return
      const ok = await confirmDialog(`收回后，AI 再次访问目录「${g.path}」时会重新询问你。`, {
        title: '收回目录访问授权',
        okText: '收回',
        danger: true,
      })
      if (!ok) return
      busyGrant.value = key
      try {
        const res = await wailsCall('RevokePathGrant', g.workspace, g.path)
        if (res?.success === false) notify.error(String(res.error || '收回失败'))
        else notify.success('已收回该目录授权')
        await loadAll()
      } finally {
        busyGrant.value = ''
      }
    }

    const revokeAllPaths = async () => {
      if (busyGrant.value || grants.value.length === 0) return
      const ok = await confirmDialog(`确定收回全部 ${grants.value.length} 条工作区外目录授权？`, {
        title: '全部收回目录授权',
        okText: '全部收回',
        danger: true,
      })
      if (!ok) return
      busyGrant.value = '__all__'
      try {
        const workspaces = Array.from(new Set(grants.value.map(g => g.workspace)))
        for (const ws of workspaces) {
          await wailsCall('RevokeAllPathGrants', ws)
        }
        notify.success('已收回全部工作区外目录授权')
        await loadAll()
      } finally {
        busyGrant.value = ''
      }
    }

    return () => (
      <>
        <SetCard
          title="按操作面精细授权"
          hint="可以只放宽“改工作区文件”（支持按轮回滚），同时对“运行命令”保持严格确认；未自定义的操作面跟随上方全局档位。"
        >
          {{
            aside: () => (
              <div class="mt-surf-aside">
                <span class="mt-surf-badge">
                  <SlidersHorizontal size={12} />
                  {overrideCount.value > 0 ? `已自定义 ${overrideCount.value} 项` : '全部跟随全局'}
                </span>
                {overrideCount.value > 0 && (
                  <button type="button" class="mt-btn" disabled={savingSurface.value} onClick={() => void resetSurfaces()}>
                    恢复全部
                  </button>
                )}
              </div>
            ),
            default: () => (
              <div class="mt-surf-list">
                {SURFACE_ITEMS.map(item => (
                  <SetRow key={item.id} label={item.label} hint={item.hint}>
                    <select
                      class="mt-surf-select"
                      aria-label={`${item.label} 确认方式`}
                      disabled={savingSurface.value}
                      value={surfaces.value[item.id] || ''}
                      onChange={(e: Event) => { void updateSurface(item.id, (e.target as HTMLSelectElement).value) }}
                    >
                      {SURFACE_MODES.map(m => (
                        <option key={m.id || 'global'} value={m.id}>{m.label}</option>
                      ))}
                    </select>
                  </SetRow>
                ))}
              </div>
            ),
          }}
        </SetCard>

        <SetCard
          title="已放行的目录与本会话免问工具"
          hint="工作区外目录授权会持久保存，随时可收回；“本会话不再询问”仅在当前对话有效。"
        >
          {{
            aside: () => (
              grants.value.length > 0 ? (
                <button type="button" class="mt-btn" disabled={Boolean(busyGrant.value)} onClick={() => void revokeAllPaths()}>
                  <Trash2 size={12} />全部收回
                </button>
              ) : null
            ),
            default: () => (
              <>
                {grants.value.length === 0 ? (
                  <div class="mt-set-empty">
                    <strong>暂无工作区外目录授权</strong>
                    <span>当 AI 请求访问工作文件夹之外的路径且你选择允许时，会显示在这里。</span>
                  </div>
                ) : (
                  <ul class="mt-set-list">
                    {grants.value.map(g => {
                      const key = `${g.workspace}|${g.path}`
                      return (
                        <li key={key}>
                          <FolderKey size={13} />
                          <code>{g.path}</code>
                          <button
                            type="button"
                            class="mt-btn"
                            disabled={busyGrant.value === key}
                            onClick={() => void revokePath(g)}
                          >
                            收回
                          </button>
                        </li>
                      )
                    })}
                  </ul>
                )}

                {rememberedTools.value.length > 0 && (
                  <SetNote tone="info">
                    当前会话已记住免问工具：{rememberedTools.value.join('、')}
                  </SetNote>
                )}
              </>
            ),
          }}
        </SetCard>

        <SetCard title="审批摩擦统计" hint="查看近期被打断确认的频率和耗时，帮助微调上方各操作面的松紧档位。">
          {{
            aside: () => (
              <button
                type="button"
                class="mt-btn"
                onClick={() => {
                  showFriction.value = !showFriction.value
                  if (showFriction.value) void loadFriction()
                }}
              >
                <Shield size={12} />
                {showFriction.value ? '收起统计' : '查看统计'}
                {showFriction.value ? <ChevronDown size={13} /> : <ChevronRight size={13} />}
              </button>
            ),
            default: () => (
              showFriction.value ? (
                <div class="mt-surf-friction">
                  <div class="mt-surf-friction-bar">
                    {segmented(
                      [
                        { id: '7' as const, label: '近 7 天' },
                        { id: '30' as const, label: '近 30 天' },
                        { id: '0' as const, label: '全部' },
                      ],
                      frictionDays.value,
                      v => { frictionDays.value = v; void loadFriction() },
                      '统计范围',
                    )}
                    <button type="button" class="mt-btn" disabled={loadingFriction.value} onClick={() => void loadFriction()}>
                      <RefreshCw size={12} class={loadingFriction.value ? 'mt-spin' : ''} />刷新
                    </button>
                  </div>
                  <div class="mt-surf-stats">
                    <span>总打断：<strong>{friction.value.totalPrompts}</strong> 次</span>
                    <span>每会话均值：<strong>{friction.value.promptsPerSession}</strong> 次</span>
                    <span>平均等待：<strong>{friction.value.avgWaitLabel}</strong></span>
                  </div>
                  {friction.value.topTools.length > 0 && (
                    <div class="mt-surf-top">
                      最常触发询问：{friction.value.topTools.map(t => `${t.tool} (${t.count})`).join(' · ')}
                    </div>
                  )}
                </div>
              ) : (
                <div class="mt-set-empty">
                  <strong>点击右上角「查看统计」</strong>
                  <span>如果某类安全操作频繁打断，可以在上方单独将其调整为“有风险再问”或“不再询问”。</span>
                </div>
              )
            ),
          }}
        </SetCard>
      </>
    )
  },
})
