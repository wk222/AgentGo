// The model connection form in settings: what a person types, whether it is worth sending, and the few well-known
// services that fill the form in. Pure, so the rules can be tested without the page.

/** What the form holds. `key` is only ever what the person typed this time: a saved key is never read back. */
export interface ModelForm { base: string; model: string; fallback: string; key: string }
export type SavedModel = Omit<ModelForm, 'key'>

/** A service the person can start from. Choosing one only fills the form; nothing is saved until "保存". */
export interface Preset { id: string; label: string; hint: string; base: string; model: string; fallback: string; needsKey: boolean }

export const PRESETS: Preset[] = [
  { id: 'deepseek', label: 'DeepSeek', hint: '国内可直接使用', base: 'https://api.deepseek.com/v1', model: 'deepseek-chat', fallback: '', needsKey: true },
  { id: 'openai', label: 'OpenAI', hint: '需要能访问 OpenAI', base: 'https://api.openai.com/v1', model: 'gpt-4o', fallback: 'gpt-4o-mini', needsKey: true },
  { id: 'ollama', label: '本机模型（Ollama）', hint: '数据不出这台电脑，不需要密钥', base: 'http://127.0.0.1:11434/v1', model: 'qwen2.5:14b', fallback: '', needsKey: false },
]

/** The preset whose service the address points at, or '' for any other (a company gateway, say). */
export function presetOf(base: string): string {
  const b = base.trim().toLowerCase()
  if (b.includes('deepseek.com')) return 'deepseek'
  if (b.includes('openai.com')) return 'openai'
  if (b.includes('11434') || b.includes('ollama')) return 'ollama'
  return ''
}

/** The form after choosing a preset: its address and models, and the key the person already typed. */
export function withPreset(form: ModelForm, preset: Preset): ModelForm {
  return { base: preset.base, model: preset.model, fallback: preset.fallback, key: form.key }
}

/** Whether the form differs from what is saved. A newly typed key counts; stray spaces do not. */
export function isDirty(form: ModelForm, saved: SavedModel): boolean {
  return form.key.trim() !== ''
    || form.base.trim() !== saved.base.trim()
    || form.model.trim() !== saved.model.trim()
    || form.fallback.trim() !== saved.fallback.trim()
}

/** Why the form cannot be saved yet, in words for the person; '' when it can. */
export function formProblem(form: ModelForm): string {
  const base = form.base.trim()
  if (base === '') return '请填写服务地址。'
  if (!/^https?:\/\/\S+$/i.test(base)) return '服务地址要以 http:// 或 https:// 开头，中间不能有空格。'
  if (form.model.trim() === '') return '请填写主模型的名称。'
  return ''
}

/** The host (with port) an address points at, lower-cased; '' when it is not an address. */
export function hostOf(base: string): string {
  try {
    return new URL(base.trim()).host.toLowerCase()
  } catch {
    return ''
  }
}

const isLoopback = (host: string) => /^(localhost|127(\.\d{1,3}){3}|\[::1\])(:\d+)?$/.test(host)

/**
 * Saving would send the key that is already saved to a different service: the address changed to another host, no
 * new key was typed, and the new host is not this computer. Saving never reads a key back, so an old key is kept
 * silently when the box is empty; that is right for fixing a typo and wrong when moving to another provider.
 */
export function keyCarriesToNewHost(saved: SavedModel, form: ModelForm, keySaved: boolean): boolean {
  if (!keySaved || form.key.trim() !== '') return false
  const to = hostOf(form.base)
  if (to === '' || to === hostOf(saved.base)) return false
  return !isLoopback(to)
}

/** One line about the key for the field's label: saved or not, and what to do with the box. */
export function keyNote(keySet: boolean, hint: string): string {
  if (!keySet) return '还没有设置'
  return hint && hint !== '已设置' ? `已设置（${hint}）` : '已设置'
}
