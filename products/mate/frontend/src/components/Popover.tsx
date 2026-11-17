// A small anchored menu: the trigger slot is always shown, the panel opens above or below it and
// closes on an outside press or Escape. The parent owns the open state.
import { defineComponent, onBeforeUnmount, ref, watch, type PropType } from 'vue'
import { Check, ChevronRight } from 'lucide-vue-next'

export const Popover = defineComponent({
  name: 'MtPopover',
  props: {
    open: { type: Boolean, default: false },
    placement: { type: String as PropType<'top' | 'bottom'>, default: 'top' },
    align: { type: String as PropType<'start' | 'end'>, default: 'start' },
    width: { type: Number, default: 260 },
  },
  emits: ['close'],
  setup(props, { slots, emit }) {
    const root = ref<HTMLElement>()

    const onDown = (e: PointerEvent) => {
      if (root.value && !root.value.contains(e.target as Node)) emit('close')
    }
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') emit('close')
    }
    const detach = () => {
      document.removeEventListener('pointerdown', onDown, true)
      document.removeEventListener('keydown', onKey)
    }

    watch(
      () => props.open,
      open => {
        detach()
        if (!open) return
        document.addEventListener('pointerdown', onDown, true)
        document.addEventListener('keydown', onKey)
      },
      { immediate: true },
    )
    onBeforeUnmount(detach)

    return () => (
      <span class="mt-pop" ref={root}>
        {slots.trigger?.()}
        {props.open && (
          <div class={['mt-pop-panel', props.placement, props.align]} style={{ width: `${props.width}px` }} role="menu">
            {slots.default?.()}
          </div>
        )}
      </span>
    )
  },
})

/** One row of a menu: optional icon, a label with an optional hint under it, a tick when selected, an arrow when it opens a list of its own. */
export const MenuItem = defineComponent({
  name: 'MtMenuItem',
  props: {
    label: { type: String, required: true },
    hint: { type: String, default: '' },
    selected: { type: Boolean, default: false },
    danger: { type: Boolean, default: false },
    disabled: { type: Boolean, default: false },
    more: { type: Boolean, default: false },
    /** A tooltip, for what the row has no room to say (a full path). */
    title: { type: String, default: '' },
  },
  emits: ['select'],
  setup(props, { slots, emit }) {
    return () => (
      <button
        type="button"
        role="menuitem"
        class={['mt-menu-item', props.selected && 'selected', props.danger && 'danger']}
        disabled={props.disabled}
        title={props.title || undefined}
        onClick={() => emit('select')}
      >
        {slots.icon && <span class="mt-menu-icon">{slots.icon()}</span>}
        <span class="mt-menu-text">
          <span class="mt-menu-label">{props.label}</span>
          {props.hint && <span class="mt-menu-hint">{props.hint}</span>}
        </span>
        {props.selected && <Check class="mt-menu-check" size={15} />}
        {props.more && <ChevronRight class="mt-menu-more" size={15} />}
      </button>
    )
  },
})

export const MenuDivider = defineComponent({
  name: 'MtMenuDivider',
  setup: () => () => <div class="mt-menu-divider" role="separator" />,
})

export const MenuLabel = defineComponent({
  name: 'MtMenuLabel',
  setup: (_, { slots }) => () => <div class="mt-menu-group">{slots.default?.()}</div>,
})
