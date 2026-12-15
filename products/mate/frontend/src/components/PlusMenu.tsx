// The input box's "+" menu. Besides adding a file or choosing the working folder it points the next message at what
// is already at hand: a file from this conversation, a skill, an expert. A list replaces the menu in place (a flyout
// would run off the edge of the narrow task page).
import { computed, defineComponent, nextTick, ref, type PropType } from 'vue'
import { ChevronLeft, FileText, Files, FolderOpen, Search, Sparkles, Wand2 } from 'lucide-vue-next'
import { useChatContext } from '@agentgo/features/chat/chatContext'
import { parseArtifact } from '@agentgo/features/chat/artifactModel'
import { filterExperts, filterSkills, type ExpertCard, type SkillCard } from '../models/expertsModel'
import { conversationFiles, folderName, skillAsk, withSkill, type ConversationFile } from '../models/plusModel'
import { useComposer } from '../state/useComposer'
import { useExperts } from '../state/useExperts'
import { useMate } from '../state/useMate'
import { MenuDivider, MenuItem } from './Popover'

type Page = '' | 'files' | 'skills' | 'experts'

const TITLE = { files: '对话中的文件', skills: '技能', experts: '专家' } as const
const SEARCH = { skills: '搜索技能', experts: '搜索专家' } as const

export default defineComponent({
  name: 'MatePlusMenu',
  props: {
    variant: { type: String as PropType<'home' | 'task'>, default: 'task' },
    /** The folder cannot change while a task runs. */
    folderLocked: { type: Boolean, default: false },
  },
  emits: ['close', 'pickFiles', 'pickFolder'],
  setup(props, { emit }) {
    const ctx = useChatContext()
    const composer = useComposer()
    const mate = useMate()
    const data = useExperts()

    const page = ref<Page>('')
    const query = ref('')
    const wrap = ref<HTMLElement>()

    // Only the task page has a conversation to take files from.
    const files = computed(() => (props.variant === 'task' ? conversationFiles(ctx.messages, parseArtifact) : []))
    const skills = computed(() => filterSkills(data.state.skills, query.value))
    const experts = computed(() => filterExperts(data.state.experts, '', query.value))
    const attached = (path: string) => composer.draft.files.some(f => f.path.toLowerCase() === path.toLowerCase())

    const go = (to: Page) => {
      page.value = to
      query.value = ''
      if ((to === 'skills' || to === 'experts') && !data.state.loaded) void data.load()
      void nextTick(() => wrap.value?.querySelector<HTMLInputElement>('.mt-sub-search input')?.focus())
    }
    const done = () => {
      emit('close')
      composer.focus()
    }

    const pickFile = (f: ConversationFile) => { composer.addPath(f.path); done() }
    const pickSkill = (s: SkillCard) => { composer.draft.text = withSkill(composer.draft.text, skillAsk(s.ref, s.name)); done() }
    const pickExpert = (e: ExpertCard | null) => {
      mate.ui.expert = e ? { id: e.id, name: e.name, starters: e.starters } : null
      done()
    }

    // Up and down walk the search box and the rows, wrapping round at the ends.
    const onKeydown = (e: KeyboardEvent) => {
      if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return
      const stops = Array.from(wrap.value?.querySelectorAll<HTMLElement>('.mt-sub-search input, .mt-menu-item:not(:disabled)') ?? [])
      if (stops.length === 0) return
      const at = stops.indexOf(document.activeElement as HTMLElement)
      const next = e.key === 'ArrowDown' ? (at + 1) % stops.length : (at <= 0 ? stops.length : at) - 1
      e.preventDefault()
      stops[next].focus()
    }

    const note = (text: string) => <div class="mt-sub-empty">{text}</div>

    const renderList = (which: Exclude<Page, ''>) => {
      if (which === 'files') {
        return files.value.map(f => (
          <MenuItem
            key={f.path}
            label={f.name}
            hint={`${f.source === 'delivered' ? '交付的' : '你添加的'} · ${folderName(f.path) || '工作文件夹'}`}
            title={f.path}
            selected={attached(f.path)}
            disabled={attached(f.path)}
            onSelect={() => pickFile(f)}
          >
            {{ icon: () => <FileText size={16} /> }}
          </MenuItem>
        ))
      }
      const asked = which === 'skills' ? data.state.skills.length : data.state.experts.length
      if (!data.state.loaded) return note('正在读取…')
      if (data.state.failed && asked === 0) return note('列表暂时读不出来，稍后再试。')
      if (asked === 0) return note(which === 'skills' ? '还没有可用的技能。' : '还没有可用的专家。')
      if (which === 'skills') {
        if (skills.value.length === 0) return note('没有找到相关的技能。')
        return skills.value.map(s => (
          <MenuItem key={s.id} label={s.name} hint={s.description || '没有说明'} onSelect={() => pickSkill(s)}>
            {{ icon: () => <Wand2 size={16} /> }}
          </MenuItem>
        ))
      }
      const rows = experts.value.map(e => (
        <MenuItem key={e.id} label={e.name} hint={e.summary} selected={mate.ui.expert?.id === e.id} onSelect={() => pickExpert(e)}>
          {{ icon: () => <Sparkles size={16} /> }}
        </MenuItem>
      ))
      if (experts.value.length === 0) return note('没有找到相关的专家。')
      return mate.ui.expert
        ? [<MenuItem key="none" label="不用专家" hint="按平常的方式做这个任务" onSelect={() => pickExpert(null)} />, ...rows]
        : rows
    }

    const renderPage = (which: Exclude<Page, ''>) => (
      <>
        <div class="mt-sub-head">
          <button type="button" class="mt-sub-back" aria-label="返回" title="返回" onClick={() => go('')}>
            <ChevronLeft size={16} />
          </button>
          <span class="mt-sub-title">{TITLE[which]}</span>
        </div>
        {which !== 'files' && (
          <label class="mt-sub-search">
            <Search size={14} />
            <input
              value={query.value}
              placeholder={SEARCH[which]}
              aria-label={SEARCH[which]}
              onInput={(e: Event) => { query.value = (e.target as HTMLInputElement).value }}
            />
          </label>
        )}
        <div class="mt-sub-list">{renderList(which)}</div>
      </>
    )

    const renderRoot = () => (
      <>
        <MenuItem label="添加文件或图片" hint="也可以直接拖进窗口" onSelect={() => emit('pickFiles')}>
          {{ icon: () => <FileText size={16} /> }}
        </MenuItem>
        <MenuItem label="选择工作文件夹" hint="任务读写文件的位置" disabled={props.folderLocked} onSelect={() => emit('pickFolder')}>
          {{ icon: () => <FolderOpen size={16} /> }}
        </MenuItem>
        <MenuDivider />
        {props.variant === 'task' && (
          <MenuItem
            label="引用对话中的文件"
            hint={files.value.length > 0 ? `${files.value.length} 个文件，选一个放进输入框` : '当前对话中暂无文件'}
            disabled={files.value.length === 0}
            more={files.value.length > 0}
            onSelect={() => go('files')}
          >
            {{ icon: () => <Files size={16} /> }}
          </MenuItem>
        )}
        <MenuItem label="技能" hint="让这一轮按一份写好的做法来做" more onSelect={() => go('skills')}>
          {{ icon: () => <Wand2 size={16} /> }}
        </MenuItem>
        {props.variant === 'home' && (
          <MenuItem label="专家" hint={mate.ui.expert ? `当前：${mate.ui.expert.name}` : '选一种固定的工作方式'} more onSelect={() => go('experts')}>
            {{ icon: () => <Sparkles size={16} /> }}
          </MenuItem>
        )}
      </>
    )

    return () => (
      <div ref={wrap} onKeydown={onKeydown}>
        {page.value === '' ? renderRoot() : renderPage(page.value)}
      </div>
    )
  },
})
