// Experts and skills: read from the engine when the page opens. An expert is bound to a task by the
// app's send step (App.tsx) once the task exists; this module only lists what is available.
import { reactive } from 'vue'
import { wailsCall } from '@agentgo/shared/wails'
import { normalizeExperts, normalizeSkills, type ExpertCard, type SkillCard } from '../models/expertsModel'
import { product } from '../product'

const state = reactive({
  experts: [] as ExpertCard[],
  skills: [] as SkillCard[],
  /** Experts the engine skipped (a broken file) and why, shown as one quiet line. */
  warnings: [] as string[],
  loaded: false,
  failed: false,
})

async function load() {
  // In parallel; one failing leaves the other's list in place.
  const [experts, skills] = await Promise.allSettled([wailsCall('ListExperts'), wailsCall('ListSkills')])
  state.failed = experts.status === 'rejected' && skills.status === 'rejected'
  if (experts.status === 'fulfilled') {
    state.experts = normalizeExperts(experts.value, product.experts.hide)
    state.warnings = Array.isArray(experts.value?.warnings) ? experts.value.warnings.map(String) : []
  }
  if (skills.status === 'fulfilled') state.skills = normalizeSkills(skills.value, product.skills)
  state.loaded = true
}

export function useExperts() {
  return { state, load }
}
