// Mate's window: sidebar | home or task page or settings | details panel.
//
// The engine side is the shared chat store (useChat) and the ChatContext the shared transcript
// reads, wired the same way AgentGo's own shell does it, minus the IDE parts.
import { computed, defineComponent, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import UiHost from '@agentgo/shared/ui/UiHost'
import SessionExportDialog from '@agentgo/features/chat/SessionExportDialog'
import { notify } from '@agentgo/shared/ui/notify'
import { wailsCall, wailsCallUrgent, waitForWailsEvents } from '@agentgo/shared/wails'
import { provideChatContext } from '@agentgo/features/chat/chatContext'
import { provideArtifactViewer } from '@agentgo/features/chat/artifactActions'
import { parseArtifact } from '@agentgo/features/chat/artifactModel'
import { provideToolNamer } from '@agentgo/features/chat/toolDisplay'
import { provideExploreStrategy } from '@agentgo/features/chat/exploreStrategy'
import { sessionIdOf, useChat } from '@agentgo/stores/useChat'
import { useLlmSettings } from '@agentgo/stores/useLlmSettings'
import { loadGeneratedPages } from '@agentgo/stores/generatedPages'
import { useProactive } from '@agentgo/stores/useProactive'
import { useRunningWork } from '@agentgo/stores/useRunningWork'
import { useSessionMode } from '@agentgo/stores/useSessionMode'
import { useWorkspace } from '@agentgo/stores/useWorkspace'
import { collectArtifacts } from './models/artifactsModel'
import { panelTabsFor } from './models/browserPanel'
import { exploreTitle, isReadOnlyCall } from './models/exploreModel'
import { previewKind } from './models/previewModel'
import { toolLabel } from './models/progressModel'
import { hasConversation } from './models/transcript'
import { MANAGER_ID, TEAM_MODE_ID, canCancelGraph } from './models/teamModel'
import { featureOn, product } from './product'
import { provideChat, useTaskActions } from './state/mateChat'
import { panelTabs, useMate } from './state/useMate'
import { useFileDrop } from './state/useFileDrop'
import { useTeam } from './state/useTeam'
import { usePermission } from './state/usePermission'
import AppsPage from './components/AppsPage'
import CommandPalette from './components/CommandPalette'
import ConnectorsPage from './components/ConnectorsPage'
import ExpertsPage from './components/ExpertsPage'
import ExtensionsPage from './components/ExtensionsPage'
import HomeView from './components/HomeView'
import MemoryPage from './components/MemoryPage'
import ProactivePage from './components/ProactivePage'
import RightPanel from './components/RightPanel'
import SchedulePage from './components/SchedulePage'
import SettingsView from './components/SettingsLazy'
import Sidebar from './components/Sidebar'
import SpotlightView from './components/SpotlightView'
import AmbientToastView from './components/AmbientToastView'
import TaskView from './components/TaskView'
import TeamDialogs from './components/TeamDialogs'
import TeamHome from './components/TeamHome'
import TeamOutputsPage from './components/TeamOutputsPage'
import TeamPanel from './components/TeamPanel'
import TeamTasksPage from './components/TeamTasksPage'
import WindowChrome from './components/WindowChrome'

export default defineComponent({
  name: 'MateApp',
  setup() {
    const viewKind = typeof window !== 'undefined'
      ? new URLSearchParams(window.location.search).get('view') || ''
      : ''
    if (viewKind === 'spotlight') return () => <SpotlightView />
    if (viewKind === 'toast') return () => <AmbientToastView />

    const chat = useChat()
    const mode = useSessionMode()
    const llm = useLlmSettings()
    const ws = useWorkspace()
    const running = useRunningWork()
    const proactive = useProactive()
    const perm = usePermission()
    const mate = useMate()
    const drop = useFileDrop()
    const actions = useTaskActions(chat)
    const team = useTeam()
    const { ui } = mate

    // The team belongs to a project. When the project changes under a team conversation that lives in the old one,
    // the page shows the new project's agent instead of a conversation the next message of which would be refused.
    watch(() => team.state.projectId, (id, old) => {
      if (!old || id === old || ui.workMode !== 'team') return
      const sid = chat.sessionId.value
      const open = chat.sessions.value.find(s => sessionIdOf(s) === sid)
      if (sid && String(open?.project_id || '') === id) return
      void actions.openAgent(team.state.focus)
    })

    provideChat(chat)
    // Tool cards say "读取文件", not "read_file".
    provideToolNamer(toolLabel)
    // A run of reads folds into one line, "读取了 3 份资料"; a step that writes, runs or asks never does.
    provideExploreStrategy({ isExplore: isReadOnlyCall, title: exploreTitle })
    // A delivered file's card in the conversation opens it in the right panel.
    provideArtifactViewer({ canOpen: r => previewKind(r.name) !== 'none', open: r => mate.openPreview(r) })

    // The first file a task delivers while it runs brings the panel out (once per task), on its files, so it is not missed.
    const delivered = computed(() => collectArtifacts(chat.messages.value, parseArtifact).length)
    let seenFor = ''
    let seen = 0
    let broughtOut = ''
    watch(() => [chat.sessionId.value, delivered.value] as const, ([sid, n]) => {
      if (sid !== seenFor) {
        seenFor = sid
        seen = n
        return
      }
      if (n > seen && chat.sending.value && !ui.panelOpen && broughtOut !== sid) {
        broughtOut = sid
        mate.showPanel('artifacts')
      }
      seen = n
    })

    // Every task starts under change protection, so what the agent edits in the working folder can be
    // kept or undone from the panel. Failing to start it does not stop the conversation, only says so.
    const beginReview = async (sessionID: string) => {
      try {
        const review = await wailsCall('BeginWorkspaceReview', sessionID)
        if (review?.success === false || review?.error) {
          notify.warning(`没能开启修改保护，这次仍可对话，但文件修改不能一键撤销：${review?.error || '未知原因'}`)
        }
      } catch (e) {
        notify.warning(`没能开启修改保护，这次仍可对话，但文件修改不能一键撤销：${(e as Error)?.message || e}`)
      }
    }
    // An expert picked on the experts page joins the task the moment it exists, before its first run.
    const bindExpert = async (sessionID: string) => {
      const pick = ui.expert
      if (!pick) return
      ui.expert = null
      // In Work Team the conversation an agent starts is its own from now on, whatever happens to the expert binding below.
      if (pick.agent) await team.bindThread(pick.agent, sessionID)
      try {
        const r = await wailsCall('SetSessionExpert', sessionID, pick.id)
        if (r?.success === false || r?.error) notify.warning(`没能让「${pick.name}」参与这个任务：${r?.error || '未知原因'}。这次按默认方式进行。`)
        else {
          ui.boundExpert = { sessionId: sessionID, name: pick.name }
          // Only the deep mode hands the agent the tool that sends work to the team; the person's own default is left alone.
          const deep = product.modes.find(m => m.id === TEAM_MODE_ID)
          if (pick.id === MANAGER_ID && deep) await mode.change(sessionID, deep.profile, deep.canvas)
        }
      } catch (e) {
        notify.warning(`没能让「${pick.name}」参与这个任务：${(e as Error)?.message || e}。这次按默认方式进行。`)
      }
    }
    const send = (text: string, images?: string[]) => chat.sendMessage(text, images, async sessionID => {
      await beginReview(sessionID)
      await bindExpert(sessionID)
    })

    provideChatContext({
      messages: chat.messages,
      sessionId: chat.sessionId,
      sessions: chat.sessions,
      sessionLoading: chat.sessionLoading,
      sending: chat.sending,
      forking: chat.forking,
      awaitingInteract: chat.awaitingInteract,
      runStatusLine: chat.runStatusLine,
      chatPaneKey: chat.chatPaneKey,
      contextOpen: false,
      formInputs: chat.formInputs,
      modeProfile: mode.profile,
      modeCanvas: mode.canvas,
      modeSaving: mode.saving,
      send,
      stop: chat.stopGeneration,
      toggleContext: () => {},
      reload: chat.reloadCurrentSession,
      newChat: actions.startNew,
      clearChat: chat.clearSession,
      forkChat: actions.fork,
      selectSession: id => { void actions.open(id) },
      deleteSession: id => { void chat.deleteSession(id) },
      approve: (id, note, overrideArgs, remember) => { void chat.handleApprove(id, note, overrideArgs, remember) },
      reject: (id, note) => { void chat.handleReject(id, note) },
      steer: text => chat.steerSession(text),
      submitAUI: (msg, val, idx) => { void chat.submitAUIForm(msg, val, idx) },
      submitAUIAction: (msg, val, idx) => { void chat.submitAUIAction(msg, val, idx) },
      submitQuestion: (msg, answer, idx) => { void chat.submitQuestion(msg, answer, idx) },
      setFormInput: (key, field, val) => {
        chat.formInputs.value[key] = { ...(chat.formInputs.value[key] || {}), [field]: val }
      },
      changeMode: (p, c) => { void mode.change(chat.sessionId.value, p, c) },
    })

    // The open task's mode follows it; with no task open the shown mode is the default for the next one.
    watch(chat.sessionId, id => { void mode.load(id) })

    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented) return
      if (e.altKey && !e.ctrlKey && !e.metaKey && !e.shiftKey && e.code === 'Space' && desktopWindow.value) {
        e.preventDefault()
        void wailsCallUrgent('ToggleSpotlightWindow', 3000).catch(() => {})
        return
      }
      if (!(e.ctrlKey || e.metaKey) || e.altKey || e.shiftKey) return
      const k = e.key.toLowerCase()
      if (k === 'n') { e.preventDefault(); actions.startNew() }
      else if (k === 'b') { e.preventDefault(); mate.toggleSidebar() }
      else if (k === 'j') { e.preventDefault(); toggleRightColumn() }
      else if (k === ',') { e.preventDefault(); mate.openSettings() }
      else if (k === 'k') {
        e.preventDefault()
        if (ui.paletteOpen) mate.closePalette()
        else mate.openPalette('')
      }
    }

    let unsubProactive: (() => void) | null = null
    let unsubNavigate: (() => void) | null = null
    let unsubTeam: (() => void) | null = null
    const desktopWindow = ref(false)
    const maximized = ref(false)
    let winResizeTimer: ReturnType<typeof setTimeout> | undefined
    const refreshWindowState = async () => {
      try {
        const st = await wailsCallUrgent('GetWindowState', 3000)
        desktopWindow.value = Boolean(st?.desktop)
        maximized.value = Boolean(st?.maximized)
      } catch {
        desktopWindow.value = false
        maximized.value = false
      }
    }
    const toggleMaximize = () => {
      void wailsCallUrgent('WindowToggleMaximize', 3000)
        .then(res => {
          if (typeof res?.maximized === 'boolean') maximized.value = res.maximized
        })
        .catch(() => {})
    }
    const onWinResize = () => {
      if (!desktopWindow.value) return
      if (winResizeTimer !== undefined) clearTimeout(winResizeTimer)
      winResizeTimer = setTimeout(() => { void refreshWindowState() }, 120)
    }
    let lastActivityPing = 0
    const pingActivity = () => {
      const now = Date.now()
      if (now - lastActivityPing < 60000) return
      lastActivityPing = now
      void wailsCall('PingDesktopActivity').catch(() => {})
    }

    onMounted(async () => {
      window.addEventListener('keydown', onKey)
      window.addEventListener('resize', onWinResize, { passive: true })
      window.addEventListener('pointerdown', pingActivity, { passive: true })
      window.addEventListener('keydown', pingActivity, { passive: true })
      void refreshWindowState()
      running.start()
      void proactive.refresh()
      if (featureOn('apps')) void loadGeneratedPages()
      pingActivity()

      void waitForWailsEvents().then(ev => {
        if (!ev?.On) return
        const u1 = ev.On('proactive:updated', () => { void proactive.refresh() })
        const u2 = ev.On('ui:navigate', (payload: any) => {
          const target = String(typeof payload === 'string' ? payload : payload?.data || '').trim()
          if (target.startsWith('session:')) {
            void actions.open(target.slice('session:'.length))
          } else if (target === 'inbox' || target === 'proactive') {
            mate.openPage('proactive')
          } else if (target === 'schedule' || target === 'apps' || target === 'experts' || target === 'connectors' || target === 'extensions' || target === 'memory' || target === 'main') {
            mate.openPage(target)
          }
        })
        const u3 = ev.On('team:profile-changed', () => { void team.reloadProfile() })
        if (typeof u1 === 'function') unsubProactive = u1
        if (typeof u2 === 'function') unsubNavigate = u2
        if (typeof u3 === 'function') unsubTeam = u3
      })

      // In parallel; one failing only affects itself.
      const settings = Promise.allSettled([ws.refresh(), llm.load(), perm.load()])
      try {
        await chat.setupWailsEvents()
        await chat.loadSessions()
        await mode.load(chat.sessionId.value)
        await settings
      } finally {
        ui.booted = true
      }
      // Work Team opens on an agent's conversation, never on a list of sessions.
      if (ui.workMode === 'team') void actions.openAgent(team.state.focus)
      // `?demo=done|run|ask` shows a made-up conversation; the import is dropped from production builds.
      if (import.meta.env.DEV) void import('./dev/demo').then(m => m.installDemo(chat))
    })

    // The sidebar rows and the task pages read the team's record from the engine: look again when a turn ends, and
    // every few seconds while a turn or a hand-off is still running.
    watch(() => chat.sending.value, sending => { if (!sending && ui.workMode === 'team') void team.refresh() })
    const teamTimer = setInterval(() => {
      if (ui.workMode === 'team' && (chat.sending.value || team.state.handoffs.some(h => h.status === 'running' || h.status === 'waiting') || team.state.graphs.some(g => canCancelGraph(g.run.status)))) void team.refresh()
    }, 3000)

    onBeforeUnmount(() => {
      clearInterval(teamTimer)
      window.removeEventListener('keydown', onKey)
      window.removeEventListener('resize', onWinResize)
      if (winResizeTimer !== undefined) clearTimeout(winResizeTimer)
      window.removeEventListener('pointerdown', pingActivity)
      window.removeEventListener('keydown', pingActivity)
      unsubProactive?.()
      unsubNavigate?.()
      unsubTeam?.()
      running.stop()
      chat.cleanup()
    })

    // The home screen stands in for an empty conversation.
    const isHome = computed(() => !hasConversation(chat.messages.value, chat.sessionLoading.value))
    // Ctrl+J: fold the right column away or bring it out; from the home screen it opens files if available else browser.
    const toggleRightColumn = () => {
      if (isHome.value && !ui.panelOpen && ui.workMode !== 'team') {
        const homeTabs = panelTabsFor(panelTabs, true)
        const preferred = homeTabs.includes(ui.panelTab) ? ui.panelTab : (homeTabs[0] || 'browser')
        mate.showPanel(preferred)
      } else {
        mate.togglePanel()
      }
    }
    // The right column is on the home screen too, but only with the browser (no task yet, so no files or progress).
    // In Work Team the column is the AGENT MATRIX, on the home screen as well as in a task.
    // The team's own pages keep the column too: a file opened from 产物空间 previews there.
    const teamPage = computed(() => ui.workMode === 'team' && (ui.page === 'teamTasks' || ui.page === 'teamOutputs'))
    const showPanel = computed(() => ui.panelOpen && (ui.page === 'main' || teamPage.value)
      && (ui.workMode === 'team' || panelTabsFor(panelTabs, isHome.value).length > 0))

    // What the middle column shows: a page (scheduled tasks, experts and skills, chat apps) or the task screens.
    const body = () => {
      if (ui.page === 'proactive') return <ProactivePage />
      if (ui.page === 'schedule') return <SchedulePage />
      if (ui.page === 'apps') return <AppsPage />
      if (ui.page === 'experts') return <ExpertsPage />
      if (ui.page === 'connectors') return <ConnectorsPage />
      if (ui.page === 'extensions') return <ExtensionsPage />
      if (ui.page === 'memory') return <MemoryPage />
      if (ui.page === 'teamTasks') return <TeamTasksPage />
      if (ui.page === 'teamOutputs') return <TeamOutputsPage />
      if (isHome.value) {
        if (ui.workMode !== 'team') return <HomeView />
        // On start the agent's own conversation is about to open: until the team is read, show nothing instead of the empty home.
        return ui.booted && team.state.loaded ? <TeamHome /> : <div class="mt-boot-blank" aria-hidden="true" />
      }
      return <TaskView />
    }

    return () => (
      <div class={['mt-root', desktopWindow.value && 'has-chrome', ui.sidebarOpen && 'with-sidebar', showPanel.value && 'with-panel']}>
        {desktopWindow.value && <WindowChrome maximized={maximized.value} onToggleMaximize={toggleMaximize} />}
        <div class="mt-shell">
          <UiHost />
          <SessionExportDialog />
          {ui.sidebarOpen && <Sidebar />}
          {ui.sidebarOpen && <div class="mt-scrim" aria-hidden="true" onClick={() => { ui.sidebarOpen = false }} />}
          <main class="mt-main" data-file-drop-target="chat" {...drop.handlers}>
            {body()}
            {drop.dragging.value && ui.page === 'main' && (
              <div class="mt-drop" aria-hidden="true">
                <div class="mt-drop-card">松开鼠标，把文件交给我</div>
              </div>
            )}
          </main>
          {showPanel.value && (ui.workMode === 'team' ? <TeamPanel /> : <RightPanel browserOnly={isHome.value} />)}
          {ui.workMode === 'team' && <TeamDialogs />}
          {ui.settingsOpen && <SettingsView />}
          {ui.paletteOpen && <CommandPalette />}
        </div>
      </div>
    )
  },
})
