// Left column: where to go (new task, scheduled tasks, experts and skills), the task list (pinned ones on top, then
// grouped by recency with a short date on each row, put-away ones behind a fold at the end), and settings / theme at
// the foot. Every task has a menu: the "⋯" on its row, or a right-click.
import { computed, defineComponent, nextTick, ref, watch } from 'vue'
import {
  Archive, ArchiveRestore, BellRing, Brain, CalendarClock, ChevronDown, ChevronRight, Ellipsis, FileDown, FolderPlus, LayoutGrid, LoaderCircle, Moon, PanelLeftClose, Pencil, Pin, PinOff,
  Plug, Puzzle, Search, Settings, Sparkles, SquarePen, Sun, Trash2, Workflow,
} from 'lucide-vue-next'
import { sessionIdOf, sessionTitle, type Session } from '@agentgo/stores/useChat'
import { generatedApps, pinnedPages } from '@agentgo/stores/generatedPages'
import { useProjects } from '@agentgo/stores/useProjects'
import { mergeBadges } from '@agentgo/stores/runningWorkModel'
import { useProactive } from '@agentgo/stores/useProactive'
import { useRunningWork } from '@agentgo/stores/useRunningWork'
import type { SessionSearchHit } from '@agentgo/shared/ipc/types'
import { notify } from '@agentgo/shared/ui/notify'
import { wailsCall } from '@agentgo/shared/wails'
import { featureOn } from '../product'
import { filterSessions, sessionTime, whenLabel } from '../models/sessionGroups'
import { arrangeTasks } from '../models/taskList'
import { hasConversation } from '../models/transcript'
import { useMate } from '../state/useMate'
import { useMateChat, useTaskActions } from '../state/mateChat'
import { useTaskMeta } from '../state/useTaskMeta'
import { isTeamExpert } from '../models/teamModel'
import { MenuItem, Popover } from './Popover'
import ProactiveControlPopover from './ProactiveControlPopover'
import ProjectSwitcher from './ProjectSwitcher'
import RunningProjects from './RunningProjects'
import TaskMenu, { type TaskMenuEntry } from './TaskMenu'
import TeamRoster from './TeamRoster'
import WorkModeSwitch from './WorkModeSwitch'

/** The width the task menu is laid out at: a menu opened from a row's button hangs from the button's right edge. */
const MENU_WIDTH = 184

export default defineComponent({
  name: 'MateSidebar',
  setup() {
    const chat = useMateChat()
    const mate = useMate()
    const running = useRunningWork()
    const proactive = useProactive()
    const actions = useTaskActions(chat)
    const taskMeta = useTaskMeta()
    const projects = useProjects()
    const groupBy = ref<'time' | 'project'>('time')
    const { ui } = mate

    const badges = computed(() => mergeBadges(chat.runBadges.value, running.badges.value))

    // A task that was created but never got a message is not worth a row, unless it is the open one.
    // The conversations of the team's agents belong to Work Team, which shows agents rather than tasks.
    const tasks = computed(() => chat.sessions.value.filter((s: Session) => {
      if (isTeamExpert(String(s.expert_id || ''))) return false
      if (sessionIdOf(s) === chat.sessionId.value) return true
      return Number(s.message_count ?? s.messageCount ?? 1) > 0
    }))
    const foldOpen = ref(false)
    const moreOpen = ref(false)
    const contentHits = ref<Record<string, SessionSearchHit>>({})
    let searchTimer: ReturnType<typeof setTimeout> | null = null

    watch(() => ui.search, raw => {
      if (searchTimer) {
        clearTimeout(searchTimer)
        searchTimer = null
      }
      const q = raw.trim()
      if (q.length < 2) {
        contentHits.value = {}
        return
      }
      searchTimer = setTimeout(() => {
        void wailsCall('SearchSessions', q, 20).then(res => {
          const map: Record<string, SessionSearchHit> = {}
          if (res?.success && Array.isArray(res.hits)) {
            for (const h of res.hits) {
              if (h?.session_id) map[h.session_id] = h
            }
          }
          contentHits.value = map
        }).catch(() => {
          contentHits.value = {}
        })
      }, 250)
    })

    const shown = computed(() => {
      const titleFiltered = filterSessions(tasks.value, ui.search, sessionTitle)
      const q = ui.search.trim()
      if (q.length < 2 || Object.keys(contentHits.value).length === 0) return titleFiltered
      const seen = new Set(titleFiltered.map(s => sessionIdOf(s)))
      const merged = [...titleFiltered]
      for (const s of tasks.value) {
        const id = sessionIdOf(s)
        if (!seen.has(id) && contentHits.value[id]) {
          merged.push(s)
        }
      }
      return merged
    })
    const arranged = computed(() => arrangeTasks(shown.value, taskMeta.meta, sessionIdOf, Date.now(), {
      groupBy: groupBy.value,
      projectOf: (s: Session) => {
        const id = String(s.project_id || '')
        return id ? { key: id, label: String(s.project_name || s.project_root || id) } : null
      },
    }))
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

    const assignToProject = async (id: string) => {
      const active = projects.activeId.value
      if (!active) {
        notify.info('现在没有打开的项目')
        return
      }
      try {
        const r = await wailsCall('AssignSessionProject', id, active)
        if (r?.success === false || r?.error) throw new Error(String(r.error || '归类失败'))
        await chat.loadSessions()
        notify.success('已归入当前项目')
      } catch (e) {
        notify.error((e as Error)?.message || '归类失败')
      }
    }

    const menuEntries = (id: string): TaskMenuEntry[] => {
      const task = tasks.value.find(s => sessionIdOf(s) === id)
      const title = task ? sessionTitle(task) : '这个任务'
      const del: TaskMenuEntry = { key: 'delete', label: '删除', Icon: Trash2, danger: true, run: () => { void actions.remove(id, title) } }
      const exportIt: TaskMenuEntry = { key: 'export', label: '导出对话', Icon: FileDown, run: () => { void actions.exportTask(id) } }
      // Only a conversation with no project can be filed under one; the rest keep theirs.
      const assign: TaskMenuEntry[] = String(task?.project_id || '')
        ? []
        : [{
          key: 'assign',
          label: '归入当前项目',
          Icon: FolderPlus,
          hint: projects.activeId.value ? '' : '现在没有打开的项目',
          disabled: !projects.activeId.value,
          run: () => { void assignToProject(id) },
        }]
      if (taskMeta.isArchived(id)) {
        return [{ key: 'restore', label: '取消归档', Icon: ArchiveRestore, run: () => taskMeta.restore(id) }, ...assign, exportIt, 'divider', del]
      }
      const pinned = taskMeta.isPinned(id)
      const busy = Boolean(badges.value[id])
      return [
        { key: 'pin', label: pinned ? '取消置顶' : '置顶', Icon: pinned ? PinOff : Pin, run: () => (pinned ? taskMeta.unpin(id) : taskMeta.pin(id)) },
        { key: 'rename', label: '重命名', Icon: Pencil, run: () => mate.startRename(id) },
        { key: 'archive', label: '归档', Icon: Archive, hint: busy ? '任务进行中，暂时不能归档' : '', disabled: busy, run: () => actions.archive(id, title) },
        ...assign,
        exportIt,
        'divider',
        del,
      ]
    }

    const renderNav = () => {
      const items: Array<{ id: string; label: string; Icon: any; active: boolean; hint: string; badge?: number; run: () => void }> = [
        { id: 'new', label: '新建任务', Icon: SquarePen, active: onHome.value, hint: 'Ctrl N', run: actions.startNew },
      ]
      if (featureOn('proactive')) items.push({ id: 'proactive', label: '主动提醒', Icon: BellRing, active: ui.page === 'proactive', hint: '', badge: proactive.unread.value, run: () => mate.openPage('proactive') })
      if (featureOn('schedule')) {
        items.push({
          id: 'schedule',
          label: featureOn('workflows') ? '自动化' : '定时任务',
          Icon: featureOn('workflows') ? Workflow : CalendarClock,
          active: ui.page === 'schedule',
          hint: '',
          run: () => mate.openPage('schedule'),
        })
      }
      if (featureOn('experts')) items.push({ id: 'experts', label: '专家与技能', Icon: Sparkles, active: ui.page === 'experts', hint: '', run: () => mate.openPage('experts') })

      const hasMoreApps = featureOn('apps')
      const hasMoreConn = featureOn('connectors') || featureOn('channels')
      const hasMoreExt = featureOn('extensions')
      const hasMoreMem = featureOn('memory')
      const showMore = hasMoreApps || hasMoreConn || hasMoreExt || hasMoreMem
      const moreActive = ui.page === 'apps' || ui.page === 'connectors' || ui.page === 'extensions' || ui.page === 'memory'
      const moreSubLabel = ui.page === 'apps' ? '微应用' : ui.page === 'connectors' ? '连接器' : ui.page === 'extensions' ? '扩展' : ui.page === 'memory' ? '记忆中心' : ''

      const pinnedAppRows = featureOn('apps')
        ? pinnedPages.value
            .map(name => generatedApps.value.find(a => a.name === name))
            .filter((a): a is Record<string, any> => Boolean(a))
        : []
      return (
        <nav class="mt-nav" aria-label="导航">
          {items.map(({ id, label, Icon, active, hint, badge, run }) => (
            <button key={id} type="button" class={['mt-nav-item', active && 'active']} aria-current={active ? 'page' : undefined} onClick={run}>
              <Icon size={17} strokeWidth={1.8} />
              <span>{label}</span>
              {badge && badge > 0 ? <em class="mt-nav-badge">{badge > 99 ? '99+' : badge}</em> : hint && <kbd>{hint}</kbd>}
            </button>
          ))}
          {showMore && (
            <Popover
              open={moreOpen.value}
              placement="bottom"
              align="start"
              width={228}
              onClose={() => { moreOpen.value = false }}
            >
              {{
                trigger: () => (
                  <button
                    type="button"
                    class={['mt-nav-item more-trigger', (moreActive || moreOpen.value) && 'active']}
                    aria-haspopup="menu"
                    aria-expanded={moreOpen.value}
                    onClick={() => { moreOpen.value = !moreOpen.value }}
                  >
                    <Ellipsis size={17} strokeWidth={1.8} />
                    <span>更多{moreSubLabel ? ` · ${moreSubLabel}` : ''}</span>
                    <ChevronDown class="mt-more-chevron" size={14} />
                  </button>
                ),
                default: () => (
                  <>
                    {hasMoreApps && (
                      <MenuItem
                        label="微应用"
                        hint="可视化小工具与对话应用"
                        selected={ui.page === 'apps' && !ui.activeApp}
                        onSelect={() => { moreOpen.value = false; ui.activeApp = ''; mate.openPage('apps') }}
                      >
                        {{ icon: () => <LayoutGrid size={15} /> }}
                      </MenuItem>
                    )}
                    {hasMoreConn && (
                      <MenuItem
                        label="连接器"
                        hint="MCP 应用、聊天软件与自建程序"
                        selected={ui.page === 'connectors'}
                        onSelect={() => { moreOpen.value = false; mate.openPage('connectors') }}
                      >
                        {{ icon: () => <Plug size={15} /> }}
                      </MenuItem>
                    )}
                    {hasMoreExt && (
                      <MenuItem
                        label="扩展"
                        hint="扩展包、市场安装、破甲与运行观测"
                        selected={ui.page === 'extensions'}
                        onSelect={() => { moreOpen.value = false; mate.openPage('extensions') }}
                      >
                        {{ icon: () => <Puzzle size={15} /> }}
                      </MenuItem>
                    )}
                    {hasMoreMem && (
                      <MenuItem
                        label="记忆中心"
                        hint="长期偏好、项目记忆与矛盾纠错"
                        selected={ui.page === 'memory'}
                        onSelect={() => { moreOpen.value = false; mate.openPage('memory') }}
                      >
                        {{ icon: () => <Brain size={15} /> }}
                      </MenuItem>
                    )}
                  </>
                ),
              }}
            </Popover>
          )}
          {pinnedAppRows.map(app => {
            const label = String(app.display_name || app.displayName || app.name || '')
            const on = ui.page === 'apps' && ui.activeApp === app.name
            return (
              <button
                key={`pin:${app.name}`}
                type="button"
                class={['mt-nav-pin', on && 'active']}
                title={`打开微应用：${label}`}
                aria-current={on ? 'page' : undefined}
                onClick={() => mate.openApp(String(app.name))}
              >
                <span class="mt-nav-pin-dot" aria-hidden="true" />
                <span>{label}</span>
              </button>
            )
          })}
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
            <div class="mt-task-main">
              <span class="mt-task-title" title={title}>{title}</span>
              {contentHits.value[id]?.snippet && (
                <span class="mt-task-snippet" title={contentHits.value[id].snippet}>{contentHits.value[id].snippet}</span>
              )}
            </div>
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
          <WorkModeSwitch />
          <button type="button" class="mt-icon-btn" title="收起侧栏 (Ctrl+B)" aria-label="收起侧栏" onClick={mate.toggleSidebar}>
            <PanelLeftClose size={17} />
          </button>
        </div>

        {ui.workMode === 'team' ? <TeamRoster /> : renderNav()}

        <ProjectSwitcher />
        <RunningProjects />

        {ui.workMode !== 'team' && (
          <>
            <label class="mt-search">
              <Search size={14} />
              <input
                value={ui.search}
                placeholder="搜索任务"
                aria-label="搜索任务"
                onInput={(e: Event) => { ui.search = (e.target as HTMLInputElement).value }}
              />
              <button
                type="button"
                class="mt-kbd-btn"
                title="打开全局能力召唤面板 (Ctrl+K)"
                aria-label="打开全局能力召唤面板"
                onClick={(e: Event) => { e.preventDefault(); e.stopPropagation(); mate.openPalette('') }}
              >
                Ctrl K
              </button>
            </label>

            <div class="mt-tasks-mode" role="group" aria-label="任务分组方式">
              <button type="button" class={['mt-mode-btn', groupBy.value === 'time' && 'on']} onClick={() => { groupBy.value = 'time' }}>按时间</button>
              <button type="button" class={['mt-mode-btn', groupBy.value === 'project' && 'on']} onClick={() => { groupBy.value = 'project' }}>按项目</button>
            </div>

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
                <p class="mt-side-empty">
                  {ui.search.trim() ? '没有找到相关任务' : '还没有任务。发出第一条消息后，它会出现在这里。'}
                </p>
              )}
            </div>
          </>
        )}

        {featureOn('proactive') && <ProactiveControlPopover />}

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
