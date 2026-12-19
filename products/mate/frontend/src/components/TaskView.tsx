// The task page: a header with the task's name and state, the conversation (the shared transcript:
// messages, tool cards, approvals, questions), and the composer docked at the bottom.
import { computed, defineComponent, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ArrowDown, BookmarkPlus, CircleAlert, Ellipsis, Eraser, FileDown, GitFork, LoaderCircle, PanelLeft, PanelRight, PanelRightClose, Pencil, Sparkles, Trash2 } from 'lucide-vue-next'
import { wailsCall } from '@agentgo/shared/wails'
import FlowChatTranscript, { extractThinking } from '@agentgo/features/chat/FlowChatTranscript'
import { useChatContext } from '@agentgo/features/chat/chatContext'
import { parseArtifact } from '@agentgo/features/chat/artifactModel'
import { extractSessionPlanTasks } from '@agentgo/features/chat/planTasks'
import { sessionIdOf, sessionTitle, type Message } from '@agentgo/stores/useChat'
import { product } from '../product'
import { collectArtifacts } from '../models/artifactsModel'
import { failureOf, unansweredRow } from '../models/errorModel'
import { browserStepCount } from '../models/browserPanel'
import { buildSteps, pendingInteraction, planLine } from '../models/progressModel'
import { planOf } from '../models/planModel'
import { visibleMessages } from '../models/transcript'
import { createThreadFollow, replyLanded } from '../models/threadFollow'
import { useMateChat, useTaskActions } from '../state/mateChat'
import { panelTabs, useMate } from '../state/useMate'
import { useTeam } from '../state/useTeam'
import Composer from './Composer'
import ErrorCard from './ErrorCard'
import PlanCard from './PlanCard'
import { MenuDivider, MenuItem, Popover } from './Popover'
import ReplyActions from './ReplyActions'

export default defineComponent({
  name: 'MateTask',
  setup() {
    const chat = useMateChat()
    const ctx = useChatContext()
    const mate = useMate()
    const actions = useTaskActions(chat)
    const team = useTeam()

    const thread = ref<HTMLElement>()
    const content = ref<HTMLElement>()
    const follow = ref(true)
    const menuOpen = ref(false)

    // The expert this task works with, shown next to its name. A task just started with one knows it from the
    // binding step; an older task is asked.
    const fetchedExpert = ref('')
    watch(() => ctx.sessionId, async id => {
      fetchedExpert.value = ''
      if (!id) return
      try {
        const r = await wailsCall('GetSessionExpert', id)
        if (id === ctx.sessionId) fetchedExpert.value = r?.expert?.name ? String(r.expert.name) : ''
      } catch { /* no expert is shown */ }
    }, { immediate: true })
    const expertName = computed(() => (mate.ui.boundExpert?.sessionId === ctx.sessionId ? mate.ui.boundExpert.name : fetchedExpert.value))

    const messages = computed(() => {
      const shown = visibleMessages(ctx.messages)
      // A task opened later, or after a reload, whose last word is the person's: say so, and offer to go again.
      const silent = unansweredRow(shown, ctx.sending || ctx.sessionLoading || ctx.awaitingInteract)
      return silent ? [...shown, silent] : shown
    })
    // The agent's plan is a question it is waiting on; it is shown as a card to approve. Any other question keeps the
    // standard card.
    const renderQuestion = (m: Message, index: number) =>
      planOf(m) ? <PlanCard message={m} index={index} messages={messages.value} /> : null
    // A turn that went wrong is a card in plain words (models/errorModel.ts); a finished reply can be copied.
    const renderMessage = (m: Message, index: number) =>
      failureOf(m) ? <ErrorCard message={m} index={index} messages={messages.value} /> : null
    const renderReplyActions = (m: Message) => <ReplyActions text={extractThinking(m.content || '').main} />
    const session = computed(() => ctx.sessions.find(s => sessionIdOf(s) === ctx.sessionId))
    // Work Team has agents, not tasks: the header names the agent whose conversation this is.
    const teamMode = computed(() => mate.ui.workMode === 'team')
    const title = computed(() => {
      if (teamMode.value) return team.nameOf(team.state.focus) || '团队'
      return ctx.sessionId ? sessionTitle(session.value) : '新任务'
    })
    const pending = computed(() => pendingInteraction(messages.value))
    // The plan's checklist lives in the panel; this is its one-line form for the run line below the thread.
    const plan = computed(() => planLine(extractSessionPlanTasks(ctx.messages)))
    const artifactCount = computed(() => collectArtifacts(messages.value, parseArtifact).filter(a => a.status !== 'removed').length)

    const threadFollow = createThreadFollow(() => thread.value, run => requestAnimationFrame(run), v => { follow.value = v })
    const toBottom = (smooth = false) => threadFollow.toBottom(smooth)
    // Wheel up or dragging the scrollbar is the reader choosing to stay where they are.
    const onWheel = (e: WheelEvent) => { if (e.deltaY < 0) threadFollow.holdUp() }
    const onThreadPointerDown = (e: PointerEvent) => { if (e.target === thread.value) threadFollow.holdUp() }

    const jumpTo = (index: number) => {
      thread.value?.querySelector<HTMLElement>(`[data-msg-idx="${index}"]`)?.scrollIntoView({ behavior: 'smooth', block: 'center' })
    }
    const scrollEdge = (edge: 'top' | 'bottom') => {
      thread.value?.scrollTo({ top: edge === 'top' ? 0 : thread.value.scrollHeight, behavior: 'smooth' })
    }

    // Content grows while the agent streams and when a tool card opens: follow it only if the
    // reader is at the bottom, so scrolling up to re-read is never fought.
    let observer: ResizeObserver | null = null
    onMounted(() => {
      if (content.value && typeof ResizeObserver !== 'undefined') {
        observer = new ResizeObserver(() => threadFollow.onGrow())
        observer.observe(content.value)
      }
      toBottom()
    })
    onBeforeUnmount(() => observer?.disconnect())

    // Opening another task, or sending a message, always lands on the newest content.
    watch(() => [ctx.sessionId, ctx.chatPaneKey, ctx.sessionLoading] as const, () => {
      threadFollow.pin()
      void nextTick(() => requestAnimationFrame(() => toBottom()))
    })
    watch(() => ctx.sending, sending => {
      if (!sending) return
      threadFollow.pin()
      void nextTick(() => toBottom())
    })
    // A reply that arrives whole (a hand-off finished in the background, the manager's report after a task
    // graph ends) is not streamed, so nothing here asked for it: bring it into view.
    let lastSeen: { key: string; count: number } | undefined
    watch(() => {
      const last = ctx.messages[ctx.messages.length - 1]
      return { key: String(last?._key ?? ''), count: ctx.messages.length }
    }, next => {
      const landed = replyLanded(lastSeen, next, ctx.sending || ctx.sessionLoading)
      lastSeen = next
      if (landed) void nextTick(() => threadFollow.landed())
    }, { flush: 'post', immediate: true })

    // The first file a task delivers opens the panel on it, once per task.
    let seenId = ctx.sessionId
    let seenCount = artifactCount.value
    watch([() => ctx.sessionId, artifactCount] as const, ([id, n]) => {
      if (id !== seenId) { seenId = id; seenCount = n; return }
      if (seenCount === 0 && n > 0 && panelTabs.includes('artifacts')) mate.showPanel('artifacts')
      seenCount = n
    })

    // The first browser step of a running task opens the panel on "浏览器", so the person sees the page being worked on.
    // Only while the agent is working: reopening an old task that used the browser must not pop the panel open.
    const browserCount = computed(() => browserStepCount(buildSteps(messages.value)))
    let seenBrowser = browserCount.value
    let seenBrowserId = ctx.sessionId
    watch([() => ctx.sessionId, browserCount] as const, ([id, n]) => {
      if (id !== seenBrowserId) { seenBrowserId = id; seenBrowser = n; return }
      if (seenBrowser === 0 && n > 0 && ctx.sending && panelTabs.includes('browser')) mate.showPanel('browser')
      seenBrowser = n
    })

    // "存为技能" asks the agent, in this same task, to turn what was just done into a skill. The agent has the whole
    // run in front of it (every step, page and result), so no recording is needed; the browser-capture skill says
    // how to write it so it can be replayed: controls by name, no passwords, a question before anything is submitted.
    const busy = computed(() => ctx.sending || ctx.sessionLoading || ctx.awaitingInteract)
    const saveAsSkill = () => {
      menuOpen.value = false
      if (busy.value) return
      void ctx.send('把这次任务存成技能：先加载 browser-capture 和 skill-writer 两个技能，按里面的要求整理步骤（不要记密码和个人数据，提交类操作前要先问我），存好后告诉我技能名、存放位置和什么时候会被触发。')
    }

    const renderState = () => {
      if (ctx.awaitingInteract) return <span class="mt-state warn"><CircleAlert size={13} />等你确认</span>
      if (ctx.sending) return <span class="mt-state run"><LoaderCircle class="mt-spin" size={13} />进行中</span>
      return null
    }

    return () => {
      const { ui } = mate
      const p = pending.value
      const status = (ctx.sending || ctx.awaitingInteract) && ctx.runStatusLine ? ctx.runStatusLine : ''
      const step = ctx.sending ? plan.value : ''
      return (
        <section class="mt-task-page">
          <header class="mt-task-head">
            {!ui.sidebarOpen && (
              <button type="button" class="mt-icon-btn" title="展开侧栏 (Ctrl+B)" aria-label="展开侧栏" onClick={mate.toggleSidebar}>
                <PanelLeft size={17} />
              </button>
            )}
            <div class="mt-task-titlebox">
              <h1 class="mt-task-name" title={title.value}>{title.value}</h1>
              {teamMode.value
                ? <span class="mt-state expert" title="每位智能体只有一条对话，它记得你们聊过的所有事"><Sparkles size={13} />跟进你的所有任务</span>
                : expertName.value && <span class="mt-state expert" title="这个任务按这位专家的工作方式来做"><Sparkles size={13} />{expertName.value}</span>}
              {renderState()}
            </div>
            <div class="mt-task-tools">
              <Popover open={menuOpen.value} align="end" placement="bottom" width={190} onClose={() => { menuOpen.value = false }}>
                {{
                  trigger: () => (
                    <button type="button" class="mt-icon-btn" title="更多" aria-label="更多操作" aria-expanded={menuOpen.value} disabled={!ctx.sessionId} onClick={() => { menuOpen.value = !menuOpen.value }}>
                      <Ellipsis size={17} />
                    </button>
                  ),
                  default: () => teamMode.value ? (
                    <>
                      <MenuItem label="清空上下文" hint="从一段空白的对话重新开始，旧记录仍保存在本机" onSelect={() => { menuOpen.value = false; void actions.clearContext(team.state.focus) }}>
                        {{ icon: () => <Eraser size={15} /> }}
                      </MenuItem>
                      <MenuItem label="导出对话" hint="存成一个文件，方便留档或发给同事" disabled={messages.value.length === 0} onSelect={() => { menuOpen.value = false; void actions.exportTask(ctx.sessionId) }}>
                        {{ icon: () => <FileDown size={15} /> }}
                      </MenuItem>
                    </>
                  ) : (
                    <>
                      <MenuItem label="重命名" onSelect={() => { menuOpen.value = false; mate.startRename(ctx.sessionId) }}>
                        {{ icon: () => <Pencil size={15} /> }}
                      </MenuItem>
                      <MenuItem label="分叉成新任务" hint="复制整段对话，各走各的" onSelect={() => { menuOpen.value = false; actions.fork() }}>
                        {{ icon: () => <GitFork size={15} /> }}
                      </MenuItem>
                      <MenuItem label="导出对话" hint="存成一个文件，方便留档或发给同事" disabled={messages.value.length === 0} onSelect={() => { menuOpen.value = false; void actions.exportTask(ctx.sessionId) }}>
                        {{ icon: () => <FileDown size={15} /> }}
                      </MenuItem>
                      <MenuItem label="存为技能" hint="把这次做成功的流程固定下来" disabled={busy.value || messages.value.length === 0} onSelect={saveAsSkill}>
                        {{ icon: () => <BookmarkPlus size={15} /> }}
                      </MenuItem>
                      <MenuDivider />
                      <MenuItem label="删除任务" danger onSelect={() => { menuOpen.value = false; void actions.remove(ctx.sessionId, title.value) }}>
                        {{ icon: () => <Trash2 size={15} /> }}
                      </MenuItem>
                    </>
                  ),
                }}
              </Popover>
              {panelTabs.length > 0 && (
                <button
                  type="button"
                  class={['mt-icon-btn', ui.panelOpen && 'on']}
                  title="随手工作台：文件 / 浏览器 / 终端 / 产物 (Ctrl+J)"
                  aria-label="随手工作台"
                  aria-pressed={ui.panelOpen}
                  onClick={mate.togglePanel}
                >
                  {ui.panelOpen ? <PanelRightClose size={17} /> : <PanelRight size={17} />}
                  {!ui.panelOpen && artifactCount.value > 0 && <span class="mt-badge">{artifactCount.value}</span>}
                </button>
              )}
            </div>
          </header>

          <div class="mt-thread" ref={thread} onScroll={threadFollow.onScroll} onWheel={onWheel} onPointerdown={onThreadPointerDown}>
            <div class="mt-thread-inner" ref={content}>
              {ctx.sessionLoading ? (
                <div class="mt-loading"><LoaderCircle class="mt-spin" size={18} />正在打开任务…</div>
              ) : (
                <FlowChatTranscript
                  messages={messages.value}
                  formInputs={ctx.formInputs}
                  onApprove={ctx.approve}
                  onReject={ctx.reject}
                  onSubmitAUI={ctx.submitAUI}
                  onSubmitAUIAction={ctx.submitAUIAction}
                  onSubmitQuestion={ctx.submitQuestion}
                  onFormInput={ctx.setFormInput}
                  onJumpTurn={jumpTo}
                  onScrollEdge={scrollEdge}
                  renderQuestion={renderQuestion}
                  renderMessage={renderMessage}
                  renderReplyActions={renderReplyActions}
                />
              )}
            </div>
          </div>

          <div class="mt-dock">
            {!follow.value && (
              <button type="button" class="mt-to-bottom" title="回到最新" aria-label="回到最新" onClick={() => { threadFollow.pin(); toBottom(true) }}>
                <ArrowDown size={16} />
              </button>
            )}
            {p ? (
              <div class="mt-pending" role="status">
                <CircleAlert size={15} />
                <span>{p.plan ? '它的计划在等你确认' : p.asking ? '它有一个问题在等你回答' : '有一项操作在等你确认'}</span>
                <button type="button" onClick={() => jumpTo(p.index)}>查看</button>
              </div>
            ) : step || status ? (
              <div class="mt-runline" role="status" aria-live="polite">
                <span class="mt-runline-dot" />
                {step && <span class="mt-runline-step">{step}</span>}
                {step && status && <span class="mt-runline-sep">·</span>}
                {status && <span class="mt-runline-status">{status}</span>}
              </div>
            ) : null}
            <Composer variant="task" />
            <p class="mt-fineprint">{product.home.disclaimer}</p>
          </div>
        </section>
      )
    }
  },
})
