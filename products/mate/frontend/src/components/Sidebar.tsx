// Left column: where to go (new task, scheduled tasks, experts and skills), the task list grouped by
// recency with a short date on each row, and settings / theme at the foot.
import { computed, defineComponent, nextTick, watch } from 'vue'
import { CalendarClock, LoaderCircle, Moon, PanelLeftClose, Pencil, Search, Settings, Sparkles, SquarePen, Sun, Trash2 } from 'lucide-vue-next'
import { sessionIdOf, sessionTitle, type Session } from '@agentgo/stores/useChat'
import { mergeBadges } from '@agentgo/stores/runningWorkModel'
import { useRunningWork } from '@agentgo/stores/useRunningWork'
import { featureOn, product } from '../product'
import { filterSessions, groupSessions, sessionTime, whenLabel } from '../models/sessionGroups'
import { hasConversation } from '../models/transcript'
import { useMate } from '../state/useMate'
import { useMateChat, useTaskActions } from '../state/mateChat'

export default defineComponent({
  name: 'MateSidebar',
  setup() {
    const chat = useMateChat()
    const mate = useMate()
    const running = useRunningWork()
    const actions = useTaskActions(chat)
    const { ui } = mate

    const badges = computed(() => mergeBadges(chat.runBadges.value, running.badges.value))

    // A task that was created but never got a message is not worth a row, unless it is the open one.
    const tasks = computed(() => chat.sessions.value.filter((s: Session) => {
      if (sessionIdOf(s) === chat.sessionId.value) return true
      return Number(s.message_count ?? s.messageCount ?? 1) > 0
    }))
    const shown = computed(() => filterSessions(tasks.value, ui.search, sessionTitle))
    const groups = computed(() => groupSessions(shown.value))

    // "New task" is the current place whenever the home screen is what the middle column shows.
    const onHome = computed(() => ui.page === 'main' && !hasConversation(chat.messages.value, chat.sessionLoading.value))

    // The title input only exists while renaming: put the cursor in it with the old name selected.
    watch(() => ui.renamingId, id => {
      if (!id) return
      void nextTick(() => {
        const input = document.querySelector<HTMLInputElement>('.mt-task-edit')
        input?.focus()
        input?.select()
      })
    })

    const commitRename = async (id: string, value: string) => {
      if (ui.renamingId !== id) return
      ui.renamingId = ''
      const current = tasks.value.find(s => sessionIdOf(s) === id)
      if (value.trim() && current && value.trim() !== sessionTitle(current)) await actions.rename(id, value)
    }

    const renderNav = () => {
      const items = [{ id: 'new', label: '新建任务', Icon: SquarePen, active: onHome.value, hint: 'Ctrl N', run: actions.startNew }]
      if (featureOn('schedule')) items.push({ id: 'schedule', label: '定时任务', Icon: CalendarClock, active: ui.page === 'schedule', hint: '', run: () => mate.openPage('schedule') })
      if (featureOn('experts')) items.push({ id: 'experts', label: '专家与技能', Icon: Sparkles, active: ui.page === 'experts', hint: '', run: () => mate.openPage('experts') })
      return (
        <nav class="mt-nav" aria-label="导航">
          {items.map(({ id, label, Icon, active, hint, run }) => (
            <button key={id} type="button" class={['mt-nav-item', active && 'active']} aria-current={active ? 'page' : undefined} onClick={run}>
              <Icon size={17} strokeWidth={1.8} />
              <span>{label}</span>
              {hint && <kbd>{hint}</kbd>}
            </button>
          ))}
        </nav>
      )
    }

    const renderTask = (s: Session) => {
      const id = sessionIdOf(s)
      const title = sessionTitle(s)
      const active = id === chat.sessionId.value && ui.page === 'main'
      const badge = badges.value[id]
      const renaming = ui.renamingId === id
      const when = whenLabel(sessionTime(s))
      return (
        <div
          key={id}
          class={['mt-task', active && 'active']}
          role="button"
          tabindex={0}
          aria-current={active ? 'true' : undefined}
          onClick={() => { if (!renaming) void actions.open(id) }}
          onKeydown={(e: KeyboardEvent) => {
            if (renaming || e.target !== e.currentTarget) return
            if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); void actions.open(id) }
          }}
        >
          {renaming ? (
            <input
              class="mt-task-edit"
              value={title}
              maxlength={80}
              aria-label="任务名称"
              onClick={(e: Event) => e.stopPropagation()}
              onKeydown={(e: KeyboardEvent) => {
                if (e.isComposing || e.keyCode === 229) return
                if (e.key === 'Enter') { e.preventDefault(); void commitRename(id, (e.target as HTMLInputElement).value) }
                if (e.key === 'Escape') { e.preventDefault(); ui.renamingId = '' }
              }}
              onBlur={(e: FocusEvent) => { void commitRename(id, (e.target as HTMLInputElement).value) }}
            />
          ) : (
            <span class="mt-task-title" title={title}>{title}</span>
          )}
          {!renaming && badge === 'running' && <LoaderCircle class="mt-task-state mt-spin" size={14} aria-label="进行中" />}
          {!renaming && badge === 'awaiting' && <span class="mt-task-state mt-dot" title="等你确认" />}
          {!renaming && !badge && when && <span class="mt-task-when">{when}</span>}
          {!renaming && (
            <span class="mt-task-actions">
              <button type="button" title="重命名" aria-label="重命名" onClick={(e: Event) => { e.stopPropagation(); ui.renamingId = id }}>
                <Pencil size={13} />
              </button>
              <button type="button" class="danger" title="删除" aria-label="删除" onClick={(e: Event) => { e.stopPropagation(); void actions.remove(id, title) }}>
                <Trash2 size={13} />
              </button>
            </span>
          )}
        </div>
      )
    }

    return () => (
      <aside class="mt-sidebar" aria-label="任务列表">
        <div class="mt-side-head">
          <div class="mt-brand">
            <span class="mt-mark">{product.brand.mark}</span>
            <span class="mt-brand-name">{product.productName}</span>
          </div>
          <button type="button" class="mt-icon-btn" title="收起侧栏 (Ctrl+B)" aria-label="收起侧栏" onClick={mate.toggleSidebar}>
            <PanelLeftClose size={17} />
          </button>
        </div>

        {renderNav()}

        <label class="mt-search">
          <Search size={14} />
          <input
            value={ui.search}
            placeholder="搜索任务"
            aria-label="搜索任务"
            onInput={(e: Event) => { ui.search = (e.target as HTMLInputElement).value }}
          />
        </label>

        <div class="mt-tasks" role="navigation" aria-label="最近的任务">
          {groups.value.map(g => (
            <section key={g.key} class="mt-group">
              <h2>{g.label}</h2>
              {g.items.map(renderTask)}
            </section>
          ))}
          {groups.value.length === 0 && ui.booted && (
            <p class="mt-side-empty">{ui.search.trim() ? '没有找到相关任务' : '还没有任务。发出第一条消息后，它会出现在这里。'}</p>
          )}
        </div>

        <div class="mt-side-foot">
          {featureOn('settings') && (
            <button type="button" class={['mt-foot-btn', ui.settingsOpen && 'active']} onClick={mate.openSettings}>
              <Settings size={16} />
              <span>设置</span>
            </button>
          )}
          <button
            type="button"
            class="mt-icon-btn"
            title={ui.theme === 'dark' ? '切换到浅色' : '切换到深色'}
            aria-label={ui.theme === 'dark' ? '切换到浅色' : '切换到深色'}
            onClick={mate.toggleTheme}
          >
            {ui.theme === 'dark' ? <Sun size={16} /> : <Moon size={16} />}
          </button>
        </div>
      </aside>
    )
  },
})
