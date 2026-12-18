// The app creates one chat store (useChat()) and shares it with the components below through
// provide/inject, next to the ChatContext the shared transcript reads.
import { inject, provide } from 'vue'
import { sessionIdOf, type useChat } from '@agentgo/stores/useChat'
import { exportSession } from '@agentgo/stores/sessionExport'
import { useProjects } from '@agentgo/stores/useProjects'
import { confirmDialog, notify } from '@agentgo/shared/ui/notify'
import { useComposer } from './useComposer'
import { useMate } from './useMate'
import { useTaskMeta } from './useTaskMeta'
import { useTeam } from './useTeam'

export type Chat = ReturnType<typeof useChat>

const KEY = Symbol('mate.chat')

export function provideChat(chat: Chat): void {
  provide(KEY, chat)
}

export function useMateChat(): Chat {
  const chat = inject<Chat | null>(KEY, null)
  if (!chat) throw new Error('useMateChat 必须在 App 提供 chat 之后使用')
  return chat
}

/** What the sidebar and the task header can do to a task. */
export function useTaskActions(chat: Chat) {
  const mate = useMate()
  const composer = useComposer()
  const taskMeta = useTaskMeta()
  const projects = useProjects()
  const team = useTeam()

  /** The home screen with `expert` picked for the first message. No session is created: that happens with the first message. */
  const goHome = (expert: typeof mate.ui.expert) => {
    mate.openPage('main')
    mate.ui.expert = expert
    const from = chat.sessionId.value
    if (from) {
      composer.park(from)
      chat.leaveCurrent()
      composer.restore('')
    }
    composer.focus()
  }

  /** A plain new task; the experts page sets its pick after calling this. In Work Team there are no tasks to start: it is the open agent's conversation. */
  const startNew = () => {
    if (mate.ui.workMode === 'team') {
      void openAgent(team.state.focus)
      return
    }
    goHome(null)
  }

  const open = async (id: string) => {
    mate.openPage('main')
    mate.ui.expert = null // the pick was for a new task, not for this one
    const from = chat.sessionId.value
    if (id === from) return
    // A task filed under another project is opened only after the workspace
    // moves there: there is one workspace, and running it here would work in the
    // wrong folder. A refused switch (busy, unknown project) leaves the list as
    // it was instead of opening a task whose next turn would be refused.
    const session = chat.sessions.value.find(s => sessionIdOf(s) === id)
    const projectID = String(session?.project_id || '')
    if (projectID && projectID !== projects.activeId.value) {
      if (!(await projects.open(projectID))) {
        notify.error(projects.error.value || '这个任务属于另一个项目，没能切换过去')
        return
      }
    }
    composer.park(from) // '' while on the home screen
    await chat.selectSession(id)
    composer.restore(id)
  }

  /** Work Team: show an agent's conversation. It is always the same one; an agent that has none yet starts it with the first message. */
  const openAgent = async (key: string) => {
    team.focus(key)
    mate.openPage('main')
    if (!team.state.loaded) await team.load()
    if (team.state.focus !== key) return // another agent was chosen while the team loaded
    const thread = team.threadOf(key)
    if (thread) await open(thread.session_id)
    else goHome(team.pickFor(key))
  }

  /** Work Team: start the agent over with an empty context. The old conversation stays in the database. */
  const clearContext = async (key: string) => {
    const name = team.nameOf(key) || '这位智能体'
    const ok = await confirmDialog(`清空「${name}」的上下文？之后的对话不会再带着之前聊过的内容；之前的记录仍保存在本机，不会被删除。`, {
      title: '清空上下文', okText: '清空', danger: true,
    })
    if (!ok || !(await team.clearThread(key))) return
    if (team.state.focus === key) goHome(team.pickFor(key))
  }

  /** Delete a task after asking. True when it was deleted. */
  const remove = async (id: string, title: string): Promise<boolean> => {
    const ok = await confirmDialog(`删除任务「${title}」？它的对话记录会被删除且无法恢复，电脑上的文件不受影响。`, {
      title: '删除任务',
      okText: '删除',
      danger: true,
    })
    if (!ok) return false
    // Leave first when it is the open one: deleting the open session would otherwise create an
    // empty replacement, and an empty task would sit in the list.
    composer.drop(id)
    if (id === chat.sessionId.value) {
      composer.clear()
      chat.leaveCurrent()
      composer.restore('')
    }
    await chat.deleteSession(id)
    taskMeta.forget(id)
    return true
  }

  const rename = async (id: string, title: string): Promise<boolean> => {
    const next = title.trim()
    if (!next) return false
    try {
      await chat.renameSession(id, next)
      return true
    } catch (e) {
      notify.error(`重命名失败：${(e as Error)?.message || e}`)
      return false
    }
  }

  /** Put a task away: out of the list, into the fold at its end. When it is the open one, leave it first. */
  const archive = (id: string, title: string) => {
    taskMeta.archive(id)
    if (id === chat.sessionId.value && mate.ui.page === 'main') startNew()
    notify.success(`已归档「${title}」，在列表底部的「已归档」里可以找回`)
  }

  const fork = () => { void chat.forkSession() }

  /** Save a task's conversation as a file. The result (where it is, a download button) is the export dialog's to show. */
  const exportTask = async (id: string) => {
    try {
      await exportSession(id)
    } catch (e) {
      notify.error(`导出失败：${(e as Error)?.message || e}`)
    }
  }

  return { startNew, open, openAgent, clearContext, remove, rename, archive, fork, exportTask }
}
