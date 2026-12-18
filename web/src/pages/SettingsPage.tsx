import { useEffect, useRef, useState, type ReactNode } from 'react'
import { useSearchParams } from 'react-router'
import { Clock } from 'lucide-react'
import { NotifySettings, type NotifySummary } from '../components/NotifySettings'
import { TimezoneSettings } from '../components/TimezoneSettings'
import { EmbeddingShadowCard } from '../components/settings/EmbeddingShadowCard'
import { McpKeysSettings } from '../components/settings/McpKeysSettings'
import { ModelsRoutingHub } from '../components/settings/ModelsRoutingHub'
import { SettingsShell } from '../components/settings/SettingsShell'
import { SelfMemorySettings } from '../components/settings/SelfMemorySettings'
import { TeamSettings } from '../components/settings/TeamSettings'
import { TrainingData } from '../components/settings/TrainingData'
import { Select } from '../components/controls'
import { Button, SaveMark, Seg, Sheet, Switch, type SaveState } from '../components/ui'
import { applyTheme, readTheme, type ThemeMode } from '../domain/theme'
import { api, downloadExport } from '../store/api'
import { useStore } from '../store/context'
import { useToast } from '../store/toast'
import '../styles/settings.css'

type SettingsTab = 'general' | 'team' | 'self' | 'models' | 'data'

const VALID_TABS: Record<string, SettingsTab> = {
  general: 'general',
  team: 'team',
  self: 'self',
  models: 'models',
  data: 'data',
}

/** Half-hour slots, keeping an off-grid saved value selectable. */
function reviewTimes(current: string) {
  const slots = Array.from({ length: 48 }, (_, i) => `${String(Math.floor(i / 2)).padStart(2, '0')}:${i % 2 ? '30' : '00'}`)
  if (!slots.includes(current)) slots.push(current)
  return slots.sort().map((t) => ({ value: t, label: t }))
}

/** Follows one change to the server, so the row that made it can say what happened. */
function useSaving(): [SaveState, (work: () => Promise<boolean>) => Promise<void>] {
  const [state, setState] = useState<SaveState>('idle')
  const timer = useRef<number>(undefined)
  useEffect(() => () => window.clearTimeout(timer.current), [])
  return [
    state,
    async (work) => {
      window.clearTimeout(timer.current)
      setState('saving')
      const ok = await work()
      setState(ok ? 'saved' : 'failed')
      if (ok) timer.current = window.setTimeout(() => setState('idle'), 2500)
    },
  ]
}

function Setting({ title, now, mark = 'idle', children }: { title: ReactNode; now?: ReactNode; mark?: SaveState; children: ReactNode }) {
  return (
    <div className="setting">
      <div className="setting-text">
        <div className="ink">
          {title}
          <SaveMark state={mark} />
        </div>
        {now && <div className="small muted">{now}</div>}
      </div>
      {children}
    </div>
  )
}

/** A switch whose second line says what the current position does. */
function Toggle({ title, label, checked, on, off, save }: {
  title: string
  label: string
  checked: boolean
  on: string
  off: string
  save: (v: boolean) => Promise<boolean>
}) {
  const [mark, run] = useSaving()
  return (
    <Setting title={title} now={checked ? on : off} mark={mark}>
      <Switch label={label} checked={checked} disabled={mark === 'saving'} onChange={(v) => void run(() => save(v))} />
    </Setting>
  )
}

function CityInput({ value, onSave }: { value: string; onSave: (city: string) => void }) {
  const [draft, setDraft] = useState(value)
  const save = () => {
    const city = draft.trim()
    if (city !== value) onSave(city)
  }
  return (
    <input
      className="input city-input"
      aria-label="所在城市"
      placeholder="比如 上海"
      maxLength={60}
      value={draft}
      onChange={(e) => setDraft(e.target.value)}
      onBlur={save}
      onKeyDown={(e) => {
        if (e.key === 'Enter') e.currentTarget.blur()
      }}
    />
  )
}

function Group({ id, title, note, children }: { id: string; title: string; note?: ReactNode; children: ReactNode }) {
  return (
    <section className="section" id={id}>
      <h2 className="section-title" tabIndex={-1}>
        {title}
      </h2>
      {note && <p className="section-note">{note}</p>}
      {children}
    </section>
  )
}

export function SettingsPage() {
  const { state, dispatch } = useStore()
  const toast = useToast()
  const [params] = useSearchParams()
  const rawTab = params.get('tab') || 'general'
  const activeTab: SettingsTab = VALID_TABS[rawTab] ?? 'general'

  const s = state.settings
  const [notify, setNotify] = useState<NotifySummary | null>(null)
  const [theme, setTheme] = useState<ThemeMode>(() => readTheme())
  const [cityMark, saveCity] = useSaving()
  const [reviewMark, saveReview] = useSaving()
  const set = (patch: Partial<typeof s>) => dispatch({ type: 'updateSettings', patch })

  const changeTheme = (next: ThemeMode) => {
    setTheme(next)
    applyTheme(next)
  }

  const warnGeneral = Boolean(s.followUps && notify && !notify.device && !notify.telegram)

  return (
    <SettingsShell
      active={activeTab}
      title="设置"
      warnGeneral={warnGeneral}
      headerAside={
        <Seg<ThemeMode>
          label="外观主题"
          value={theme}
          onChange={changeTheme}
          items={[
            { value: 'system', label: '跟随系统' },
            { value: 'light', label: '浅色' },
            { value: 'dark', label: '深色' },
          ]}
        />
      }
    >
      <div className="stack">
        {activeTab === 'general' && (
          <>
            <Group id="settings-time" title="时间和地点">
              <Sheet>
                <TimezoneSettings />
                <Setting title="所在城市" now="问天气、附近的地方而没说在哪时，按这里查。" mark={cityMark}>
                  <CityInput value={s.city ?? ''} onSave={(city) => void saveCity(() => set({ city }))} />
                </Setting>
              </Sheet>
            </Group>

            <NotifySettings id="settings-remind" paused={!s.followUps} onSummary={setNotify}>
              <Toggle
                title="事项到时间提醒我"
                label="事项提醒"
                checked={s.followUps}
                on="现在：按每件事定好的时间提醒，发到下面开通的地方。"
                off="现在：已停。到时间不再提醒，也不往设备和 Telegram 发；定好的时间都还留着。"
                save={(v) => set({ followUps: v })}
              />
              <Toggle
                title="搁置的想法，等的事来了就带回来"
                label="带回搁置的想法"
                checked={s.wakeIdeas}
                on="现在：到了它等的时间，或新资料里提到它等的事，就回到眼前让你核对。"
                off="现在：已停。搁置的想法一直放着，直到你自己去翻。"
                save={(v) => set({ wakeIdeas: v })}
              />
            </NotifySettings>
          </>
        )}

        {activeTab === 'team' && <TeamSettings />}
        {activeTab === 'self' && <SelfMemorySettings />}

        {activeTab === 'models' && (
          <Group
            id="settings-models"
            title="模型与预算"
            note="订阅账号、按量计费 API、本地 Ollama / 第三方模型池与预算自动降级统一在此配置。"
          >
            <ModelsRoutingHub expandPool />
            <div style={{ marginTop: 18 }}>
              <EmbeddingShadowCard />
            </div>
          </Group>
        )}

        {activeTab === 'data' && (
          <Group id="settings-data" title="数据与账号">
            <Sheet>
              <Setting title="每天几点数一次还有多少没确认" now="到点只记一笔数量，不会重新整理资料。" mark={reviewMark}>
                <Select
                  label="每天汇总时间"
                  icon={<Clock size={13} />}
                  value={s.dailyReviewAt}
                  onChange={(v) => void saveReview(() => set({ dailyReviewAt: v }))}
                  options={reviewTimes(s.dailyReviewAt)}
                />
              </Setting>
              <Setting title="导出全部数据" now="事项、记忆和来源的文字，一个 JSON 文件；原始附件不在里面。">
                <Button size="sm" onClick={() => void downloadExport().catch((e: Error) => toast.show(e.message))}>
                  导出
                </Button>
              </Setting>
              <Setting title="退出 PCAS" now="只退出这个浏览器。资料都还在，ChatGPT 和 Telegram 的连接不受影响。">
                <Button size="sm" onClick={async () => { await api('/v1/session', undefined, 'DELETE'); window.location.reload() }}>退出</Button>
              </Setting>
            </Sheet>
            <div style={{ marginTop: 18 }}>
              <h3 className="set-sub" style={{ marginBottom: 8 }}>训练数据样本</h3>
              <TrainingData />
            </div>
          </Group>
        )}

        {activeTab === 'data' && (
          <Group
            id="settings-mcp"
            title="本地 MCP 钥匙"
            note="给 Claude Code、Codex CLI 等本机工具一把按隐私抽屉限定范围的钥匙。写入全部记成历史版本，随时可撤回。"
          >
            <McpKeysSettings />
          </Group>
        )}
      </div>
    </SettingsShell>
  )
}
