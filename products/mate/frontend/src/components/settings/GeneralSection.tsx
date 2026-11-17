// 通用: how the window looks and how a message is sent.
import { defineComponent } from 'vue'
import { sendHint, type SendKey } from '../../models/prefsModel'
import { usePrefs } from '../../state/usePrefs'
import { useMate, type Theme } from '../../state/useMate'
import { SetCard, SetRow, segmented } from './atoms'

const THEMES: Array<{ id: Theme; label: string }> = [{ id: 'light', label: '浅色' }, { id: 'dark', label: '深色' }]
const SEND_KEYS: Array<{ id: SendKey; label: string }> = [{ id: 'enter', label: 'Enter 发送' }, { id: 'ctrl-enter', label: 'Ctrl+Enter 发送' }]

// What each shortcut does is wired in App.tsx; this is only the list for reading.
const SHORTCUTS: Array<[keys: string, what: string]> = [
  ['Ctrl + N', '新建任务'],
  ['Ctrl + K', '搜索任务'],
  ['Ctrl + B', '展开或收起左侧任务栏'],
  ['Ctrl + J', '展开或收起右侧面板'],
  ['Ctrl + ,', '打开设置'],
  ['Esc', '关闭设置、菜单和对话框'],
]

export default defineComponent({
  name: 'MateSettingsGeneral',
  setup() {
    const mate = useMate()
    const { prefs, setSendKey } = usePrefs()

    return () => (
      <>
        <SetCard title="外观">
          <SetRow label="主题" hint="浅色或深色；第一次打开时跟随系统。">
            {segmented(THEMES, mate.ui.theme, mate.setTheme, '主题')}
          </SetRow>
        </SetCard>

        <SetCard title="输入">
          <SetRow label="发送消息的按键" hint={sendHint(prefs.sendKey)}>
            {segmented(SEND_KEYS, prefs.sendKey, setSendKey, '发送消息的按键')}
          </SetRow>
        </SetCard>

        <SetCard title="快捷键">
          <dl class="mt-keys">
            {SHORTCUTS.map(([keys, what]) => (
              <div key={keys}>
                <dt>{keys.split(' + ').map(k => <kbd key={k}>{k}</kbd>)}</dt>
                <dd>{what}</dd>
              </div>
            ))}
          </dl>
        </SetCard>
      </>
    )
  },
})
