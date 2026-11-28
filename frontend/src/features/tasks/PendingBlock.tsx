import { computed, defineComponent, onMounted, ref } from 'vue'
import { wailsCall } from '../../shared/wails'
import { confirmDialog, notify } from '../../shared/ui/notify'
import { useLayout } from '../../stores/useLayout'
import { approvalDisplayText } from '../chat/approvalDisplay'
import { useChatContext } from '../chat/chatContext'
import { normalizePending, pendingHeadline, previewArgs, type PendingItem } from './pendingModel'
import './pending.css'

// 任务 / 等你处理：没人点的审批、没人答的提问。
//
// 换了会话或重开窗口之后，一个停在审批上的对话看上去就是"卡死了"。这里把它们都列出来，
// 能一步处理的（同意 / 拒绝 / 放弃提问）直接处理，需要看上下文的（回答提问）跳到那条对话。
// 只在打开和点"刷新"时读取，不轮询：这类东西不会自己出现，也不会自己消失。
export default defineComponent({
  name: 'PendingBlock',
  setup() {
    const chatCtx = useChatContext()
    const layout = useLayout()
    const items = ref<PendingItem[]>([])
    const loading = ref(false)
    const error = ref('')
    const busyId = ref('')

    const load = async () => {
      loading.value = true
      error.value = ''
      try {
        const [ap, qs] = await Promise.all([
          wailsCall('ListPendingApprovals'),
          wailsCall('ListPendingQuestions'),
        ])
        items.value = normalizePending(ap, qs)
      } catch (e) {
        error.value = e instanceof Error ? e.message : String(e)
      } finally {
        loading.value = false
      }
    }
    onMounted(() => { void load() })

    const headline = computed(() => pendingHeadline(items.value))

    const decide = async (it: PendingItem, approved: boolean) => {
      if (busyId.value) return
      busyId.value = it.id
      try {
        const r = approved
          ? await wailsCall('ResolveApprovalAsync', it.id, true, '', '')
          : await wailsCall('ResolveApproval', it.id, false, '', '')
        if (r?.success === false) throw new Error(String(r.error || '处理失败'))
        await load()
      } catch (e) {
        notify.error((approved ? '同意' : '拒绝') + '失败：' + (e instanceof Error ? e.message : String(e)))
      } finally {
        busyId.value = ''
      }
    }

    const discard = async (it: PendingItem) => {
      if (busyId.value) return
      const ok = await confirmDialog('这个提问会被放弃，对应的那一轮不会继续往下跑。', {
        title: '放弃这个提问',
        okText: '放弃',
        danger: true,
      })
      if (!ok) return
      busyId.value = it.id
      try {
        const done = await wailsCall('DiscardPendingQuestion', it.id)
        if (!done) throw new Error('没有找到这个提问，可能已经被处理')
        await load()
      } catch (e) {
        notify.error('放弃失败：' + (e instanceof Error ? e.message : String(e)))
      } finally {
        busyId.value = ''
      }
    }

    const gotoSession = (sessionId: string) => {
      if (!sessionId) return
      chatCtx.selectSession(sessionId)
      layout.focusAgent()
    }

    return () => (
      <div class="pending-block">
        <div class="pending-head">
          <div class="pending-head-text">
            <span class="pending-title">等你处理</span>
            <span class={['pending-headline', items.value.length > 0 ? 'has' : '']}>{headline.value}</span>
          </div>
          <button class="tm-btn sm" disabled={loading.value} onClick={() => void load()}>
            {loading.value ? '读取中…' : '刷新'}
          </button>
        </div>
        {error.value && <div class="pending-error">读取失败：{error.value}</div>}
        {items.value.map(it => (
          <div key={it.kind + it.id} class={['pending-row', it.kind]}>
            <div class="pending-row-main">
              <span class="pending-kind">{it.kind === 'approval' ? '审批' : '提问'}</span>
              <span class="pending-text">
                {it.kind === 'approval'
                  ? approvalDisplayText(it.text, it.toolName, it.rawArgs)
                  : (it.text || '（没有记录提问内容）')}
              </span>
            </div>
            {it.kind === 'approval' && (it.toolName || it.rawArgs) && (
              <div class="pending-detail">
                {it.toolName && <code>{it.toolName}</code>}
                {it.rawArgs && <span class="pending-args" title={it.rawArgs}>{previewArgs(it.rawArgs)}</span>}
              </div>
            )}
            <div class="pending-actions">
              {it.kind === 'approval' ? (
                <>
                  <button class="tm-btn sm primary" disabled={!!busyId.value} onClick={() => void decide(it, true)}>同意</button>
                  <button class="tm-btn sm danger" disabled={!!busyId.value} onClick={() => void decide(it, false)}>拒绝</button>
                </>
              ) : (
                <>
                  {it.sessionId && (
                    <button class="tm-btn sm primary" onClick={() => gotoSession(it.sessionId)}>去对话回答</button>
                  )}
                  <button class="tm-btn sm danger" disabled={!!busyId.value} onClick={() => void discard(it)}>放弃</button>
                </>
              )}
            </div>
          </div>
        ))}
      </div>
    )
  },
})
