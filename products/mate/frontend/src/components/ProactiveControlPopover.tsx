// Sidebar bottom dock + quick-control Popover: 1-click enable, pause/snooze, resume,
// 3-tier mode switching and key observer/IM/tray toggles from anywhere in Mate.
import { computed, defineComponent, ref } from 'vue'
import { ArrowUpRight, PauseCircle, Play, Power, SlidersHorizontal } from 'lucide-vue-next'
import { notify } from '@agentgo/shared/ui/notify'
import { useProactive, type ProactiveControlAction } from '@agentgo/stores/useProactive'
import {
  currentPreset, PAUSE_OPTIONS, PROACTIVE_PRESETS, proactiveStatus, type PauseOption, type ProactivePreset,
} from '../models/proactiveModel'
import { useMate } from '../state/useMate'
import { Popover } from './Popover'

export default defineComponent({
  name: 'MateProactiveControlPopover',
  setup() {
    const mate = useMate()
    const proactive = useProactive()
    const open = ref(false)

    const status = computed(() => proactiveStatus({
      enabled: proactive.enabled.value,
      paused: proactive.paused.value,
      pausedUntil: proactive.pausedUntil.value,
    }))

    const activePreset = computed(() => currentPreset({
      maxStage: proactive.maxStage.value,
      prepareEnabled: proactive.prepareEnabled.value,
      autonomousEnabled: proactive.autonomousEnabled.value,
    }))

    const runControl = async (action: ProactiveControlAction, minutes = 0, preset: '' | ProactivePreset = '', msg = '') => {
      const ok = await proactive.control(action, minutes, preset)
      if (!ok) {
        notify.error('切换主动搭档状态失败')
        return
      }
      if (msg) notify.success(msg)
    }

    const onMasterToggle = () => {
      if (proactive.enabled.value) {
        void runControl('disable', 0, '', '已关闭主动搭档')
      } else {
        void runControl('enable', 0, '', '已开启主动搭档')
      }
    }

    const pickPause = (opt: PauseOption) => {
      void runControl(opt.action, opt.minutes, '', `已${opt.label}`)
    }

    const pickPreset = (id: ProactivePreset, label: string) => {
      void runControl('preset', 0, id, `已切换为「${label}」模式`)
    }

    return () => (
      <div class="mt-pro-foot-dock">
        <Popover open={open.value} placement="top" align="start" width={296} onClose={() => { open.value = false }}>
          {{
            trigger: () => (
              <button
                type="button"
                class={['mt-pro-foot-trigger', open.value && 'open']}
                aria-haspopup="menu"
                aria-expanded={open.value}
                onClick={() => { open.value = !open.value }}
              >
                <span class={['mt-pro-dot', status.value.kind]} aria-hidden="true" />
                <span class="mt-pro-foot-label">主动搭档</span>
                <span class={['mt-pro-foot-state', status.value.kind]}>{status.value.shortLabel}</span>
              </button>
            ),
            default: () => (
              <div class="mt-pro-pop" onClick={(e: Event) => e.stopPropagation()}>
                <div class="mt-pro-pop-head">
                  <div class="mt-pro-pop-title">
                    <span class={['mt-pro-dot', status.value.kind]} aria-hidden="true" />
                    <div>
                      <strong>主动搭档 · {status.value.label}</strong>
                      <span>{status.value.detail}</span>
                    </div>
                  </div>
                  <button
                    type="button"
                    role="switch"
                    aria-checked={proactive.enabled.value}
                    aria-label={proactive.enabled.value ? '关闭主动搭档' : '开启主动搭档'}
                    disabled={proactive.busy.value}
                    class={['mt-switch', proactive.enabled.value && 'on']}
                    onClick={onMasterToggle}
                  >
                    <span />
                  </button>
                </div>

                {!proactive.enabled.value ? (
                  <div class="mt-pro-pop-off">
                    <p>开启后可在后台整理未完待办、预做草稿或在你确认后主动出手。</p>
                    <button
                      type="button"
                      class="mt-btn primary"
                      disabled={proactive.busy.value}
                      onClick={() => void runControl('preset', 0, 'prepare', '已开启「提前备稿」模式')}
                    >
                      <Play size={13} />一键开启（推荐提前备稿）
                    </button>
                  </div>
                ) : (
                  <>
                    {/* Pause / Resume strip */}
                    <div class="mt-pro-pop-sec">
                      {status.value.kind === 'paused' ? (
                        <div class="mt-pro-pop-resume">
                          <button
                            type="button"
                            class="mt-btn primary"
                            disabled={proactive.busy.value}
                            onClick={() => void runControl('resume', 0, '', '主动搭档已恢复运行')}
                          >
                            <Play size={13} />立即恢复
                          </button>
                          <button
                            type="button"
                            class="mt-btn"
                            disabled={proactive.busy.value}
                            onClick={() => void runControl('disable', 0, '', '已彻底关闭主动搭档')}
                          >
                            <Power size={13} />关闭
                          </button>
                        </div>
                      ) : (
                        <>
                          <div class="mt-pro-pop-label">
                            <PauseCircle size={12} /><span>临时暂停（不影响已配参数）</span>
                          </div>
                          <div class="mt-pro-pop-chips">
                            {PAUSE_OPTIONS.filter(o => o.id !== '2h').map(opt => (
                              <button
                                key={opt.id}
                                type="button"
                                class="mt-pro-chip"
                                disabled={proactive.busy.value}
                                onClick={() => pickPause(opt)}
                              >
                                {opt.shortLabel}
                              </button>
                            ))}
                          </div>
                        </>
                      )}
                    </div>

                    {/* 3-tier mode switcher */}
                    <div class="mt-pro-pop-sec">
                      <div class="mt-pro-pop-label"><span>主动程度</span></div>
                      <div class="mt-pro-pop-modes">
                        {PROACTIVE_PRESETS.map(p => (
                          <button
                            key={p.id}
                            type="button"
                            class={['mt-pro-mode-btn', activePreset.value === p.id && 'on']}
                            title={p.hint}
                            disabled={proactive.busy.value}
                            onClick={() => pickPreset(p.id, p.label)}
                          >
                            {p.label}
                          </button>
                        ))}
                      </div>
                    </div>

                    {/* Instant switches */}
                    <div class="mt-pro-pop-toggles">
                      <div class="mt-pro-pop-row">
                        <span>窗口焦点感知</span>
                        <button
                          type="button"
                          role="switch"
                          aria-checked={proactive.screenObserverEnabled.value}
                          aria-label="切换窗口焦点感知"
                          disabled={proactive.busy.value}
                          class={['mt-switch sm', proactive.screenObserverEnabled.value && 'on']}
                          onClick={() => void runControl('toggle_screen', 0, '', proactive.screenObserverEnabled.value ? '已暂停窗口焦点感知' : '已开启窗口焦点感知')}
                        >
                          <span />
                        </button>
                      </div>
                      <div class="mt-pro-pop-row">
                        <span>离座转手机 IM</span>
                        <button
                          type="button"
                          role="switch"
                          aria-checked={proactive.imRelayEnabled.value}
                          aria-label="切换离座转手机 IM"
                          disabled={proactive.busy.value}
                          class={['mt-switch sm', proactive.imRelayEnabled.value && 'on']}
                          onClick={() => void runControl('toggle_im', 0, '', proactive.imRelayEnabled.value ? '已关闭离座转手机' : '已开启离座转手机')}
                        >
                          <span />
                        </button>
                      </div>
                      <div class="mt-pro-pop-row">
                        <span>托盘常驻运行</span>
                        <button
                          type="button"
                          role="switch"
                          aria-checked={proactive.trayResident.value}
                          aria-label="切换托盘常驻运行"
                          disabled={proactive.busy.value}
                          class={['mt-switch sm', proactive.trayResident.value && 'on']}
                          onClick={() => void runControl('toggle_tray', 0, '', proactive.trayResident.value ? '已关闭托盘常驻' : '已开启托盘常驻')}
                        >
                          <span />
                        </button>
                      </div>
                    </div>
                  </>
                )}

                <div class="mt-pro-pop-foot">
                  <button
                    type="button"
                    class="mt-link"
                    onClick={() => { open.value = false; mate.openPage('proactive') }}
                  >
                    打开主动提醒 <ArrowUpRight size={12} />
                  </button>
                  <button
                    type="button"
                    class="mt-link"
                    onClick={() => { open.value = false; mate.openSettings('proactive') }}
                  >
                    <SlidersHorizontal size={12} />详细设置
                  </button>
                </div>
              </div>
            ),
          }}
        </Popover>
      </div>
    )
  },
})
