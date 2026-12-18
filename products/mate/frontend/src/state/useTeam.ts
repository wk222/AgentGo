// Work Team's state: the roster (sub-agents), the management agent's style, and the expert file the
// management agent runs from. A module singleton like useMate; the choices are kept in localStorage,
// the sub-agents live in the engine.
import { computed, reactive, watch } from 'vue'
import { wailsCall } from '@agentgo/shared/wails'
import { toPayload, type SubagentDef } from '@agentgo/features/extensions/subagentsModel'
import {
  DEFAULT_MEMBERS, DEFAULT_STYLE_ID, MANAGER_ID, MANAGER_NAME, allStyles, emptyMemberDraft, emptyStyleDraft, managerMarkdown, memberBlurb,
  normalizeSaved, styleFromDraft, styleOf, validateMember, validateStyle,
  type MemberDraft, type StyleDraft, type TeamSaved, type TeamStyle,
} from '../models/teamModel'

const KEY = 'mate-team.v1'

/** What the home screen offers under the input in team mode. */
export const MANAGER_STARTERS = [
  '我想做一件事：先帮我对齐目标和验收标准，再分工给团队',
  '让团队审一审当前工作文件夹里最近的改动，列出问题',
  '给我一份方案：架构师出设计，审查员挑毛病，你来汇总',
]

function readSaved(): TeamSaved {
  try {
    return normalizeSaved(JSON.parse(localStorage.getItem(KEY) || '{}'))
  } catch {
    return normalizeSaved(null)
  }
}

const state = reactive({
  saved: readSaved(),
  subagents: [] as SubagentDef[],
  loaded: false,
  /** Who the right panel is about: 'manager' or a member's sub-agent id. Not saved. */
  focus: 'manager',
  /** A failed step the page can say (the manager file could not be written, the engine refused a member). */
  problem: '',
})

watch(() => state.saved, saved => {
  try { localStorage.setItem(KEY, JSON.stringify(saved)) } catch { /* a preference may be lost */ }
}, { deep: true })

const members = computed(() => state.saved.memberIds
  .map(id => state.subagents.find(s => s.id === id))
  .filter((s): s is SubagentDef => Boolean(s)))
const style = computed(() => styleOf(state.saved))
const styles = computed(() => allStyles(state.saved))
const focused = computed(() => (state.focus === 'manager' ? null : members.value.find(m => m.id === state.focus) ?? null))

const failure = (r: any, fallback: string): string => {
  if (r?.success === false || r?.error) return String(r.error || fallback)
  return ''
}

// Writes go one after another, and one that would write what is already there is skipped.
let queue: Promise<unknown> = Promise.resolve()
let lastText = ''
function syncManager(): Promise<string> {
  const run = async (): Promise<string> => {
    const text = managerMarkdown(style.value, members.value.map(m => ({ name: m.name, role: memberBlurb(m.role, m.system_prompt) })))
    if (text === lastText) return ''
    try {
      const err = failure(await wailsCall('SaveTeamManager', text), '没能保存团队助理')
      if (!err) lastText = text
      state.problem = err
      return err
    } catch (e) {
      state.problem = (e as Error)?.message || '没能保存团队助理'
      return state.problem
    }
  }
  const next = queue.then(run, run)
  queue = next
  return next
}

async function refreshSubagents() {
  const list = await wailsCall('ListSubagents', 200)
  state.subagents = Array.isArray(list) ? list.filter(s => s && s.id) : []
}

/** Creates the three default members once (reusing a sub-agent that already has the name). */
async function seedDefaults() {
  const ids: string[] = []
  for (const t of DEFAULT_MEMBERS) {
    const have = state.subagents.find(s => s.name.trim() === t.name)
    if (have) {
      ids.push(have.id)
      continue
    }
    const res = await wailsCall('UpsertSubagent', toPayload({ id: '', name: t.name, role: t.role, system_prompt: t.prompt, model_hint: '', enabled: true }))
    const id = res?.subagent?.id
    if (id) ids.push(String(id))
    else state.problem = failure(res, `没能创建成员「${t.name}」`)
  }
  state.saved.memberIds = ids
  state.saved.seeded = true
  await refreshSubagents()
}

let loading: Promise<void> | null = null
/** Reads the roster from the engine, makes the default members the first time, and writes the manager file. */
function load(): Promise<void> {
  loading ??= (async () => {
    try {
      await refreshSubagents()
      if (!state.saved.seeded) await seedDefaults()
      const alive = new Set(state.subagents.map(s => s.id))
      const kept = state.saved.memberIds.filter(id => alive.has(id))
      if (kept.length !== state.saved.memberIds.length) state.saved.memberIds = kept
      await syncManager()
    } catch (e) {
      state.problem = (e as Error)?.message || '没能读取团队成员'
    } finally {
      state.loaded = true
      loading = null
    }
  })()
  return loading
}

async function setStyle(id: string) {
  if (!styles.value.some(s => s.id === id) || state.saved.styleId === id) return
  state.saved.styleId = id
  await syncManager()
}

/** Adds or edits a custom style. Returns the form's error line, '' when it was saved. */
async function saveStyle(draft: StyleDraft): Promise<string> {
  const bad = validateStyle(draft, state.saved)
  if (bad) return bad
  const next = styleFromDraft(draft)
  const i = state.saved.custom.findIndex(s => s.id === next.id)
  if (i >= 0) state.saved.custom.splice(i, 1, next)
  else state.saved.custom.push(next)
  state.saved.styleId = next.id
  return syncManager()
}

async function removeStyle(id: string) {
  const i = state.saved.custom.findIndex(s => s.id === id)
  if (i < 0) return
  state.saved.custom.splice(i, 1)
  if (state.saved.styleId === id) state.saved.styleId = DEFAULT_STYLE_ID
  await syncManager()
}

/** Adds a member (a new sub-agent) or edits one. Returns the form's error line, '' when it was saved. */
async function saveMember(draft: MemberDraft): Promise<string> {
  const bad = validateMember(draft, state.subagents)
  if (bad) return bad
  const original = state.subagents.find(s => s.id === draft.id)
  const res = await wailsCall('UpsertSubagent', toPayload({
    id: draft.id, name: draft.name.trim(), role: draft.role.trim(), system_prompt: draft.prompt.trim(), model_hint: original?.model_hint || '', enabled: true,
  }, original))
  const err = failure(res, '没能保存成员')
  if (err) return err
  const id = String(res?.subagent?.id || draft.id)
  if (id && !state.saved.memberIds.includes(id)) state.saved.memberIds.push(id)
  await refreshSubagents()
  if (id) state.focus = id
  return syncManager()
}

/** Takes a member off the team. The sub-agent itself stays in the engine, so the experts page still has it. */
async function removeMember(id: string) {
  state.saved.memberIds = state.saved.memberIds.filter(x => x !== id)
  if (state.focus === id) state.focus = 'manager'
  await syncManager()
}

/** The expert a team task is started with. */
const managerPick = () => ({
  id: MANAGER_ID,
  name: `${MANAGER_NAME} · ${style.value.name}`,
  starters: MANAGER_STARTERS,
})

/** The forms (add or edit a member, add or edit a style); null while closed. They open from the sidebar and from the panel. */
const dialogs = reactive({
  member: null as null | MemberDraft,
  style: null as null | StyleDraft,
})

export function useTeam() {
  return {
    state, members, style, styles, focused, dialogs,
    load, setStyle, saveStyle, removeStyle, saveMember, removeMember, managerPick,
    focus: (id: string) => { state.focus = id },
    openMemberForm: (draft: MemberDraft = emptyMemberDraft()) => { dialogs.member = { ...draft } },
    openStyleForm: (draft: StyleDraft = emptyStyleDraft()) => { dialogs.style = { ...draft } },
  }
}

export type { TeamStyle }
