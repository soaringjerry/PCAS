import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Link, useSearchParams } from 'react-router'
import { ArrowUpRight, Clock } from 'lucide-react'
import { NotifySettings, type NotifySummary } from '../components/NotifySettings'
import { TimezoneSettings } from '../components/TimezoneSettings'
import { ModelsRoutingHub } from '../components/settings/ModelsRoutingHub'
import { Select } from '../components/controls'
import { Button, Progress, SaveMark, Seg, Sheet, Switch, type SaveState } from '../components/ui'
import { spentToday } from '../domain/lines'
import { applyTheme, readTheme, type ThemeMode } from '../domain/theme'
import { clockTime } from '../domain/time'
import type { Agent } from '../domain/types'
import { api, downloadExport } from '../store/api'
import { useStore } from '../store/context'
import { useToast } from '../store/toast'
import '../styles/settings.css'

type SettingsTab = 'all' | 'general' | 'models' | 'data'

const VALID_TABS: Record<string, SettingsTab> = {
  all: 'all',
  general: 'general',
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

function useNow(): string {
  const [now, setNow] = useState(() => new Date().toISOString())
  useEffect(() => {
    const timer = window.setInterval(() => setNow(new Date().toISOString()), 30_000)
    return () => window.clearInterval(timer)
  }, [])
  return now
}

const money = (n: number) => `¥${Number.isInteger(n) ? n : n.toFixed(2)}`

/** Models that are switched on and configured. Configured is what the server reports; nobody has test-called them. */
function usable(agents: Agent[]) {
  return agents.filter((a) => a.enabled && a.available && a.channel !== 'manual')
}

/** The four things worth knowing before changing anything; each jumps to its group. */
function Overview({ notify, onJump }: { notify: NotifySummary | null; onJump: (targetTab: SettingsTab, sectionId: string) => void }) {
  const { state } = useStore()
  const s = state.settings
  const now = useNow()
  const models = usable(state.agents)
  const channels = [notify?.device && '这台设备', notify?.telegram && 'Telegram'].filter(Boolean)
  const spent = spentToday(state)

  const remind = !s.followUps
    ? { value: '事项提醒已停', warn: true }
    : !notify
      ? { value: '正在读取…', warn: false }
      : channels.length
        ? { value: `发到 ${channels.join('、')}`, warn: false }
        : { value: '还没有接收方式', warn: true }

  return (
    <div className="set-overview" role="group" aria-label="当前状态">
      <button type="button" className="set-tile" onClick={() => onJump('general', 'settings-time')}>
        <span className="k">时间</span>
        <span className="v">现在 {clockTime(now, s.timezone ?? 'UTC')}</span>
        <span className="d">{s.timezone ?? 'UTC'}</span>
      </button>
      <button type="button" className={`set-tile${remind.warn ? ' warn' : ''}`} onClick={() => onJump('general', 'settings-remind')}>
        <span className="k">提醒</span>
        <span className="v">{remind.value}</span>
        <span className="d">{remind.warn ? '点这里去处理' : s.followUps ? '事项到时间会提醒' : ''}</span>
      </button>
      <button type="button" className={`set-tile${models.length ? '' : ' warn'}`} onClick={() => onJump('models', 'settings-models')}>
        <span className="k">模型</span>
        <span className="v">{models.length ? `${models.length} 个已配置` : '还没有配置好的模型'}</span>
        <span className="d">{models.length ? models.map((a) => a.name).join('、') : '点这里去连接'}</span>
      </button>
      <button type="button" className={`set-tile${s.dailyBudget > 0 && spent >= s.dailyBudget ? ' warn' : ''}`} onClick={() => onJump('models', 'settings-models')}>
        <span className="k">今天的 API 预算</span>
        <span className="v">
          {money(spent)} <span className="of">/ {money(s.dailyBudget)}</span>
        </span>
        <Progress value={s.dailyBudget > 0 ? Math.min(1, spent / s.dailyBudget) : 0} />
      </button>
    </div>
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
  const [params, setParams] = useSearchParams()
  const rawTab = params.get('tab') || 'all'
  const activeTab: SettingsTab = VALID_TABS[rawTab] ?? 'all'

  const s = state.settings
  const [notify, setNotify] = useState<NotifySummary | null>(null)
  const [theme, setTheme] = useState<ThemeMode>(() => readTheme())
  const [cityMark, saveCity] = useSaving()
  const [reviewMark, saveReview] = useSaving()
  const waiting = state.candidates.filter((c) => c.state === 'pending').length
  const set = (patch: Partial<typeof s>) => dispatch({ type: 'updateSettings', patch })

  const changeTheme = (next: ThemeMode) => {
    setTheme(next)
    applyTheme(next)
  }

  const switchTab = (next: SettingsTab) => {
    setParams(
      (cur) => {
        const updated = new URLSearchParams(cur)
        if (next === 'all') updated.delete('tab')
        else updated.set('tab', next)
        return updated
      },
      { replace: true },
    )
  }

  const jumpTo = (targetTab: SettingsTab, sectionId: string) => {
    if (activeTab !== 'all' && activeTab !== targetTab) {
      switchTab(targetTab)
      window.setTimeout(() => {
        const el = document.getElementById(sectionId)
        el?.scrollIntoView({ block: 'start', behavior: 'smooth' })
        el?.querySelector<HTMLElement>('h2')?.focus({ preventScroll: true })
      }, 60)
      return
    }
    const section = document.getElementById(sectionId)
    section?.scrollIntoView({ block: 'start', behavior: 'smooth' })
    section?.querySelector<HTMLElement>('h2')?.focus({ preventScroll: true })
  }

  const showGeneral = activeTab === 'all' || activeTab === 'general'
  const showModels = activeTab === 'all' || activeTab === 'models'
  const showData = activeTab === 'all' || activeTab === 'data'

  return (
    <main className="page page-narrow settings">
      <div className="page-head">
        <h1>设置</h1>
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
      </div>

      <Overview notify={notify} onJump={jumpTo} />

      <nav className="set-nav" aria-label="设置分组导航">
        <Seg<SettingsTab>
          label="设置分区"
          value={activeTab}
          onChange={switchTab}
          items={[
            { value: 'all', label: '全部' },
            { value: 'general', label: '通用与提醒' },
            { value: 'models', label: '模型与路由' },
            { value: 'data', label: '数据与账号' },
          ]}
        />
      </nav>

      <div className="stack">
        {showGeneral && (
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

        {showModels && (
          <Group
            id="settings-models"
            title="模型和预算"
            note="全站唯一模型管理入口：订阅账号、按量计费 API、本地 Ollama / 第三方模型池与预算自动降级统一在此配置。"
          >
            <ModelsRoutingHub expandPool={activeTab === 'models'} />
          </Group>
        )}

        {showData && (
          <Group id="settings-data" title="数据与账号">
            <Sheet>
              {waiting > 0 && (
                <Setting title={`${waiting} 条读到了但拿不准`} now="可能是待办、想法，或一条关于你的记忆，等你定。">
                  <Link className="btn btn-primary btn-sm" to="/library?pending=1">
                    去知识库处理
                  </Link>
                </Setting>
              )}
              <Setting title="外部通道与文件导入" now="Gmail 授权、IMAP 邮箱、ICS 日历订阅、ChatGPT/IM 导入与随身围栏已统一收敛至接入中心。">
                <Link className="btn btn-quiet btn-sm" to="/inputs">
                  打开接入中心 <ArrowUpRight size={13} />
                </Link>
              </Setting>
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
          </Group>
        )}
      </div>
    </main>
  )
}
