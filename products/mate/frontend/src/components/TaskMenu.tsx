// The menu of one task in the sidebar: opened by its "⋯" button or by a right-click, placed where the button or the
// pointer is and kept inside the window. Closes on an outside press, Escape, scrolling or a resize; arrow keys move
// through the entries.
import { defineComponent, h, onBeforeUnmount, onMounted, ref, type Component, type PropType } from 'vue'
import { MenuDivider, MenuItem } from './Popover'

export interface TaskMenuItem {
  key: string
  label: string
  Icon: Component
  hint?: string
  danger?: boolean
  disabled?: boolean
  run: () => void
}

export type TaskMenuEntry = TaskMenuItem | 'divider'

export default defineComponent({
  name: 'MateTaskMenu',
  props: {
    x: { type: Number, required: true },
    y: { type: Number, required: true },
    items: { type: Array as PropType<TaskMenuEntry[]>, required: true },
    label: { type: String, default: '任务' },
  },
  emits: ['close'],
  setup(props, { emit }) {
    const root = ref<HTMLElement>()
    const place = ref({ left: props.x, top: props.y })
    const close = () => emit('close')

    const onDown = (e: PointerEvent) => {
      if (root.value && !root.value.contains(e.target as Node)) close()
    }
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault()
        close()
        return
      }
      if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(e.key)) return
      const buttons = Array.from(root.value?.querySelectorAll<HTMLButtonElement>('button:not(:disabled)') ?? [])
      if (buttons.length === 0) return
      e.preventDefault()
      const at = buttons.indexOf(document.activeElement as HTMLButtonElement)
      const next = e.key === 'Home' ? 0
        : e.key === 'End' ? buttons.length - 1
          : e.key === 'ArrowDown' ? (at + 1) % buttons.length
            : (at - 1 + buttons.length) % buttons.length
      buttons[next].focus()
    }

    onMounted(() => {
      const el = root.value
      if (el) {
        const r = el.getBoundingClientRect()
        place.value = {
          left: Math.max(8, Math.min(props.x, window.innerWidth - r.width - 8)),
          top: Math.max(8, Math.min(props.y, window.innerHeight - r.height - 8)),
        }
        el.querySelector<HTMLButtonElement>('button:not(:disabled)')?.focus()
      }
      document.addEventListener('pointerdown', onDown, true)
      document.addEventListener('keydown', onKey)
      document.addEventListener('scroll', close, true)
      window.addEventListener('resize', close)
      window.addEventListener('blur', close)
    })
    onBeforeUnmount(() => {
      document.removeEventListener('pointerdown', onDown, true)
      document.removeEventListener('keydown', onKey)
      document.removeEventListener('scroll', close, true)
      window.removeEventListener('resize', close)
      window.removeEventListener('blur', close)
    })

    return () => (
      <div ref={root} class="mt-ctx" role="menu" aria-label={props.label} style={{ left: `${place.value.left}px`, top: `${place.value.top}px` }}>
        {props.items.map((entry, i) => entry === 'divider'
          ? <MenuDivider key={`divider-${i}`} />
          : (
            <MenuItem key={entry.key} label={entry.label} hint={entry.hint} danger={entry.danger} disabled={entry.disabled} onSelect={() => { close(); entry.run() }}>
              {{ icon: () => h(entry.Icon, { size: 16 }) }}
            </MenuItem>
          ))}
      </div>
    )
  },
})
