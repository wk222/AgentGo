// The input: used big on the home screen and compact on the task page. The card holds the text, the
// attachments, "+" and the send button; how hard to try (mode) sits next to send. The two choices that
// change what the agent may touch, the working folder and how often to ask, sit in a row under the card
// where they are always in view.
import { computed, defineComponent, nextTick, onMounted, ref, watch, type PropType } from 'vue'
import { ArrowUp, ChevronDown, ClipboardList, FileText, Folder, FolderOpen, Gauge, LoaderCircle, Plus, ShieldCheck, Sparkles, Square, X } from 'lucide-vue-next'
import { useChatContext } from '@agentgo/features/chat/chatContext'
import { mentionTag } from '@agentgo/features/chat/droppedFiles'
import { wailsCall } from '@agentgo/shared/wails'
import { notify } from '@agentgo/shared/ui/notify'
import { useWorkspace } from '@agentgo/stores/useWorkspace'
import { useLlmSettings } from '@agentgo/stores/useLlmSettings'
import { pendingPlan } from '../models/planModel'
import { sendHint, sendsMessage } from '../models/prefsModel'
import { visibleMessages } from '../models/transcript'
import { modeForPreset, permissionById, product, type Mode, type Permission } from '../product'
import { usePlanActions } from '../state/planActions'
import { useComposer } from '../state/useComposer'
import { useMate } from '../state/useMate'
import { usePermission } from '../state/usePermission'
import { usePrefs } from '../state/usePrefs'
import { pickWorkspaceFolder, switchWorkspace } from '../state/workspaceActions'
import { MenuDivider, MenuItem, MenuLabel, Popover } from './Popover'
import PlusMenu from './PlusMenu'
import RiskDialog from './RiskDialog'

type MenuName = '' | 'plus' | 'mode' | 'perm' | 'folder'

export default defineComponent({
  name: 'MateComposer',
  props: {
    variant: { type: String as PropType<'home' | 'task'>, default: 'task' },
  },
  setup(props) {
    const ctx = useChatContext()
    const composer = useComposer()
    const planActions = usePlanActions()
    const { draft } = composer
    const mate = useMate()
    const perm = usePermission()
    const { prefs } = usePrefs()
    const ws = useWorkspace()
    const llm = useLlmSettings()

    const textarea = ref<HTMLTextAreaElement>()
    const fileInput = ref<HTMLInputElement>()
    const menu = ref<MenuName>('')
    const toggle = (name: Exclude<MenuName, ''>) => { menu.value = menu.value === name ? '' : name }
    const close = (name: Exclude<MenuName, ''>) => { if (menu.value === name) menu.value = '' }

    const maxHeight = props.variant === 'home' ? 240 : 200
    const resize = () => {
      const el = textarea.value
      if (!el) return
      el.style.height = 'auto'
      el.style.height = `${Math.min(el.scrollHeight, maxHeight)}px`
    }
    watch(() => draft.text, () => { void nextTick(resize) })
    watch(() => draft.focusTick, () => {
      void nextTick(() => {
        textarea.value?.focus()
        const len = draft.text.length
        textarea.value?.setSelectionRange(len, len)
        resize()
      })
    })
    onMounted(() => {
      resize()
      if (props.variant === 'home') textarea.value?.focus()
    })

    const currentMode = computed<Mode | undefined>(() => modeForPreset(ctx.modeProfile, ctx.modeCanvas))

    // A plan the agent has handed over and the person has not answered yet. The card in the conversation has the
    // buttons; what is typed in the box here is the person's answer to the plan: what to change in it. That holds in
    // plan mode only: someone who has left it for another mode is talking about something else.
    const waitingPlan = computed(() =>
      props.variant === 'task' && currentMode.value?.readOnly === true ? pendingPlan(visibleMessages(ctx.messages)) : null)
    const planWaiting = computed(() => waitingPlan.value !== null)

    const hasContent = computed(() => draft.text.trim() !== '' || draft.files.length > 0 || draft.images.length > 0)
    const canSend = computed(() => hasContent.value && draft.busy === 0 && !ctx.sessionLoading)
    // While the agent works an empty box offers Stop; typing turns the button into "send as a nudge".
    const showStop = computed(() => ctx.sending && !hasContent.value)

    const submit = async () => {
      if (!canSend.value) return
      let prompt = draft.text.trim()
      const missing = draft.files.map(f => mentionTag(f.path)).filter(tag => !prompt.includes(tag))
      if (missing.length > 0) prompt = `${missing.join(' ')}\n${prompt || '请结合上述文件完成任务。'}`
      if (prompt === '' && draft.images.length > 0) prompt = '请查看这些图片。'
      const images = [...draft.images]
      composer.clear()
      // The words go to the plan as its answer, so the agent revises that plan instead of starting from a new message.
      const waiting = waitingPlan.value
      if (waiting && !ctx.sending && images.length === 0) {
        void planActions.feedback(waiting.message, waiting.index, prompt)
        return
      }
      if (ctx.sending) {
        await ctx.steer(prompt)
        return
      }
      ctx.send(prompt, images)
    }

    // "/" on an empty box opens the unified Command Palette; send key matches prefs.
    const onKeydown = (e: KeyboardEvent) => {
      if (e.key === '/' && !e.ctrlKey && !e.metaKey && !e.altKey && !e.shiftKey && !e.isComposing && draft.text.trim() === '') {
        e.preventDefault()
        mate.openPalette('')
        return
      }
      if (sendsMessage(e, prefs.sendKey)) {
        e.preventDefault()
        void submit()
      }
    }

    const onInput = (e: Event) => {
      draft.text = (e.target as HTMLTextAreaElement).value
      // An emptied box means a different task: the case's hint no longer applies.
      if (draft.text.trim() === '') draft.need = ''
    }

    const onPaste = (e: ClipboardEvent) => {
      for (const item of Array.from(e.clipboardData?.items || [])) {
        if (item.kind !== 'file') continue
        const file = item.getAsFile()
        if (!file) continue
        e.preventDefault()
        void composer.attachFile(file)
      }
    }

    const onPickFiles = (e: Event) => {
      const input = e.target as HTMLInputElement
      for (const file of Array.from(input.files || [])) void composer.attachFile(file)
      input.value = ''
      composer.focus()
    }

    const chooseFiles = () => { menu.value = ''; fileInput.value?.click() }
    const chooseFolder = async () => {
      menu.value = ''
      if (await pickWorkspaceFolder()) draft.need = draft.need === 'folder' ? '' : draft.need
    }
    const openRecent = async (path: string) => {
      menu.value = ''
      if (await switchWorkspace(path)) draft.need = draft.need === 'folder' ? '' : draft.need
    }
    const pickMode = (m: Mode) => { menu.value = ''; ctx.changeMode(m.profile, m.canvas) }
    // "Don't ask any more" takes a second look (RiskDialog); the other two take effect at once.
    const riskOpen = ref(false)
    const pickPermission = (p: Permission) => {
      menu.value = ''
      if (p.id === 'open' && perm.control.value !== 'open') riskOpen.value = true
      else void perm.change(p.id)
    }
    const allowOpen = () => { riskOpen.value = false; void perm.change('open') }

    // 增强提示词：草稿交给快速模型改写成清晰的任务指示再落回输入框，人过目后再决定发不发。
    // 替换的是输入框不是发送键，所以改写错了也只是一次撤销的距离。
    const enhancing = ref(false)
    const canEnhance = computed(() => draft.text.trim() !== '' && !enhancing.value)
    const enhance = async () => {
      if (!canEnhance.value) return
      enhancing.value = true
      try {
        const res = await wailsCall('EnhancePrompt', draft.text.trim())
        if (res?.success && res.text) {
          draft.text = res.text
          composer.focus()
        } else if (res?.error) {
          notify.warning(res.error)
        } else if (!res?.success) {
          notify.warning('改写失败，再试一次')
        }
      } catch {
        notify.warning('改写失败，再试一次')
      } finally {
        enhancing.value = false
      }
    }

    const needHint = computed(() => {
      if (draft.need === 'file' && draft.files.length === 0) {
        return { text: '这个任务要用到文件：点左下角「+」添加，或直接把文件拖进来。', action: '添加文件', run: chooseFiles }
      }
      if (draft.need === 'folder') {
        return { text: `这个任务会在工作文件夹里进行，当前是「${ws.info.value?.name || '未选择'}」。不对的话先换一个。`, action: '更换文件夹', run: chooseFolder }
      }
      return null
    })

    const recent = computed(() => ws.recent.value.filter(p => p.toLowerCase() !== (ws.info.value?.root || '').toLowerCase()).slice(0, 5))

    return () => {
      const home = props.variant === 'home'
      const mode = currentMode.value
      const p = permissionById(perm.control.value)
      const folderName = ws.info.value?.name || '选择文件夹'
      const noModel = llm.status.value.ok === false
      const hint = needHint.value
      // The row sits under the card: on the home screen its menus open downwards, on the task page (the card is
      // at the bottom of the window) upwards.
      const below = home ? 'bottom' : 'top'
      const placeholder = home
        ? product.home.placeholder
        : ctx.sending ? '任务进行中，补充的话会作为新的指示发给它'
          : planWaiting.value ? '告诉我哪里要改，或点上面的「批准并开始执行」'
            : `继续说你的要求，${sendHint(prefs.sendKey)}`

      return (
        <div class={['mt-composer-wrap', home ? 'home' : 'task', !mate.ui.booted && 'booting']}>
          <div class={['mt-composer', home ? 'home' : 'task']}>
            {hint && (
              <div class="mt-need">
                <span>{hint.text}</span>
                <button type="button" onClick={hint.run}>{hint.action}</button>
              </div>
            )}

            {(draft.files.length > 0 || draft.images.length > 0 || draft.busy > 0) && (
              <div class="mt-attach">
                {draft.files.map(f => (
                  <span key={f.path} class="mt-file" title={f.path}>
                    {f.isDir ? <Folder size={14} /> : <FileText size={14} />}
                    <span class="mt-file-name">{f.name}</span>
                    <button type="button" class="mt-file-x" aria-label={`移除 ${f.name}`} onClick={() => composer.removeFile(f.path)}>
                      <X size={12} />
                    </button>
                  </span>
                ))}
                {draft.images.map(url => (
                  <span key={url} class="mt-thumb">
                    <img src={url} alt="已添加的图片" />
                    <button type="button" class="mt-thumb-x" aria-label="移除图片" onClick={() => composer.removeImage(url)}>
                      <X size={12} />
                    </button>
                  </span>
                ))}
                {draft.busy > 0 && (
                  <span class="mt-file busy">
                    <LoaderCircle class="mt-spin" size={14} />
                    <span>正在添加…</span>
                  </span>
                )}
              </div>
            )}

            <textarea
              ref={textarea}
              class="mt-input"
              rows={home ? 2 : 1}
              value={draft.text}
              placeholder={placeholder}
              aria-label="任务描述"
              onInput={onInput}
              onKeydown={onKeydown}
              onPaste={onPaste}
            />

            <div class="mt-bar">
              <div class="mt-bar-left">
                <Popover open={menu.value === 'plus'} width={290} onClose={() => close('plus')}>
                  {{
                    trigger: () => (
                      <button type="button" class="mt-tool" title="添加" aria-label="添加文件、技能或专家" aria-expanded={menu.value === 'plus'} onClick={() => toggle('plus')}>
                        <Plus size={18} />
                      </button>
                    ),
                    default: () => (
                      <PlusMenu
                        variant={props.variant}
                        folderLocked={ctx.sending}
                        onClose={() => close('plus')}
                        onPickFiles={chooseFiles}
                        onPickFolder={() => { void chooseFolder() }}
                      />
                    ),
                  }}
                </Popover>
              </div>

              <div class="mt-bar-right">
                <button
                  type="button"
                  class="mt-tool"
                  title={draft.text.trim() === '' ? '先写点草稿，再让它改写得更清楚' : '增强提示词：把草稿改写得更清楚，改完还会停在输入框里由你过目'}
                  aria-label="增强提示词"
                  disabled={!canEnhance.value}
                  onClick={() => { void enhance() }}
                >
                  {enhancing.value ? <LoaderCircle class="mt-spin" size={17} /> : <Sparkles size={17} />}
                </button>
                <Popover open={menu.value === 'mode'} width={290} align="end" onClose={() => close('mode')}>
                  {{
                    trigger: () => (
                      <button
                        type="button"
                        class={['mt-pill', mode?.readOnly && 'plan']}
                        title={mode?.readOnly ? '计划模式：只看、只想，不改文件' : '任务模式：决定它想多久、做多细'}
                        aria-expanded={menu.value === 'mode'}
                        onClick={() => toggle('mode')}
                      >
                        {mode?.readOnly ? <ClipboardList size={14} /> : <Gauge size={14} />}
                        <span>{mode?.label ?? '自定义'}</span>
                        <ChevronDown size={13} />
                      </button>
                    ),
                    default: () => (
                      <>
                        <MenuLabel>任务模式</MenuLabel>
                        {product.modes.map(m => (
                          <MenuItem key={m.id} label={m.label} hint={m.hint} selected={mode?.id === m.id} onSelect={() => pickMode(m)} />
                        ))}
                      </>
                    ),
                  }}
                </Popover>
                <button
                  type="button"
                  class={['mt-model', noModel && 'warn']}
                  title={noModel ? '还没有配置模型，点这里去设置' : '当前模型，点击打开设置'}
                  onClick={() => mate.openSettings('model')}
                >
                  {noModel ? '未配置模型' : llm.form.value.model}
                </button>
                <button
                  type="button"
                  class={['mt-send', showStop.value && 'stop']}
                  disabled={!showStop.value && !canSend.value}
                  title={showStop.value ? '停止' : ctx.sending ? '发送（作为补充指示）' : '发送'}
                  aria-label={showStop.value ? '停止' : '发送'}
                  onClick={() => { if (showStop.value) ctx.stop(); else void submit() }}
                >
                  {showStop.value ? <Square size={13} fill="currentColor" /> : <ArrowUp size={18} strokeWidth={2.4} />}
                </button>
              </div>
            </div>

            <input ref={fileInput} type="file" multiple hidden onChange={onPickFiles} />
          </div>

          <div class="mt-options">
            {home && mate.ui.expert && (
              <span class="mt-pill expert" title={mate.ui.workMode === 'team' ? '这个任务交给团队助理，由它分派给成员' : '这个任务会按这位专家的工作方式来做'}>
                <Sparkles size={14} />
                <span class="mt-pill-text">{mate.ui.workMode === 'team' ? '' : '专家：'}{mate.ui.expert.name}</span>
                {mate.ui.workMode !== 'team' && (
                  <button type="button" class="mt-pill-x" title="不用专家" aria-label="不用专家" onClick={() => { mate.ui.expert = null }}>
                    <X size={12} />
                  </button>
                )}
              </span>
            )}

            <Popover open={menu.value === 'folder'} width={300} placement={below} onClose={() => close('folder')}>
              {{
                trigger: () => (
                  <button
                    type="button"
                    class="mt-pill folder"
                    title={ctx.sending ? '任务进行中，暂不能更换文件夹' : (ws.info.value?.root || '选择工作文件夹')}
                    aria-expanded={menu.value === 'folder'}
                    disabled={ctx.sending}
                    onClick={() => toggle('folder')}
                  >
                    <Folder size={14} />
                    <span class="mt-pill-text">{folderName}</span>
                    <ChevronDown size={13} />
                  </button>
                ),
                default: () => (
                  <>
                    <MenuLabel>工作文件夹</MenuLabel>
                    {ws.info.value && <MenuItem label={ws.info.value.name} hint={ws.info.value.root} selected onSelect={() => { menu.value = '' }} />}
                    {recent.value.map(path => (
                      <MenuItem key={path} label={ws.nameOf(path)} hint={path} onSelect={() => { void openRecent(path) }} />
                    ))}
                    <MenuDivider />
                    <MenuItem label="选择其他文件夹…" onSelect={() => { void chooseFolder() }}>
                      {{ icon: () => <FolderOpen size={16} /> }}
                    </MenuItem>
                  </>
                ),
              }}
            </Popover>

            <Popover open={menu.value === 'perm'} width={310} placement={below} onClose={() => close('perm')}>
              {{
                trigger: () => (
                  <button type="button" class={['mt-pill', 'perm', p.id === 'open' && 'risky']} title="操作前要不要先问你" aria-expanded={menu.value === 'perm'} onClick={() => toggle('perm')}>
                    <ShieldCheck size={14} />
                    <span>{p.label}</span>
                    <ChevronDown size={13} />
                  </button>
                ),
                default: () => (
                  <>
                    <MenuLabel>改文件、执行命令前</MenuLabel>
                    {product.permissions.map(item => (
                      <MenuItem key={item.id} label={item.label} hint={item.hint} selected={perm.control.value === item.id} onSelect={() => pickPermission(item)} />
                    ))}
                  </>
                ),
              }}
            </Popover>
          </div>

          <RiskDialog open={riskOpen.value} onConfirm={allowOpen} onCancel={() => { riskOpen.value = false }} />
        </div>
      )
    }
  },
})
