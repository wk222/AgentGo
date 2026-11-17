// Left column: where to go (new task, scheduled tasks, experts and skills), the task list (pinned ones on top, then
// grouped by recency with a short date on each row, put-away ones behind a fold at the end), and settings / theme at
// the foot. Every task has a menu: the "⋯" on its row, or a right-click.
import { computed, defineComponent, nextTick, ref, watch } from 'vue'
import {
  Archive, ArchiveRestore, CalendarClock, ChevronRight, Ellipsis, LoaderCircle, MessagesSquare, Moon, PanelLeftClose, Pencil, Pin, PinOff,
  Plug, Search, Settings, Sparkles, SquarePen, Sun, Trash2,
} from 'lucide-vue-next'
import { sessionIdOf, sessionTitle, type Session } from '@agentgo/stores/useChat'
import { mergeBadges } from '@agentgo/stores/runningWorkModel'
import { useRunningWork } from '@agentgo/stores/useRunningWork'
import { featureOn, product } from '../product'
import { filterSessions, sessionTime, whenLabel } from '../models/sessionGroups'
import { arrangeTasks } from '../models/taskList'
import { hasConversation } from '../models/transcript'
import { useMate } from '../state/useMate'
import { useMateChat, useTaskActions } from '../state/mateChat'
import { useTaskMeta } from '../state/useTaskMeta'
import TaskMenu, { type TaskMenuEntry } from './TaskMenu'

/** The width the task menu is laid out at: a menu opened from a row's button hangs from the button's right edge. */
const MENU_WIDTH = 184

export default defineComponent({
  name: 'MateSidebar',
  setup() {
    const chat = useMateChat()
    const mate = useMate()
    const running = useRunningWork()
    const actions = useTaskActions(chat)
    const taskMeta = useTaskMeta()
    const { ui } = mate

    const badges = computed(() => mergeBadges(chat.runBadges.value, running.badges.value))

    // A task that was created but never got a message is not worth a row, unless it is the open one.
    const tasks = computed(() => chat.sessions.value.filter((s: Session) => {
      if (sessionIdOf(s) === chat.sessionId.value) return true
      return Number(s.message_count ?? s.messageCount ?? 1) > 0
    }))
    const shown = computed(() => filterSessions(tasks.value, ui.search, sessionTitle))
    const arranged = computed(() => arrangeTasks(shown.value, taskMeta.meta, sessionIdOf))

    // The fold of put-away tasks: shut unless opened, and open for as long as the person is searching (a search that
    // skipped them would say "not found" about tasks that exist).
    const foldOpen = ref(false)
    const archivedShown = computed(() => foldOpen.value || ui.search.trim() !== '')
    const empty = computed(() => {
      const a = arranged.value
      return a.pinned.length === 0 && a.groups.length === 0 && a.archived.length === 0
    })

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

    // The task whose menu is open, and where.
    const menu = ref<null | { id: string; x: number; y: number }>(null)
    const openMenuAt = (id: string, x: number, y: number) => { menu.value = { id, x, y } }
    const openMenuFrom = (id: string, e: Event) => {
      e.stopPropagation()
      const box = (e.currentTarget as HTMLElement).getBoundingClientRect()
      openMenuAt(id, box.right - MENU_WIDTH, box.bottom + 4)
    }

    const menuEntries = (id: string): TaskMenuEntry[] => {
      const task = tasks.value.find(s => sessionIdOf(s) === id)
      const title = task ? sessionTitle(task) : '这个任务'
      const del: TaskMenuEntry = { key: 'delete', label: '删除', Icon: Trash2, danger: true, run: () => { void actions.remove(id, title) } }
      if (taskMeta.isArchived(id)) {
        return [{ key: 'restore', label: '取消归档', Icon: ArchiveRestore, run: () => taskMeta.restore(id) }, 'divider', del]
      }
      const pinned = taskMeta.isPinned(id)
      const busy = Boolean(badges.value[id])
      return [
        { key: 'pin', label: pinned ? '取消置顶' : '置顶', Icon: pinned ? PinOff : Pin, run: () => (pinned ? taskMeta.unpin(id) : taskMeta.pin(id)) },
        { key: 'rename', label: '重命名', Icon: Pencil, run: () => mate.startRename(id) },
        { key: 'archive', label: '归档', Icon: Archive, hint: busy ? '任务进行中，暂时不能归档' : '', disabled: busy, run: () => actions.archive(id, title) },
        'divider',
        del,
      ]
    }

    const renderNav = () => {
      const items = [{ id: 'new', label: '新建任务', Icon: SquarePen, active: onHome.value, hint: 'Ctrl N', run: actions.startNew }]
      if (featureOn('schedule')) items.push({ id: 'schedule', label: '定时任务', Icon: CalendarClock, active: ui.page === 'schedule', hint: '', run: () => mate.openPage('schedule') })
      if (featureOn('experts')) items.push({ id: 'experts', label: '专家与技能', Icon: Sparkles, active: ui.page === 'experts', hint: '', run: () => mate.openPage('experts') })
      if (featureOn('channels')) items.push({ id: 'channels', label: '聊天软件', Icon: MessagesSquare, active: ui.page === 'channels', hint: '', run: () => mate.openPage('channels') })
      if (featureOn('connectors')) items.push({ id: 'connectors', label: '连接器', Icon: Plug, active: ui.page === 'connectors', hint: '', run: () => mate.openPage('connectors') })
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
      const away = taskMeta.isArchived(id)
      const pinned = taskMeta.isPinned(id)
      return (
        <div
          key={id}
          class={['mt-task', active && 'active', away && 'away', menu.value?.id === id && 'menu-open']}
          role="button"
          tabindex={0}
          aria-current={active ? 'true' : undefined}
          onClick={() => { if (!renaming) void actions.open(id) }}
          onContextmenu={(e: MouseEvent) => {
            if (renaming) return
            e.preventDefault()
            openMenuAt(id, e.clientX, e.clientY)
          }}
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
              {away ? (
                <button type="button" title="取消归档" aria-label="取消归档" onClick={(e: Event) => { e.stopPropagation(); taskMeta.restore(id) }}>
                  <ArchiveRestore size={14} />
                </button>
              ) : (
                <button
                  type="button"
                  class={pinned && 'on'}
                  title={pinned ? '取消置顶' : '置顶'}
                  aria-label={pinned ? '取消置顶' : '置顶'}
                  aria-pressed={pinned}
                  onClick={(e: Event) => { e.stopPropagation(); if (pinned) taskMeta.unpin(id); else taskMeta.pin(id) }}
                >
                  {pinned ? <PinOff size={14} /> : <Pin size={14} />}
                </button>
              )}
              <button type="button" title="更多" aria-label="更多操作" aria-haspopup="menu" aria-expanded={menu.value?.id === id} onClick={(e: Event) => openMenuFrom(id, e)}>
                <Ellipsis size={15} />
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
          {arranged.value.pinned.length > 0 && (
            <section class="mt-group pinned">
              <h2>置顶</h2>
              {arranged.value.pinned.map(renderTask)}
            </section>
          )}
          {arranged.value.groups.map(g => (
            <section key={g.key} class="mt-group">
              <h2>{g.label}</h2>
              {g.items.map(renderTask)}
            </section>
          ))}
          {arranged.value.archived.length > 0 && (
            <section class="mt-group archived">
              <button type="button" class="mt-fold" aria-expanded={archivedShown.value} onClick={() => { foldOpen.value = !foldOpen.value }}>
                <ChevronRight size={13} />
                <span>已归档</span>
                <em>{arranged.value.archived.length}</em>
              </button>
              {archivedShown.value && arranged.value.archived.map(renderTask)}
            </section>
          )}
          {empty.value && ui.booted && (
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

        {menu.value && (
          <TaskMenu x={menu.value.x} y={menu.value.y} items={menuEntries(menu.value.id)} onClose={() => { menu.value = null }} />
        )}
      </aside>
    )
  },
})
