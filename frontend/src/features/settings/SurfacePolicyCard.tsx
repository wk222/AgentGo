import { computed, defineComponent, onMounted, ref } from 'vue'
import { RefreshCw } from 'lucide-vue-next'
import { wailsCall } from '../../shared/wails'
import { notify } from '../../shared/ui/notify'
import type { GovernancePolicyReply } from '../../shared/ipc/types'

// 设置 / 协作方式：按操作面分别设置确认方式。
//
// 一个全局档位必须同时回答"命令要不要问"和"改文件要不要问"，两者常常需要不同
// 的答案：命令错了回滚救不回来，工作区里的文件改错了下一轮就能退。这里让每一
// 个操作面单独选择，未改动的项跟着全局档位走。
//
// 一条硬规则写在界面上：操作面只能调整"要不要问你"，不能让被禁用的工具跑起来。

const SURFACE_LABELS: Record<string, { name: string; hint: string }> = {
  hostShell: { name: '运行命令', hint: '在你电脑上执行程序、脚本、申请管理员权限' },
  fileEdit: { name: '改工作区文件', hint: '工作区内的文件新建、修改、删除（可回退）' },
  computer: { name: '操控电脑', hint: '接管鼠标键盘、看屏幕' },
  mcp: { name: '连接器工具', hint: 'MCP 服务器提供的工具' },
  toolMutation: { name: '创建工具', hint: '让智能体新建工具或工作流节点' },
  delegation: { name: '委派子智能体', hint: '把任务交给子智能体或外部编程助手' },
  other: { name: '其他', hint: '读取、搜索、记忆、文档等不需要确认的操作' },
}

const MODE_LABELS: Record<string, string> = {
  '': '跟随全局',
  strict: '严格',
  balanced: '平衡',
  open: '开放',
}

export default defineComponent({
  name: 'SurfacePolicyCard',
  setup() {
    const loading = ref(false)
    const saving = ref(false)
    const error = ref('')
    const globalMode = ref('balanced')
    const surfaces = ref<Record<string, string>>({})
    const names = ref<string[]>([])
    const examples = ref<Record<string, string[]>>({})
    const expanded = ref(false)

    const load = async () => {
      loading.value = true
      error.value = ''
      try {
        const r = await wailsCall('GetGovernancePolicy')
        if (r?.success === false) throw new Error(String(r.error || '读取策略失败'))
        apply(r)
      } catch (e) {
        error.value = e instanceof Error ? e.message : String(e)
      } finally {
        loading.value = false
      }
    }
    onMounted(load)

    const apply = (r: GovernancePolicyReply | any) => {
      globalMode.value = String(r?.control_mode || 'balanced')
      surfaces.value = { ...(r?.surfaces || {}) }
      names.value = Array.isArray(r?.surface_names) ? r.surface_names : []
      examples.value = (r?.surface_examples as Record<string, string[]>) || {}
    }

    const changed = computed(() =>
      names.value.filter(n => (surfaces.value[n] || '') !== ''))

    const pick = async (surface: string, mode: string) => {
      const next: Record<string, string> = {}
      for (const [k, v] of Object.entries(surfaces.value)) if (v) next[k] = v
      if (mode) next[surface] = mode
      else delete next[surface]

      saving.value = true
      error.value = ''
      try {
        const r = await wailsCall('SetGovernanceSurfaces', next)
        if (r?.success === false) throw new Error(String(r.error || '保存失败'))
        apply(r)
        notify.success(mode
          ? `「${SURFACE_LABELS[surface]?.name || surface}」已设为${MODE_LABELS[mode] || mode}`
          : `「${SURFACE_LABELS[surface]?.name || surface}」已恢复跟随全局`)
      } catch (e) {
        error.value = e instanceof Error ? e.message : String(e)
      } finally {
        saving.value = false
      }
    }

    const resetAll = async () => {
      saving.value = true
      error.value = ''
      try {
        const r = await wailsCall('SetGovernanceSurfaces', {})
        if (r?.success === false) throw new Error(String(r.error || '取消失败'))
        apply(r)
        notify.success('所有操作面已恢复跟随全局档位')
      } catch (e) {
        error.value = e instanceof Error ? e.message : String(e)
      } finally {
        saving.value = false
      }
    }

    return () => (
      <section class="settings-surface">
        <div class="settings-surface-heading">
          <div>
            <h3>按操作面分别设置</h3>
            <p>
              全局档位是「{MODE_LABELS[globalMode.value] || globalMode.value}」，下面每一项默认跟随它。
              只给需要区别对待的操作面单独选一档，例如命令保持严格、改文件放宽。
            </p>
          </div>
          <button class="settings-icon-button" disabled={loading.value} aria-label="重新读取" onClick={load}>
            <RefreshCw size={15} class={loading.value ? 'settings-spin' : ''} />
          </button>
        </div>

        {error.value && <div class="settings-feedback error" role="status">{error.value}</div>}

        {changed.value.length > 0 && (
          <div class="surface-summary">
            <span>{changed.value.length} 项已单独设置</span>
            <button class="settings-secondary" disabled={saving.value} onClick={resetAll}>全部恢复跟随全局</button>
            <button class="settings-secondary" onClick={() => (expanded.value = !expanded.value)}>
              {expanded.value ? '收起' : '看细节'}
            </button>
          </div>
        )}

        <div class="surface-list">
          {names.value.map(name => {
            const info = SURFACE_LABELS[name] || { name, hint: '' }
            const current = surfaces.value[name] || ''
            return (
              <div key={name} class={['surface-row', current && 'overridden']}>
                <div class="surface-row-text">
                  <strong>{info.name}</strong>
                  <small>{info.hint}</small>
                  {expanded.value && (examples.value[name]?.length ?? 0) > 0 && (
                    <small class="surface-row-examples">
                      覆盖：{examples.value[name].map(x => <code key={x}>{x}</code>)}
                    </small>
                  )}
                </div>
                <select
                  class="surface-row-select"
                  aria-label={info.name}
                  value={current}
                  disabled={saving.value || loading.value}
                  onChange={(e: Event) => void pick(name, (e.target as HTMLSelectElement).value)}
                >
                  {['', 'strict', 'balanced', 'open'].map(m => (
                    <option key={m || 'inherit'} value={m}>
                      {m === '' ? `跟随全局（${MODE_LABELS[globalMode.value] || globalMode.value}）` : MODE_LABELS[m]}
                    </option>
                  ))}
                </select>
              </div>
            )
          })}
        </div>

        <p class="surface-note">
          操作面只能调整"要不要先问你"。被禁用的工具不会因为某一项选了「开放」就能运行——禁用是底线。
        </p>
      </section>
    )
  },
})
