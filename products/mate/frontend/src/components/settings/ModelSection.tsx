// 模型: which model service the assistant talks to. Choosing a service only fills the form; "保存" writes it.
// The saved key is never read back: the box is for a new one, and empty means "keep what is saved".
import { computed, defineComponent, onMounted, reactive, ref, type PropType, type VNodeChild } from 'vue'
import { ArrowRight, Eye, EyeOff, LoaderCircle, RotateCcw } from 'lucide-vue-next'
import { wailsCall } from '@agentgo/shared/wails'
import { confirmDialog, notify } from '@agentgo/shared/ui/notify'
import type { ExtensionLLMPresetItem } from '@agentgo/shared/ipc/types'
import { privateProviderLabel, PrivateAccountCard } from '@agentgo/features/settings/privateExtensions'
import { useLlmSettings } from '@agentgo/stores/useLlmSettings'
import {
  PRESETS, formProblem, hostOf, isDirty, keyCarriesToNewHost, keyNote, presetOf, withPreset,
  type ModelForm, type Preset,
} from '../../models/modelSettings'
import type { SectionId } from '../../models/settingsModel'
import { SetCard, SetNote } from './atoms'
import GeminiWebCard from './GeminiWebCard'

interface TestOutcome { ok: boolean; message: string }

export default defineComponent({
  name: 'MateSettingsModel',
  props: { go: { type: Function as PropType<(section: SectionId) => void>, required: true } },
  setup(props) {
    const llm = useLlmSettings()
    const saved = reactive({ base: '', model: '', fallback: '', keySet: false, keyHint: '' })
    const form = reactive<ModelForm>({ base: '', model: '', fallback: '', key: '' })
    const loading = ref(true)
    const loadError = ref('')
    const problem = ref('')
    const showKey = ref(false)
    const saving = ref(false)
    const testing = ref(false)
    const outcome = ref<TestOutcome | null>(null)
    const models = ref<string[]>([])
    const extPresets = ref<ExtensionLLMPresetItem[]>([])
    const applyingPreset = ref('')

    const dirty = computed(() => isDirty(form, saved))
    const busy = computed(() => saving.value || testing.value || Boolean(applyingPreset.value))
    const activeExtPreset = computed(() => extPresets.value.find(p => p.api_base.replace(/\/+$/, '') === saved.base.replace(/\/+$/, '')))
    const activePreset = computed(() => PRESETS.find(p => p.id === presetOf(form.base)))
    const savedPreset = computed(() => PRESETS.find(p => p.id === presetOf(saved.base)))
    const providerName = computed(() => activeExtPreset.value?.name || privateProviderLabel(saved.base, saved.model) || savedPreset.value?.label || '自定义服务')
    const keyLine = computed(() => (!saved.keySet && savedPreset.value && !savedPreset.value.needsKey ? '本机模型无需密钥' : keyNote(saved.keySet, saved.keyHint)))

    const reset = () => {
      Object.assign(form, { base: saved.base, model: saved.model, fallback: saved.fallback, key: '' })
      problem.value = ''
    }

    const load = async () => {
      try {
        const [cfg, extP] = await Promise.all([
          wailsCall('GetLLMConfig'),
          wailsCall('ListExtensionLLMPresets').catch(() => null),
        ])
        if (!cfg || cfg.success === false) throw new Error(String(cfg?.error || '没有返回设置'))
        Object.assign(saved, {
          base: cfg.api_base || '', model: cfg.model || '', fallback: cfg.fallback_model || '',
          keySet: !!cfg.api_key_set, keyHint: cfg.api_key_hint || '',
        })
        if (extP && Array.isArray(extP.presets)) {
          extPresets.value = extP.presets
        }
        reset()
        loadError.value = ''
      } catch (e) {
        loadError.value = `读不到当前的模型设置：${(e as Error)?.message || e}`
      } finally {
        loading.value = false
      }
    }
    onMounted(load)

    const applyExtPreset = async (p: ExtensionLLMPresetItem, modelOverride?: string) => {
      if (busy.value) return
      const key = `${p.pack_id}:${p.id}:${modelOverride || ''}`
      applyingPreset.value = key
      problem.value = ''
      outcome.value = null
      try {
        const res = await wailsCall('ApplyExtensionLLMPreset', p.pack_id, p.id, modelOverride || p.default_model || '')
        if (!res?.success) {
          problem.value = String(res?.error || '应用扩展模型预设失败')
          return
        }
        await load()
        await llm.load()
        notify.success(`已切换至「${p.name}」(${res.model || p.default_model || ''})`)
      } catch (e) {
        problem.value = `应用扩展预设失败：${(e as Error)?.message || e}`
      } finally {
        applyingPreset.value = ''
      }
    }

    const choose = (p: Preset) => {
      Object.assign(form, withPreset(form, p))
      outcome.value = null
      problem.value = ''
    }

    const save = async (): Promise<boolean> => {
      problem.value = formProblem(form)
      if (problem.value) return false
      if (keyCarriesToNewHost(saved, form, saved.keySet)) {
        const go = await confirmDialog(
          `服务地址换成了 ${hostOf(form.base)}，但没有填新的密钥。继续保存的话，之前保存的密钥会发给这个新地址的服务商。`,
          { title: '旧密钥会发给新的服务商', okText: '仍然保存', cancelText: '回去填密钥', danger: true },
        )
        if (!go) return false
      }
      saving.value = true
      try {
        const r = await wailsCall('SetLLMConfig', form.base.trim(), form.key.trim(), form.model.trim(), form.fallback.trim())
        if (r?.success === false) {
          problem.value = String(r.error || '保存失败')
          return false
        }
        outcome.value = null
        await load()
        await llm.load()
        notify.success('模型设置已保存')
        return true
      } catch (e) {
        problem.value = `保存失败：${(e as Error)?.message || e}`
        return false
      } finally {
        saving.value = false
      }
    }

    // The engine tests what is saved, so unsaved changes are saved first.
    const test = async () => {
      if (dirty.value && !(await save())) return
      testing.value = true
      outcome.value = null
      try {
        const r = await wailsCall('TestLLM')
        const ok = r?.ok === true
        outcome.value = { ok, message: String(r?.message || (ok ? '连接正常' : '连接失败')) }
        models.value = Array.isArray(r?.models) ? r.models.slice(0, 300) : []
      } catch (e) {
        outcome.value = { ok: false, message: `测试没有完成：${(e as Error)?.message || e}` }
      } finally {
        testing.value = false
      }
    }

    const field = (label: string, hint: string, body: VNodeChild) => (
      <label class="mt-field">
        <span>{label}{hint && <em class="mt-field-hint">{hint}</em>}</span>
        {body}
      </label>
    )

    return () => {
      if (loading.value) return <div class="mt-set-loading"><LoaderCircle class="mt-spin" size={16} />正在读取…</div>
      if (loadError.value) return <SetNote tone="err">{loadError.value}</SetNote>
      return (
        <>
          {PrivateAccountCard && (
            <SetNote>
              有工作账号的话，直接在「账号」里登录就行，不用填下面的内容。
              <button type="button" class="mt-link" onClick={() => props.go('account')}>去登录<ArrowRight size={12} /></button>
            </SetNote>
          )}

          <SetCard title="当前连接">
            <div class="mt-conn">
              <div class="mt-conn-main">
                <strong title={saved.model}>{saved.model || '还没有选择模型'}</strong>
                <span>{providerName.value} · 密钥：{keyLine.value}</span>
              </div>
              <button type="button" class="mt-btn" disabled={busy.value || !form.base.trim() || !form.model.trim()} onClick={() => { void test() }}>
                {testing.value ? <><LoaderCircle class="mt-spin" size={13} />测试中…</> : '测试连接'}
              </button>
            </div>
            {outcome.value && <SetNote tone={outcome.value.ok ? 'ok' : 'err'}>{outcome.value.message}</SetNote>}
          </SetCard>

          <SetCard title="模型服务" hint="点一个服务把常用参数填进下面的表单；扩展通道预设支持一键自动连接与免手填密钥。">
            <div class="mt-chips">
              {extPresets.value.map(ep => {
                const isOn = activeExtPreset.value?.pack_id === ep.pack_id && activeExtPreset.value?.id === ep.id
                return (
                  <button
                    key={`ext-${ep.pack_id}-${ep.id}`}
                    type="button"
                    class={['mt-chip', isOn && 'on']}
                    title={ep.description || ep.api_base}
                    disabled={busy.value}
                    onClick={() => { void applyExtPreset(ep) }}
                  >
                    {ep.name} · 扩展
                  </button>
                )
              })}
              {PRESETS.map(p => (
                <button key={p.id} type="button" class={['mt-chip', activePreset.value?.id === p.id && 'on']} title={p.hint} disabled={busy.value} onClick={() => choose(p)}>
                  {p.label}
                </button>
              ))}
            </div>
            {activeExtPreset.value && activeExtPreset.value.models.length > 0 && (
              <div class="mt-chips" style="margin-top:8px">
                {activeExtPreset.value.models.map(m => (
                  <button
                    key={m}
                    type="button"
                    class={['mt-chip', saved.model === m && 'on']}
                    disabled={busy.value}
                    onClick={() => { void applyExtPreset(activeExtPreset.value!, m) }}
                  >
                    {m}
                  </button>
                ))}
              </div>
            )}
            {activeExtPreset.value?.description && <p class="mt-set-sub">{activeExtPreset.value.description}</p>}
            {!activeExtPreset.value && activePreset.value && <p class="mt-set-sub">{activePreset.value.hint}</p>}
          </SetCard>

          <GeminiWebCard onConnected={() => { void load(); void llm.load() }} />

          <SetCard title="连接参数">{{
            aside: () => dirty.value && <span class="mt-unsaved">尚未保存</span>,
            default: () => (<>
            <div class="mt-form">
              {field('服务地址', '', (
                <input value={form.base} placeholder="https://api.example.com/v1" spellcheck={false} onInput={(e: Event) => { form.base = (e.target as HTMLInputElement).value }} />
              ))}
              {field('密钥', keyLine.value, (
                <div class="mt-secret">
                  <input
                    type={showKey.value ? 'text' : 'password'} value={form.key} autocomplete="off" spellcheck={false}
                    placeholder={saved.keySet ? '要换新密钥时再填，留空表示不修改' : '粘贴服务商给你的密钥'}
                    onInput={(e: Event) => { form.key = (e.target as HTMLInputElement).value }}
                  />
                  <button type="button" class="mt-icon-btn" title={showKey.value ? '隐藏' : '显示'} aria-label={showKey.value ? '隐藏密钥' : '显示密钥'} onClick={() => { showKey.value = !showKey.value }}>
                    {showKey.value ? <EyeOff size={15} /> : <Eye size={15} />}
                  </button>
                </div>
              ))}
              {field('主模型', '', (
                <input value={form.model} list="mt-model-names" placeholder="例如 deepseek-chat" spellcheck={false} onInput={(e: Event) => { form.model = (e.target as HTMLInputElement).value }} />
              ))}
              {field('备用模型', '可不填', (
                <input value={form.fallback} list="mt-model-names" placeholder="主模型出错时改用它" spellcheck={false} onInput={(e: Event) => { form.fallback = (e.target as HTMLInputElement).value }} />
              ))}
              <datalist id="mt-model-names">{models.value.map(m => <option key={m} value={m} />)}</datalist>
            </div>
            {problem.value && <SetNote tone="err">{problem.value}</SetNote>}
            <div class="mt-set-actions">
              <button type="button" class="mt-btn primary" disabled={!dirty.value || busy.value} onClick={() => { void save() }}>
                {saving.value ? <><LoaderCircle class="mt-spin" size={13} />保存中…</> : '保存'}
              </button>
              {dirty.value && (
                <button type="button" class="mt-btn" disabled={busy.value} onClick={reset}><RotateCcw size={13} />还原</button>
              )}
            </div>
            </>),
          }}</SetCard>
        </>
      )
    }
  },
})
