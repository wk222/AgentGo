// 账号: the work-account login. The card itself is a local, uncommitted extension (see
// frontend/src/features/settings/privateExtensions.ts); a checkout without it has no 账号 section at all.
// After a login the model settings changed behind our back, so the composer's model name is refreshed.
import { defineComponent, type PropType } from 'vue'
import { ArrowRight } from 'lucide-vue-next'
import { PrivateAccountCard } from '@agentgo/features/settings/privateExtensions'
import { useLlmSettings } from '@agentgo/stores/useLlmSettings'
import type { SectionId } from '../../models/settingsModel'

export default defineComponent({
  name: 'MateSettingsAccount',
  props: { go: { type: Function as PropType<(section: SectionId) => void>, required: true } },
  setup(props) {
    const llm = useLlmSettings()
    return () => PrivateAccountCard && (
      <div class="mt-account">
        <PrivateAccountCard onConnected={() => { void llm.load() }} />
        <p class="mt-set-sub">
          想用别的模型服务？
          <button type="button" class="mt-link" onClick={() => props.go('model')}>去「模型」填写地址和密钥<ArrowRight size={12} /></button>
        </p>
      </div>
    )
  },
})
