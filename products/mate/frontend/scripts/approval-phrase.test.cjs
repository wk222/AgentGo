const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const { approvalPhrase } = loadTs('src/models/approvalPhrase.ts')
const { visibleMessages } = loadTs('src/models/transcript.ts')

const j = o => JSON.stringify(o)

test('a command is shown as the command, and a delete in it is called out', () => {
  assert.equal(approvalPhrase('execute_bash', j({ command: 'git status' })), '要在你的电脑上运行命令：git status')
  const del = approvalPhrase('execute_bash', j({ command: 'del /q build\\*.tmp' }))
  assert.match(del, /^要在你的电脑上运行命令：del \/q build/)
  assert.match(del, /删除操作/)
  assert.match(approvalPhrase('execute_bash', j({ command: 'rm -rf dist' })), /删除操作/)
  // Words that merely contain "rm" or "del" are not deletes.
  assert.doesNotMatch(approvalPhrase('execute_bash', j({ command: 'git config user.name "model"' })), /删除/)
  assert.doesNotMatch(approvalPhrase('execute_bash', j({ command: 'echo remodel' })), /删除/)
  // A long command is cut, on one line.
  const long = approvalPhrase('execute_bash', j({ command: 'echo ' + 'x'.repeat(300) }))
  assert.ok(long.length < 140 && !long.includes('\n'))
})

test('the environment and script tools say what they would do', () => {
  assert.match(approvalPhrase('manage_python_env', j({ action: 'setup' })), /办公用的 Python 环境/)
  assert.equal(approvalPhrase('manage_python_env', j({ action: 'install', packages: ['openpyxl', 'requests==2.32.0'] })), '要安装 Python 包：openpyxl、requests==2.32.0')
  assert.equal(approvalPhrase('manage_python_env', j({ action: 'run', code: 'print(1)\nprint(2)\n' })), '要运行一段 Python 代码（2 行）')
  assert.equal(approvalPhrase('manage_code_env', j({ action: 'run', language: 'javascript', code: 'console.log(1)' })), '要运行一段 JavaScript 代码（1 行）')
  assert.equal(approvalPhrase('manage_code_env', j({ action: 'status' })), '要查看这台电脑上装了哪些编程语言环境')
  assert.match(approvalPhrase('execute_code', j({ code: 'a = 1\nb = 2' })), /Python 脚本（2 行）.*一次调用多个工具/)
  assert.match(approvalPhrase('shell_start', j({ command: 'npm init' })), /^要启动一个需要来回问答的程序：npm init/)
  assert.match(approvalPhrase('run_elevated', j({ command: 'sfc /scannow' })), /管理员权限.*sfc \/scannow/)
})

test('file, delivery and schedule tools', () => {
  assert.equal(approvalPhrase('create_workspace_file', j({ path: '周报/第3周.md', content: 'x' })), '要新建文件：周报/第3周.md')
  assert.equal(approvalPhrase('replace_workspace_text', j({ path: 'a.md', old_text: 'a', new_text: 'b' })), '要修改文件：a.md')
  assert.equal(approvalPhrase('deliver_file', j({ path: 'out/q3.docx', title: 'Q3 销售报告' })), '要把文件「Q3 销售报告」交给你')
  assert.equal(approvalPhrase('send_file', j({ path: 'out/q3.docx' })), '要把文件「out/q3.docx」发送出去')
  assert.equal(approvalPhrase('schedule_task', j({ action: 'create', title: '周报提醒', spec: '每周一 9:30' })), '要创建定时任务「周报提醒」，时间：每周一 9:30')
  assert.equal(approvalPhrase('schedule_task', j({ action: 'delete', id: 't1' })), '要删除一个定时任务')
  assert.equal(approvalPhrase('create_tool', j({ tool_name: 'fetch_weather', description: '查天气' })), '要新建一个自制工具「fetch_weather」：查天气')
})

test('retiring a skill is described as the reversible move it is', () => {
  assert.equal(approvalPhrase('evolve_skill', j({ action: 'review' })), '要查看哪些自己保存的技能已经很久没用过')
  assert.equal(approvalPhrase('evolve_skill', j({ action: 'retire', skill_name: 'old-report' })), '要把技能「old-report」收起来：只是移到回收文件夹，不删除，随时能取回')
  assert.equal(approvalPhrase('evolve_skill', j({ action: 'restore', skill_name: 'old-report' })), '要把收起来的技能「old-report」取回来')
  assert.equal(approvalPhrase('evolve_skill', j({ action: 'save', skill_name: 'weekly-flow' })), '要保存一个技能：weekly-flow')
  // generate / evaluate / guide / list touch nothing, and a retire without a name says nothing rather than guess.
  assert.equal(approvalPhrase('evolve_skill', j({ action: 'list' })), '')
  assert.equal(approvalPhrase('evolve_skill', j({ action: 'retire' })), '')
})

test('push preferences are shown whole, because they steer every later scheduled run', () => {
  assert.equal(
    approvalPhrase('notify_preferences', j({ action: 'set', quiet_start: '22:00', quiet_end: '07:00', note: '只要周报和出错提醒，天气不用发' })),
    '要记下你的推送偏好：22:00 到 07:00 不要打扰；只要周报和出错提醒，天气不用发。以后的定时任务都会按这条来',
  )
  assert.match(approvalPhrase('notify_preferences', j({ action: 'set', note: '只要出错提醒' })), /^要记下你的推送偏好：只要出错提醒。/)
  assert.equal(approvalPhrase('notify_preferences', j({ action: 'set' })), '要把推送偏好改成“没有特别要求”')
  assert.equal(approvalPhrase('notify_preferences', j({ action: 'get' })), '要查看你设置过的推送偏好')
  assert.equal(approvalPhrase('notify_preferences', j({ action: 'clear' })), '要清除你设置过的推送偏好')
  assert.equal(approvalPhrase('notify_preferences', j({ action: 'zap' })), '')
  // A long note is capped, but a short one is never abbreviated.
  assert.ok(approvalPhrase('notify_preferences', j({ action: 'set', note: '字'.repeat(300) })).includes('…'))
})

test('what it does not understand stays unsaid', () => {
  assert.equal(approvalPhrase('create_docx', j({ title: 'x' })), '')
  assert.equal(approvalPhrase('execute_bash', '{}'), '')
  assert.equal(approvalPhrase('execute_bash', 'not json'), '')
  assert.equal(approvalPhrase('execute_bash', undefined), '')
  assert.equal(approvalPhrase(undefined, j({ command: 'dir' })), '')
  assert.equal(approvalPhrase('session_message', j({ action: 'list' })), '')
})

test('the card shows the sentence in place of the engine\'s raw prompt, answered or not', () => {
  const card = (content, extra = {}) => ({ role: 'assistant', type: 'approval', toolName: 'execute_bash', approval_id: 'a1', arguments: j({ command: 'git status' }), content, ...extra })
  const want = '要在你的电脑上运行命令：git status'
  assert.equal(visibleMessages([card('等待审批: execute_bash')])[0].content, want)
  assert.equal(visibleMessages([card('[CRITICAL RISK] Tool call detected: execute_bash with arguments {"command":"git status"}. Review required.')])[0].content, want)
  assert.equal(visibleMessages([card('等待审批: execute_bash', { resolved: true, status: 'approved' })])[0].content, want)
  assert.equal(visibleMessages([card('等待审批: execute_bash', { resolved: true, status: 'rejected' })])[0].content, '这一步没有执行')
  // A prompt that already says something is left alone; the arguments stay on the card for "改参".
  const wordy = card('这会覆盖现有文件，确认吗？')
  assert.equal(visibleMessages([wordy])[0], wordy)
  assert.equal(visibleMessages([card('等待审批: execute_bash')])[0].arguments, j({ command: 'git status' }))
})
