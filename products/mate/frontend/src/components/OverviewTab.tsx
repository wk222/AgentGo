// Right panel, "概览": the settings that decide how this task runs, in one place.
import { computed, defineComponent } from 'vue'
import { useChatContext } from '@agentgo/features/chat/chatContext'
import { sessionIdOf, sessionTitle } from '@agentgo/stores/useChat'
import { useWorkspace } from '@agentgo/stores/useWorkspace'
import { useLlmSettings } from '@agentgo/stores/useLlmSettings'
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

    const session = computed(() => ctx.sessions.find(s => sessionIdOf(s) === ctx.sessionId))
    const status = computed(() => (ctx.awaitingInteract ? '等你确认' : ctx.sending ? '进行中' : '空闲'))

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

          <h3 class="mt-sec">工作文件夹</h3>
          <dl class="mt-kvs">
            {row('当前', ws.info.value?.name || '未选择', ws.info.value?.warning || ws.info.value?.root || '')}
          </dl>
          <div class="mt-overview-actions">
            <button type="button" class="mt-btn" disabled={ctx.sending} title={ctx.sending ? '任务进行中，暂不能更换' : ''} onClick={() => { void pickWorkspaceFolder() }}>更换文件夹</button>
            <button type="button" class="mt-btn" onClick={() => mate.openSettings('model')}>打开设置</button>
          </div>
        </div>
      )
    }
  },
})
