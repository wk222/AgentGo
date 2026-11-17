// Development only: `?demo=done`, `?demo=run` or `?demo=ask` fills the task page with a made-up conversation,
// so the layout can be looked at (and screenshotted) without a model or a backend. App.tsx imports this
// behind `import.meta.env.DEV`, so it never reaches a production build.
import type { Message, useChat } from '@agentgo/stores/useChat'

type Chat = ReturnType<typeof useChat>

let seq = 0
const key = () => `demo-${++seq}`

const user = (content: string): Message => ({ role: 'user', type: 'text', content, _key: key() })
const reply = (content: string, html: string): Message => ({ role: 'assistant', type: 'text', content, html, _key: key() })
const call = (toolName: string, args: object, status: string, content = ''): Message => ({
  role: 'assistant', type: 'tool_call', toolName, arguments: JSON.stringify(args), status, content, _key: key(),
})
const plan = (...subjects: string[]): Message[] => subjects.map(subject => call('TaskCreate', { subject }, 'success'))
const done = (taskId: string): Message => call('TaskUpdate', { taskId, status: 'completed' }, 'success')
const doing = (taskId: string): Message => call('TaskUpdate', { taskId, status: 'in_progress' }, 'success')

const ASK = '请把「会议记录-11月例会.docx」整理成会议纪要，包含会议结论、待办事项和风险，最后生成 Word 文档。'

const delivered = JSON.stringify({
  id: 'art-1',
  name: '会议纪要-11月例会.docx',
  title: '11 月例会会议纪要',
  path: 'D:\\工作\\会议纪要-11月例会.docx',
  size: 18432,
  version: 1,
  status: 'new',
  url: '/attachments/art-1',
  at: new Date().toISOString(),
})

const scripts: Record<string, () => { messages: Message[]; sending: boolean; awaiting: boolean; status: string }> = {
  done: () => ({
    messages: [
      user(ASK),
      ...plan('读取会议记录', '提炼结论、待办和风险', '生成 Word 并交付'),
      doing('1'),
      call('read_file', { path: '会议记录-11月例会.docx' }, 'success', '（已读取 4,310 字）'),
      done('1'),
      doing('2'),
      done('2'),
      doing('3'),
      call('create_docx', { path: '会议纪要-11月例会.docx' }, 'success', '{"success":true}'),
      call('deliver_file', { path: '会议纪要-11月例会.docx' }, 'success', delivered),
      done('3'),
      reply(
        '纪要已整理好。',
        '<p>纪要已整理好，要点如下：</p><ul><li><strong>结论</strong>：下月起试点新的审批流程。</li><li><strong>待办</strong>：共 5 项，3 项已有负责人和截止时间。</li><li><strong>风险</strong>：试点部门排期紧，需要提前沟通。</li></ul><p>文件在右侧「产物」里，可以直接下载。</p>',
      ),
    ],
    sending: false,
    awaiting: false,
    status: '',
  }),
  run: () => ({
    messages: [
      user(ASK),
      ...plan('读取会议记录', '提炼结论、待办和风险', '生成 Word 并交付'),
      doing('1'),
      call('read_file', { path: '会议记录-11月例会.docx' }, 'success', '（已读取 4,310 字）'),
      done('1'),
      doing('2'),
      call('create_docx', { path: '会议纪要-11月例会.docx' }, 'running'),
    ],
    sending: true,
    awaiting: false,
    status: '正在生成 Word 文档…',
  }),
  ask: () => ({
    messages: [
      user('帮我把桌面上重复的旧版周报清掉。'),
      call('list_dir', { path: 'D:\\工作\\周报' }, 'success', '（12 个文件）'),
      {
        role: 'assistant', type: 'approval', approval_id: 'ap-1', status: 'pending', toolName: 'delete_file',
        arguments: JSON.stringify({ path: 'D:\\工作\\周报\\周报-旧版.docx' }),
        content: '需要您的批准才能继续', _key: key(),
      },
    ],
    sending: true,
    awaiting: true,
    status: '等待你确认…',
  }),
}

/** Applies the script named by `?demo=` (if any) to the shared chat state. */
export function installDemo(chat: Chat): void {
  const name = new URLSearchParams(window.location.search).get('demo') || ''
  const script = scripts[name]
  if (!script) return
  const s = script()
  chat.messages.value = s.messages
  chat.sending.value = s.sending
  chat.awaitingInteract.value = s.awaiting
  chat.runStatusLine.value = s.status
}
