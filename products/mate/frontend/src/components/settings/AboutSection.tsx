// 关于: which build this is, where it keeps its data, and a way to copy that for whoever is helping.
import { defineComponent, onMounted, ref, type PropType } from 'vue'
import { Copy, LoaderCircle } from 'lucide-vue-next'
import { wailsCall } from '@agentgo/shared/wails'
import { copyToClipboard } from '@agentgo/shared/clipboard'
import { notify } from '@agentgo/shared/ui/notify'
import type { AppInfo } from '@agentgo/shared/ipc/types'
import { crashWhen, hostName, systemText, versionReport } from '../../models/aboutModel'
import type { SectionId } from '../../models/settingsModel'
import { product } from '../../product'
import { SetCard, SetNote, SetRow } from './atoms'

export default defineComponent({
  name: 'MateSettingsAbout',
  props: { go: { type: Function as PropType<(section: SectionId) => void>, required: true } },
  setup(props) {
    const info = ref<AppInfo | null>(null)
    const failed = ref(false)

    onMounted(async () => {
      try {
        info.value = await wailsCall('GetAppInfo')
      } catch {
        failed.value = true
      }
    })

    const copy = async (text: string, what: string) => {
      if (await copyToClipboard(text)) notify.success(`已复制${what}`)
      else notify.error('无法写入剪贴板，请手动选中后复制')
    }

    return () => {
      const i = info.value
      if (!i) {
        return failed.value
          ? <SetNote tone="err">读不到版本信息。请重新打开应用后再试。</SetNote>
          : <div class="mt-set-loading"><LoaderCircle class="mt-spin" size={16} />正在读取…</div>
      }
      return (
        <>
          <SetCard>
            <div class="mt-about-head">
              <span class="mt-about-mark" aria-hidden="true">{product.brand.mark}</span>
              <div>
                <h3>{product.productName}</h3>
                <p>版本 {i.version}</p>
              </div>
              <button type="button" class="mt-btn" onClick={() => { void copy(versionReport(i, product.productName), '版本信息') }}>
                <Copy size={13} />复制版本信息
              </button>
            </div>
            <SetRow label="运行方式"><span class="mt-set-value">{hostName(i.host)}</span></SetRow>
            <SetRow label="系统"><span class="mt-set-value">{systemText(i)}</span></SetRow>
            {i.data_dir && (
              <SetRow label="数据文件夹" hint="对话记录、设置和日志都保存在这里。">
                <span class="mt-set-value mono" title={i.data_dir}>{i.data_dir}</span>
                <button type="button" class="mt-icon-btn" title="复制路径" aria-label="复制数据文件夹路径" onClick={() => { void copy(i.data_dir || '', '路径') }}>
                  <Copy size={14} />
                </button>
              </SetRow>
            )}
          </SetCard>

          {i.previous_crash && (
            <SetNote tone="warn">
              <p>
                上次运行异常退出（{crashWhen(i.previous_crash.time)}）：{i.previous_crash.headline || '原因未知'}。
              </p>
              <p>
                建议到「用量与诊断」生成诊断包发给维护人员，里面带有当时的现场记录。
                <button type="button" class="mt-link" onClick={() => props.go('usage')}>去生成</button>
              </p>
            </SetNote>
          )}
        </>
      )
    }
  },
})
