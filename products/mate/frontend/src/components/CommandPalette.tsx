// Global Ctrl+K / Slash Unified Command Palette: one search box to summon experts,
// skills, workflows, micro-apps, extension packs, recent tasks, and quick actions.
import { computed, defineComponent, nextTick, onMounted, ref, watch } from 'vue'
import {
  BellRing, Blocks, Brain, CalendarClock, LayoutGrid, MessageSquare, Plug, Puzzle, Search,
  Settings, Sparkles, SquarePen, Wand2, Workflow, X,
} from 'lucide-vue-next'
import { sessionIdOf, sessionTitle, type Session } from '@agentgo/stores/useChat'
import { wailsCall } from '@agentgo/shared/wails'
import { notify } from '@agentgo/shared/ui/notify'
import type { UnifiedCapabilityHubReply } from '@agentgo/shared/ipc/types'
import {
  buildCommandItems, COMMAND_GROUPS, filterCommandItems,
  type CommandGroup, type CommandItem, type NavActionInput,
} from '../models/commandPaletteModel'
import { skillAsk } from '../models/plusModel'
import { featureOn } from '../product'
import { useComposer } from '../state/useComposer'
import { useMate } from '../state/useMate'
import { useMateChat, useTaskActions } from '../state/mateChat'

type LucideIcon = typeof Puzzle

const ICONS: Record<string, LucideIcon> = {
  BellRing,
  Blocks,
  Brain,
  CalendarClock,
  LayoutGrid,
  MessageSquare,
  Plug,
  Puzzle,
  Settings,
  Sparkles,
  SquarePen,
  Wand2,
  Workflow,
}

export default defineComponent({
  name: 'MateCommandPalette',
  setup() {
    const mate = useMate()
    const chat = useMateChat()
    const actions = useTaskActions(chat)
    const composer = useComposer()

    const inputEl = ref<HTMLInputElement>()
    const query = ref(mate.ui.paletteQuery)
    const group = ref<CommandGroup>('all')
    const cursor = ref(0)
    const loading = ref(false)
    const hub = ref<UnifiedCapabilityHubReply | null>(null)

    const loadHub = async () => {
      loading.value = true
      try {
        const res = await wailsCall('GetUnifiedCapabilityHub').catch(() => null)
        if (res && typeof res === 'object') {
          hub.value = res
        }
      } finally {
        loading.value = false
      }
    }

    onMounted(() => {
      void loadHub()
      void nextTick(() => inputEl.value?.focus())
    })

    const navActions = computed<NavActionInput[]>(() => {
      const list: NavActionInput[] = [
        { id: 'new-task', title: '新建任务', subtitle: '开启一段新对话并指定工作方式', icon: 'SquarePen', keywords: 'new task' },
      ]
      if (featureOn('proactive')) list.push({ id: 'page:proactive', title: '打开主动提醒', subtitle: '查看待办发现与世界状态简报', icon: 'BellRing', keywords: 'inbox proactive' })
      if (featureOn('schedule')) list.push({ id: 'page:schedule', title: '打开自动化 / 工作流', subtitle: '定时任务、编排流程与触发器', icon: 'Workflow', keywords: 'automation schedule workflow' })
      if (featureOn('experts')) list.push({ id: 'page:experts', title: '打开专家与技能', subtitle: '浏览领域专家和可复用技能', icon: 'Sparkles', keywords: 'experts skills' })
      if (featureOn('apps')) list.push({ id: 'page:apps', title: '打开微应用', subtitle: '使用交互式小工具与自建应用', icon: 'LayoutGrid', keywords: 'apps' })
      if (featureOn('connectors')) list.push({ id: 'page:connectors', title: '打开连接器', subtitle: 'MCP 服务、聊天软件与外部接口', icon: 'Plug', keywords: 'connectors mcp' })
      if (featureOn('extensions')) list.push({ id: 'page:extensions', title: '打开扩展中心', subtitle: '安装扩展包、破甲配置与内置插件', icon: 'Blocks', keywords: 'extensions pack market' })
      if (featureOn('memory')) list.push({ id: 'page:memory', title: '打开记忆中心', subtitle: '查看沉淀的偏好/项目记忆与矛盾裁决', icon: 'Brain', keywords: 'memory tree contradiction' })
      if (featureOn('settings')) list.push({ id: 'settings', title: '打开设置', subtitle: '模型配置、安全策略、钩子与常规设置', icon: 'Settings', keywords: 'settings model config' })
      return list
    })

    const allItems = computed(() => {
      const sess = chat.sessions.value.map((s: Session) => ({
        id: sessionIdOf(s),
        title: sessionTitle(s),
      }))
      return buildCommandItems(hub.value, sess, navActions.value)
    })

    const results = computed(() => filterCommandItems(allItems.value, query.value, group.value))

    watch(results, list => {
      if (cursor.value >= list.length) cursor.value = 0
    })

    const execute = async (item: CommandItem) => {
      mate.closePalette()

      switch (item.group) {
        case 'expert': {
          const e = item.payload
          actions.startNew()
          mate.ui.expert = {
            id: String(e.id),
            name: String(e.name),
            starters: Array.isArray(e.starters) ? e.starters : [],
          }
          return
        }
        case 'skill': {
          const s = item.payload
          if (mate.ui.page !== 'main') mate.openPage('main')
          composer.fillText(skillAsk(String(s.name), String(s.name)))
          return
        }
        case 'workflow': {
          const wf = item.payload
          mate.openPage('schedule')
          try {
            const res = await wailsCall('RunWorkflow', String(wf.id), '')
            if (res?.success === false) {
              notify.warning(`工作流执行提示：${res.error || '请在自动化页补充输入后运行'}`)
            } else {
              notify.success(`已触发工作流「${wf.name}」`)
            }
          } catch (e: any) {
            notify.info(`已跳转工作流页「${wf.name}」：${e?.message || e}`)
          }
          return
        }
        case 'app': {
          const app = item.payload
          mate.openApp(String(app.name))
          return
        }
        case 'extension': {
          const pk = item.payload
          try {
            const next = !pk.enabled
            const res = await wailsCall('SetExtensionPackEnabled', String(pk.id), next)
            if (res?.success) {
              notify.success(`扩展包「${pk.name}」已${next ? '启用并生效' : '停用'}`)
            } else {
              mate.openPage('extensions')
            }
          } catch {
            mate.openPage('extensions')
          }
          return
        }
        case 'task': {
          void actions.open(String(item.payload))
          return
        }
        case 'action': {
          const p = String(item.payload || '')
          if (p === 'new-task') actions.startNew()
          else if (p === 'settings') mate.openSettings()
          else if (p.startsWith('page:')) mate.openPage(p.slice(5) as any)
          return
        }
      }
    }

    const onKeydown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault()
        mate.closePalette()
        return
      }
      if (e.key === 'ArrowDown') {
        e.preventDefault()
        if (results.value.length > 0) cursor.value = (cursor.value + 1) % results.value.length
        return
      }
      if (e.key === 'ArrowUp') {
        e.preventDefault()
        if (results.value.length > 0) cursor.value = (cursor.value - 1 + results.value.length) % results.value.length
        return
      }
      if (e.key === 'Enter' && !e.isComposing) {
        const picked = results.value[cursor.value]
        if (picked) {
          e.preventDefault()
          void execute(picked)
        }
      }
    }

    return () => (
      <div
        class="mt-modal-backdrop"
        onMousedown={(e: MouseEvent) => { if (e.target === e.currentTarget) mate.closePalette() }}
      >
        <div
          class="mt-modal mt-cmd-modal"
          role="dialog"
          aria-modal="true"
          aria-label="统一能力召唤面板"
          onKeydown={onKeydown}
        >
          <div class="mt-cmd-search">
            <Search size={16} />
            <input
              ref={inputEl}
              value={query.value}
              placeholder="搜索并直达：专家 / 工作流 / 微应用 / 技能 / 扩展包 / 最近任务…"
              aria-label="搜索全部能力"
              onInput={(e: Event) => {
                query.value = (e.target as HTMLInputElement).value
                cursor.value = 0
              }}
            />
            <span class="mt-cmd-kbd">Esc</span>
            <button type="button" class="mt-icon-btn" aria-label="关闭命令面板" onClick={mate.closePalette}>
              <X size={15} />
            </button>
          </div>

          <div class="mt-cmd-groups" role="tablist" aria-label="能力分类">
            {COMMAND_GROUPS.map(g => (
              <button
                key={g.id}
                type="button"
                role="tab"
                aria-selected={group.value === g.id}
                class={['mt-chip', group.value === g.id && 'on']}
                onClick={() => { group.value = g.id; cursor.value = 0 }}
              >
                {g.label}
              </button>
            ))}
          </div>

          <div class="mt-cmd-list" role="listbox">
            {loading.value && results.value.length === 0 ? (
              <div class="mt-cmd-empty">正在聚合智能体全部能力…</div>
            ) : results.value.length === 0 ? (
              <div class="mt-cmd-empty">没有找到匹配「{query.value}」的能力或任务</div>
            ) : (
              results.value.map((item, idx) => {
                const Icon = ICONS[item.icon] || Puzzle
                return (
                  <button
                    key={item.id}
                    type="button"
                    role="option"
                    aria-selected={cursor.value === idx}
                    class={['mt-cmd-row', cursor.value === idx && 'active']}
                    onMouseenter={() => { cursor.value = idx }}
                    onClick={() => void execute(item)}
                  >
                    <span class="mt-cmd-icon" aria-hidden="true"><Icon size={15} /></span>
                    <span class="mt-cmd-main">
                      <strong>{item.title}</strong>
                      <span>{item.subtitle}</span>
                    </span>
                    <span class="mt-cmd-meta">
                      {item.badge && <em class="mt-tag soft">{item.badge}</em>}
                      <span class="mt-cmd-kind">{item.groupLabel}</span>
                    </span>
                  </button>
                )
              })
            )}
          </div>

          <div class="mt-cmd-foot">
            <span>↑↓ 选择 · Enter 直达 · 对话框空行按 <code>/</code> 或全局 <code>Ctrl+K</code> 随时呼出</span>
          </div>
        </div>
      </div>
    )
  },
})
