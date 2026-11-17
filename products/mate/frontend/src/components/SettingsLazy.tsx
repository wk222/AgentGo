// Settings is a large dialog most sessions never open, so it loads on first use. The wrapper shows a small
// "opening" box when that takes noticeable time (not at all on a fast start), and a way out if it cannot load.
import { defineAsyncComponent } from 'vue'
import { LoaderCircle } from 'lucide-vue-next'
import { useMate } from '../state/useMate'

const Opening = () => (
  <div class="mt-modal-backdrop">
    <div class="mt-modal sm" role="status">
      <div class="mt-modal-loading"><LoaderCircle class="mt-spin" size={18} />正在打开设置…</div>
    </div>
  </div>
)

const Failed = () => {
  const mate = useMate()
  return (
    <div class="mt-modal-backdrop" onMousedown={(e: MouseEvent) => { if (e.target === e.currentTarget) mate.closeSettings() }}>
      <div class="mt-modal sm" role="alertdialog" aria-label="设置">
        <div class="mt-modal-loading">设置没能打开。请关闭后再试一次；还不行就重新启动应用。</div>
        <div class="mt-dlg-foot"><button type="button" class="mt-btn" onClick={mate.closeSettings}>关闭</button></div>
      </div>
    </div>
  )
}

export default defineAsyncComponent({
  loader: () => import('./SettingsView'),
  loadingComponent: Opening,
  errorComponent: Failed,
  delay: 150,
})
