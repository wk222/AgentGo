// Work Team's state: the roster (sub-agents), the management agent's style, each agent's permanent conversation,
// the record of hand-offs, and the expert files the agents run from. A module singleton like useMate.
//
// The team belongs to a project (the workspace folder that is open): its roster, style, project brief and member
// notes are the backend's team profile of that project, and its threads and hand-offs are that project's too, so
// switching project reloads all of it. Only the person's custom styles are theirs across projects (localStorage).
// The sub-agents themselves are global; a project picks which of them are on its team.
//
// Work Team has no "sessions" for the person: every agent has one conversation that is always the same underlying
// one. Opening an agent that has none starts it on the first message (App.tsx binds it).
import { computed, reactive, watch } from 'vue'
import { wailsCall } from '@agentgo/shared/wails'
import { confirmDialog, notify } from '@agentgo/shared/ui/notify'
import { useProjects } from '@agentgo/stores/useProjects'
import type { TeamHandoff, TeamThread } from '@agentgo/shared/ipc/types'
import { toPayload, type SubagentDef } from '@agentgo/features/extensions/subagentsModel'
import {
  DEFAULT_MEMBERS, DEFAULT_STYLE_ID, MANAGER_ID, MANAGER_KEY, MANAGER_NAME, MAX_BRIEF_RUNES, MAX_NOTE_RUNES, agentExpertId, allStyles,
  blankSaved, emptyMemberDraft, emptyStyleDraft, isScriptedMember, managerMarkdown, memberBlurb, memberMarkdown, rosterAfterSeeding, rosterRole, normalizeSaved, styleFromDraft, styleOf,
  stopHandoffWords, cancelGraphWords, toProfile, validateKnowledge, validateMember, validateStyle, withProfile, newKnowledgeId,
  type GraphRow, type HandoffRow, type MemberDraft, type StyleDraft, type TeamSaved, type TeamStyle,
} from '../models/teamModel'

const KEY = 'mate-team.v1'

/** What the home screen offers under the input for the management agent. */
export const MANAGER_STARTERS = [
  '我想做一件事：先帮我对齐目标和验收标准，再分工给团队',
  '让团队审一审当前工作文件夹里最近的改动，列出问题',
  '给我一份方案：架构师出设计，审查员挑毛病，你来汇总',
]

/** What the home screen offers under the input for a member. */
export const MEMBER_STARTERS = [
  '先说说你能帮我做什么，以及你需要我给你什么',
  '看一下当前工作文件夹，告诉我你最先会动哪里',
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
  /** Each agent's permanent conversation (the engine keeps them; the sidebar row reads its last line from here). */
  threads: [] as TeamThread[],
  /** What the management agent handed to members, newest first. */
  handoffs: [] as TeamHandoff[],
  /** The task graphs the management agent submitted, newest first. */
  graphs: [] as GraphRow[],
  loaded: false,
  /** The project the roster, threads and hand-offs above belong to ('' before the first load, and for no project). */
  projectId: '',
  /** Whose conversation is open: 'manager' or a member's sub-agent id. Not saved. */
  focus: MANAGER_KEY as string,
  /** A failed step the page can say (an expert file could not be written, the engine refused a member). */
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
const focused = computed(() => (state.focus === MANAGER_KEY ? null : members.value.find(m => m.id === state.focus) ?? null))

const failure = (r: any, fallback: string): string => {
  if (r?.success === false || r?.error) return String(r.error || fallback)
  return ''
}

// Expert files are written one after another, and one that would write what is already there is skipped.
let queue: Promise<unknown> = Promise.resolve()
const written = new Map<string, string>()

/** The files the agents run from: the management agent's (style and roster) and one per member. */
function expertFiles(): Array<[string, string]> {
  const roster = members.value.map(m => ({ name: m.name, role: rosterRole(m) }))
  const { brief, memberNotes, knowledge } = state.saved
  const notes = members.value.map(m => ({ name: m.name, note: memberNotes[m.id] ?? '' }))
  return [
    [MANAGER_ID, managerMarkdown(style.value, roster, brief, notes, knowledge[MANAGER_KEY] ?? [])],
    // An app member has no conversation of its own, so it gets no expert file.
    ...members.value.filter(m => !isScriptedMember(m)).map((m): [string, string] => [agentExpertId(m.id), memberMarkdown(m, brief, memberNotes[m.id] ?? '', knowledge[m.id] ?? [])]),
  ]
}

// The profile is saved one write after another; each says which project it is for, so a write that is
// overtaken by a project switch is refused by the backend instead of landing in the wrong project.
let profileQueue: Promise<unknown> = Promise.resolve()

function persistProfile(): Promise<string> {
  const projectId = state.projectId
  const body = JSON.stringify(toProfile(state.saved))
  const run = async (): Promise<string> => {
    try {
      const err = failure(await wailsCall('SaveTeamProfile', projectId, body), '没能保存团队设定')
      if (err) state.problem = err
      return err
    } catch (e) {
      const err = (e as Error)?.message || '没能保存团队设定'
      state.problem = err
      return err
    }
  }
  const next = profileQueue.then(run, run)
  profileQueue = next
  return next
}

/** Whether the person built a team here before projects existed: their roster is still in localStorage. */
function legacyRoster(): boolean {
  try {
    return normalizeSaved(JSON.parse(localStorage.getItem(KEY) || '{}')).memberIds.length > 0
  } catch {
    return false
  }
}

/**
 * Takes the active project's team profile. A project that has none yet inherits the person's older roster when no
 * project has ever saved one (the first project to open after the upgrade), and starts blank otherwise.
 */
async function loadProfile(): Promise<void> {
  const r = await wailsCall('GetTeamProfile')
  const err = failure(r, '没能读取团队设定')
  if (err) throw new Error(err)
  state.projectId = String(r?.project_id || '')
  if (r?.profile) {
    state.saved = withProfile(state.saved, r.profile)
  } else if (!r?.any_profile && legacyRoster()) {
    await persistProfile()
  } else {
    state.saved = blankSaved(state.saved)
    await persistProfile()
  }
}

function syncExperts(): Promise<string> {
  const run = async (): Promise<string> => {
    let problem = ''
    for (const [id, text] of expertFiles()) {
      if (written.get(id) === text) continue
      try {
        const err = failure(await wailsCall('SaveTeamExpert', id, text), '没能保存团队成员')
        if (err) problem ||= err
        else written.set(id, text)
      } catch (e) {
        problem ||= (e as Error)?.message || '没能保存团队成员'
      }
    }
    state.problem = problem
    return problem
  }
  const next = queue.then(run, run)
  queue = next
  return next
}

async function refreshSubagents() {
  const list = await wailsCall('ListSubagents', 200)
  state.subagents = Array.isArray(list) ? list.filter(s => s && s.id) : []
}

async function refreshThreads() {
  try {
    const r = await wailsCall('GetTeamThreads')
    if (Array.isArray(r?.threads)) state.threads = r.threads
  } catch { /* the rows keep what they had */ }
}

async function refreshHandoffs() {
  try {
    const r = await wailsCall('ListTeamHandoffs', 300)
    if (Array.isArray(r?.handoffs)) state.handoffs = r.handoffs
  } catch { /* the pages keep what they had */ }
}

async function refreshGraphs() {
  try {
    const r = await wailsCall('ListTaskGraphs', 50)
    if (Array.isArray(r?.graphs)) state.graphs = r.graphs
  } catch { /* the page keeps what it had */ }
}

const refresh = () => Promise.all([refreshThreads(), refreshHandoffs(), refreshGraphs()]).then(() => undefined)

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
  // Members that are already on the roster (an agent may have added one before this page first opened) stay.
  state.saved.memberIds = rosterAfterSeeding(ids, state.saved.memberIds)
  state.saved.seeded = true
  await refreshSubagents()
  await persistProfile()
}

let loading: Promise<void> | null = null
/** Reads the project's team profile and the engine's sub-agents, makes the default members the first time, writes the expert files, and reads the threads. */
function load(): Promise<void> {
  loading ??= (async () => {
    try {
      await Promise.all([refreshSubagents(), loadProfile()])
      if (!state.saved.seeded) await seedDefaults()
      const alive = new Set(state.subagents.map(s => s.id))
      const kept = state.saved.memberIds.filter(id => alive.has(id))
      if (kept.length !== state.saved.memberIds.length) {
        state.saved.memberIds = kept
        await persistProfile()
      }
      await Promise.all([syncExperts(), refresh()])
    } catch (e) {
      state.problem = (e as Error)?.message || '没能读取团队成员'
    } finally {
      state.loaded = true
      loading = null
    }
  })()
  return loading
}

/** The project changed under the team: everything that was read for the old one is dropped and read again for the new one. */
async function reloadForProject(): Promise<void> {
  await loading
  if (state.projectId === useProjects().activeId.value) return
  state.loaded = false
  state.threads = []
  state.handoffs = []
  state.focus = MANAGER_KEY
  state.problem = ''
  await load()
}

watch(() => useProjects().activeId.value, id => { if (id && state.loaded) void reloadForProject() })

/** The profile was changed behind the page's back (the management agent's team_profile tool): read it again and rewrite the expert files. */
async function reloadProfile(): Promise<void> {
  await loading
  if (!state.loaded) return
  const r = await wailsCall('GetTeamProfile')
  if (failure(r, '') || !r?.profile || String(r.project_id || '') !== state.projectId) return
  state.saved = withProfile(state.saved, r.profile)
  await syncExperts()
}

async function setStyle(id: string) {
  if (!styles.value.some(s => s.id === id) || state.saved.styleId === id) return
  state.saved.styleId = id
  await persistProfile()
  await syncExperts()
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
  await persistProfile()
  return syncExperts()
}

async function removeStyle(id: string) {
  const i = state.saved.custom.findIndex(s => s.id === id)
  if (i < 0) return
  state.saved.custom.splice(i, 1)
  if (state.saved.styleId === id) {
    state.saved.styleId = DEFAULT_STYLE_ID
    await persistProfile()
  }
  await syncExperts()
}

/** Adds a member (a new sub-agent) or edits one. Returns the form's error line, '' when it was saved. */
async function saveMember(draft: MemberDraft): Promise<string> {
  const bad = validateMember(draft, state.subagents)
  if (bad) return bad
  const original = state.subagents.find(s => s.id === draft.id)
  const payload = toPayload({
    id: draft.id, name: draft.name.trim(), role: draft.role.trim(), system_prompt: draft.prompt.trim(), model_hint: original?.model_hint || '', enabled: true,
  }, original)
  // An app or tool member carries what it calls instead of a prompt; the backend writes its description.
  const args = (draft.args ?? '').trim()
  const body = draft.kind === 'app' ? JSON.stringify({ ...JSON.parse(payload), kind: 'app', app: draft.app, action: draft.action, args })
    : draft.kind === 'tool' ? JSON.stringify({ ...JSON.parse(payload), kind: 'tool', tool: (draft.tool ?? '').trim(), args })
      : payload
  const res = await wailsCall('UpsertSubagent', body)
  const err = failure(res, '没能保存成员')
  if (err) return err
  const id = String(res?.subagent?.id || draft.id)
  if (id && !state.saved.memberIds.includes(id)) {
    state.saved.memberIds.push(id)
    await persistProfile()
  }
  await refreshSubagents()
  return syncExperts()
}

/** Asks first, then stops one task on the board; the board is read again either way, so it shows what really happened. */
async function stopHandoff(h: HandoffRow): Promise<boolean> {
  if (!(await confirmDialog(stopHandoffWords(h), { title: '停止任务', okText: '停止', danger: true }))) return false
  try {
    const r = await wailsCall('CancelHandoff', h.id)
    if (r?.success === false) {
      notify.error(String(r.error || '没能停止这项任务'))
      return false
    }
    notify.success('已停止这项任务')
    return true
  } catch (e) {
    notify.error(e instanceof Error ? e.message : '没能停止这项任务')
    return false
  } finally {
    await refreshHandoffs()
  }
}

/** Asks first, then cancels a whole graph; the board and the graphs are read again either way. */
async function cancelGraph(g: GraphRow): Promise<boolean> {
  if (!(await confirmDialog(cancelGraphWords(g), { title: '取消任务图', okText: '取消任务图', danger: true }))) return false
  try {
    const r = await wailsCall('CancelTaskGraph', g.run.id)
    if (r?.success === false) {
      notify.error(String(r.error || '没能取消这张任务图'))
      return false
    }
    notify.success('已取消这张任务图')
    return true
  } catch (e) {
    notify.error(e instanceof Error ? e.message : '没能取消这张任务图')
    return false
  } finally {
    await Promise.all([refreshHandoffs(), refreshGraphs()])
  }
}

/** Takes a member off the team. The sub-agent itself stays in the engine, so the experts page still has it. */
async function removeMember(id: string) {
  state.saved.memberIds = state.saved.memberIds.filter(x => x !== id)
  delete state.saved.memberNotes[id]
  delete state.saved.knowledge[id]
  if (state.focus === id) state.focus = MANAGER_KEY
  await persistProfile()
  await syncExperts()
}

/** Saves what this project is about (told to the management agent and the members). Returns an error line, '' when saved. */
async function setBrief(text: string): Promise<string> {
  const brief = text.trim()
  if (Array.from(brief).length > MAX_BRIEF_RUNES) return `项目设定最多 ${MAX_BRIEF_RUNES} 个字`
  state.saved.brief = brief
  return (await persistProfile()) || syncExperts()
}

/** Saves what a member must know about this project; empty clears it. Returns an error line, '' when saved. */
async function setMemberNote(id: string, text: string): Promise<string> {
  const note = text.trim()
  if (Array.from(note).length > MAX_NOTE_RUNES) return `成员备注最多 ${MAX_NOTE_RUNES} 个字`
  if (!state.saved.memberIds.includes(id)) return '这位成员不在团队里'
  if (note) state.saved.memberNotes[id] = note
  else delete state.saved.memberNotes[id]
  return (await persistProfile()) || syncExperts()
}

/**
 * Adds or edits one entry of an agent's knowledge base (key: MANAGER_KEY or a member's id; an entry with an existing id is
 * replaced). Returns an error line, '' when saved.
 */
async function saveKnowledge(key: string, item: { id: string; title: string; body: string }): Promise<string> {
  if (key !== MANAGER_KEY && !state.saved.memberIds.includes(key)) return '这位成员不在团队里'
  const list = [...(state.saved.knowledge[key] ?? [])]
  const at = list.findIndex(x => x.id === item.id)
  const bad = validateKnowledge(item.title, item.body, list.length, at >= 0)
  if (bad) return bad
  const next = { id: item.id || newKnowledgeId(list.length), title: item.title.trim(), body: item.body.trim() }
  if (at >= 0) list.splice(at, 1, next)
  else list.push(next)
  state.saved.knowledge[key] = list
  return (await persistProfile()) || syncExperts()
}

async function removeKnowledge(key: string, id: string): Promise<string> {
  const list = (state.saved.knowledge[key] ?? []).filter(x => x.id !== id)
  if (list.length > 0) state.saved.knowledge[key] = list
  else delete state.saved.knowledge[key]
  return (await persistProfile()) || syncExperts()
}

/** Who an agent key is: the management agent, or a member on the team ('' for one that is gone). */
const nameOf = (key: string): string => (key === MANAGER_KEY ? MANAGER_NAME : members.value.find(m => m.id === key)?.name ?? '')

/** The expert a new conversation with this agent is started with. */
const pickFor = (key: string) => ({
  id: agentExpertId(key),
  name: key === MANAGER_KEY ? `${MANAGER_NAME} · ${style.value.name}` : nameOf(key),
  starters: key === MANAGER_KEY ? MANAGER_STARTERS : MEMBER_STARTERS,
  agent: key,
})

const threadOf = (key: string): TeamThread | undefined => state.threads.find(t => t.agent_key === key)

/** Makes a conversation the agent's own from now on. */
async function bindThread(key: string, sessionId: string) {
  try {
    const err = failure(await wailsCall('BindTeamThread', key, sessionId), '没能记下这位智能体的对话')
    if (err) state.problem = err
  } catch (e) {
    state.problem = (e as Error)?.message || '没能记下这位智能体的对话'
  }
  await refreshThreads()
}

/** Forgets the agent's context: the next message starts a new conversation, the old one stays in the database. */
async function clearThread(key: string): Promise<boolean> {
  try {
    const err = failure(await wailsCall('ClearTeamThread', key), '没能清空上下文')
    if (err) {
      state.problem = err
      return false
    }
  } catch (e) {
    state.problem = (e as Error)?.message || '没能清空上下文'
    return false
  }
  await refreshThreads()
  return true
}

/** The forms (add or edit a member, add or edit a style); null while closed. They open from the sidebar and from the panel. */
const dialogs = reactive({
  member: null as null | MemberDraft,
  style: null as null | StyleDraft,
})

/** A process app an app member can call, with its declared actions (the form's choices). */
export interface AppChoice { name: string; description: string; actions: Array<{ name: string; description: string; mutating: boolean }> }

/** The names of the tools a tool member can call, for the "tool" kind of the member form. A failure comes back as the line the form shows. */
async function loadToolNames(): Promise<{ names: string[]; problem: string }> {
  const r = await wailsCall('ListRegisteredTools')
  const names = (Array.isArray(r) ? r : []).map(String).filter(Boolean).sort()
  return { names, problem: names.length ? '' : '没能读取工具列表' }
}

/** The registered process apps, for the "app" kind of the member form. A failure is returned as the line the form shows. */
async function loadAppChoices(): Promise<{ apps: AppChoice[]; problem: string }> {
  const r = await wailsCall('ListProcessApps')
  const problem = failure(r, '没能读取应用列表')
  const list: any[] = Array.isArray(r?.apps) ? r.apps : []
  return {
    problem,
    apps: list.filter(a => a?.name && Array.isArray(a.actions) && a.actions.length > 0).map(a => ({
      name: String(a.name),
      description: String(a.description || ''),
      actions: a.actions.map((x: any) => ({ name: String(x.name), description: String(x.description || ''), mutating: Boolean(x.mutating) })),
    })),
  }
}

export function useTeam() {
  return {
    state, members, style, styles, focused, dialogs,
    load, reloadProfile, refresh, refreshThreads, refreshHandoffs, refreshGraphs, cancelGraph, setStyle, saveStyle, removeStyle, saveMember, removeMember, stopHandoff, setBrief, setMemberNote, saveKnowledge, removeKnowledge,
    pickFor, nameOf, threadOf, bindThread, clearThread, loadAppChoices, loadToolNames,
    focus: (key: string) => { state.focus = key },
    openMemberForm: (draft: MemberDraft = emptyMemberDraft()) => { dialogs.member = { ...draft } },
    openStyleForm: (draft: StyleDraft = emptyStyleDraft()) => { dialogs.style = { ...draft } },
  }
}

export type { TeamStyle }
