// Refined editorial geometric brand emblem: replaces a bare letter badge in Sidebar, HomeView and About.
import { defineComponent, type PropType } from 'vue'

export default defineComponent({
  name: 'MateBrandMark',
  props: {
    size: { type: String as PropType<'sm' | 'md' | 'lg'>, default: 'sm' },
  },
  setup(props) {
    return () => {
      const px = props.size === 'lg' ? 24 : props.size === 'md' ? 20 : 14
      const cls = props.size === 'lg' ? 'mt-mark lg' : props.size === 'md' ? 'mt-about-mark' : 'mt-mark'
      return (
        <span class={cls} aria-hidden="true">
          <svg width={px} height={px} viewBox="0 0 24 24" fill="none">
            <path
              d="M4.5 7.25L8.3 17L12 9.4L15.7 17L19.5 7.25"
              stroke="currentColor"
              stroke-width="2.1"
              stroke-linecap="round"
              stroke-linejoin="round"
            />
            <circle cx="12" cy="5.1" r="1.45" fill="var(--accent)" />
          </svg>
        </span>
      )
    }
  },
})
