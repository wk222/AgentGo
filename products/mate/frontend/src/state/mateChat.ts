// The app creates one chat store (useChat()) and shares it with the components below through
// provide/inject, next to the ChatContext the shared transcript reads.
import { inject, provide } from 'vue'
import type { useChat } from '@agentgo/stores/useChat'
import { exportSession } from '@agentgo/stores/sessionExport'
import { confirmDialog, notify } from '@agentgo/shared/ui/notify'
import { useComposer } from './useComposer'
import { useMate } from './useMate'
import { useTaskMeta } from './useTaskMeta'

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

  /** Back to the home screen. No session is created: that happens with the first message. */
  const startNew = () => {
    mate.openPage('main')
    mate.ui.expert = null // a plain new task; the experts page sets its pick after calling this
    const from = chat.sessionId.value
    if (from) {
      composer.park(from)
      chat.leaveCurrent()
      composer.restore('')
    }
    composer.focus()
  }

  const open = async (id: string) => {
    mate.openPage('main')
    mate.ui.expert = null // the pick was for a new task, not for this one
    const from = chat.sessionId.value
    if (id === from) return
    composer.park(from) // '' while on the home screen
    await chat.selectSession(id)
    composer.restore(id)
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

  return { startNew, open, remove, rename, archive, fork, exportTask }
}
