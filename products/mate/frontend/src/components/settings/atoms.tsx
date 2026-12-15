// The small pieces every settings section is built from: a card with a heading, a row with the words on the left and
// the control on the right, a note, a segmented choice. Styles are in theme/settings.css.
import { defineComponent, type PropType } from 'vue'
import { CircleAlert, CircleCheck, Info, TriangleAlert } from 'lucide-vue-next'

export const SetCard = defineComponent({
  name: 'MtSetCard',
  props: {
    title: { type: String, default: '' },
    hint: { type: String, default: '' },
  },
  setup: (props, { slots }) => () => (
    <section class="mt-set-card">
      {(props.title || slots.aside) && (
        <header class="mt-set-card-head">
          <div class="mt-set-card-title">
            {props.title && <h3>{props.title}</h3>}
            {props.hint && <p>{props.hint}</p>}
          </div>
          {slots.aside && <div class="mt-set-card-aside">{slots.aside()}</div>}
        </header>
      )}
      <div class="mt-set-card-body">{slots.default?.()}</div>
    </section>
  ),
})

export const SetRow = defineComponent({
  name: 'MtSetRow',
  props: {
    label: { type: String, required: true },
    hint: { type: String, default: '' },
  },
  setup: (props, { slots }) => () => (
    <div class="mt-set-row">
      <div class="mt-set-row-text">
        <b>{props.label}</b>
        {props.hint && <span>{props.hint}</span>}
      </div>
      <div class="mt-set-row-ctl">{slots.default?.()}</div>
    </div>
  ),
})

export type NoteTone = 'info' | 'ok' | 'err' | 'warn'

export const SetNote = defineComponent({
  name: 'MtSetNote',
  props: { tone: { type: String as PropType<NoteTone>, default: 'info' } },
  setup: (props, { slots }) => () => {
    const Icon = props.tone === 'ok' ? CircleCheck : props.tone === 'err' ? CircleAlert : props.tone === 'warn' ? TriangleAlert : Info
    return (
      <div class={['mt-note', props.tone]} role={props.tone === 'err' ? 'alert' : 'status'}>
        <Icon size={15} />
        <div class="mt-note-body">{slots.default?.()}</div>
      </div>
    )
  },
})

/** A row of mutually exclusive choices that all stay in view. */
export function segmented<T extends string>(options: ReadonlyArray<{ id: T; label: string }>, value: T, pick: (id: T) => void, label: string) {
  return (
    <div class="mt-seg" role="radiogroup" aria-label={label}>
      {options.map(o => (
        <button key={o.id} type="button" role="radio" aria-checked={o.id === value} class={o.id === value && 'on'} onClick={() => pick(o.id)}>
          {o.label}
        </button>
      ))}
    </div>
  )
}
