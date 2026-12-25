import { useEffect, useState } from 'react'
import { AlertTriangle, CalendarDays, MapPin, Upload } from 'lucide-react'
import type { CalendarView } from '../../domain/inputs'
import { formatTimestamp } from '../../domain/time'
import { api } from '../../store/api'
import { useStore } from '../../store/context'
import { useShell } from '../../store/shell'
import { SideSheet } from '../Overlay'
import { Button, Spinner, Switch, Tag } from '../ui'
import type { GoogleConnectionState } from './useGoogleConnection'

const CALENDAR_WINDOWS = [14, 30, 60] as const

/** Single-purpose Calendar & Multi-Calendar Selection Drawer (?panel=calendar). */
export function CalendarDrawer({
  gm,
  onClose,
}: {
  gm: GoogleConnectionState
  onClose: () => void
}) {
  const tz = useStore().state.settings.timezone ?? 'UTC'
  const { openImport } = useShell()
  const [days, setDays] = useState<number>(14)
  const [calendar, setCalendar] = useState<CalendarView | null>(null)
  const [loading, setLoading] = useState(true)

  useEffect(() => {
    let alive = true
    api<CalendarView>(`/v1/workspace/calendar?days=${days}`)
      .then((res) => {
        if (alive) {
          setCalendar(res)
          setLoading(false)
        }
      })
      .catch(() => {
        if (alive) setLoading(false)
      })
    return () => {
      alive = false
    }
  }, [days])

  const isGoogleConnected = Boolean(gm.google?.connected)
  const { gSyncCal, loadGoogleCalendars } = gm
  useEffect(() => {
    if (isGoogleConnected && gSyncCal) {
      void loadGoogleCalendars()
    }
  }, [isGoogleConnected, gSyncCal, loadGoogleCalendars])

  return (
    <SideSheet
      title="日历与冲突"
      top={
        <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
          <div className="in-chip-row" role="group" aria-label="日历时间窗口">
            {CALENDAR_WINDOWS.map((d) => (
              <button
                key={d}
                type="button"
                className={`in-chip${days === d ? ' active' : ''}`}
                onClick={() => {
                  setLoading(true)
                  setDays(d)
                }}
              >
                {d} 天
              </button>
            ))}
          </div>
          <Button
            size="sm"
            variant="quiet"
            icon={<Upload size={12} />}
            onClick={() => {
              onClose()
              openImport()
            }}
          >
            导入 .ics
          </Button>
        </div>
      }
      onClose={onClose}
    >
      <div className="stack">
        {/* Google Multi-Calendar picker consolidated right here */}
        {gm.google?.connected && (
          <div className="in-subpanel stack-sm">
            <div className="spread" style={{ gap: 8 }}>
              <div className="row" style={{ gap: 8 }}>
                <Switch
                  label="同步 Google 日历"
                  checked={gm.gSyncCal}
                  onChange={(v) => void gm.updateGooglePref({ syncCalendar: v })}
                />
                <strong className="small">同步 Google 日历</strong>
              </div>
              {gm.gSyncCal && gm.gCalendars && gm.gCalendars.length > 0 && (
                <Button
                  size="sm"
                  variant="primary"
                  disabled={gm.gCalLoading}
                  onClick={() => void gm.updateGooglePref({ calendarIds: gm.gSelectedCalIds })}
                >
                  保存日历选择
                </Button>
              )}
            </div>
            {gm.gSyncCal && (
              gm.gCalLoading ? (
                <div className="row muted tiny"><Spinner /> 正在获取 Google 日历列表…</div>
              ) : gm.gCalendars && gm.gCalendars.length > 0 ? (
                <div className="in-cal-grid">
                  {gm.gCalendars.map((cal) => (
                    <label key={cal.id} className="in-cal-check">
                      <input
                        type="checkbox"
                        checked={gm.gSelectedCalIds.includes(cal.id)}
                        onChange={() => gm.toggleCalendarChoice(cal.id)}
                      />
                      <span className="small grow">
                        {cal.summary}
                        {cal.primary ? '（主日历）' : ''}
                      </span>
                    </label>
                  ))}
                </div>
              ) : (
                <p className="tiny muted" style={{ margin: 0 }}>未读取到可选日历，请确认已授予 Google Calendar 只读权限。</p>
              )
            )}
          </div>
        )}

        {/* Conflicts */}
        {calendar && calendar.conflicts.length > 0 && (
          <div className="stack-sm">
            <div className="small"><strong>发现 {calendar.conflicts.length} 处日程重叠</strong></div>
            {calendar.conflicts.map((c) => (
              <div key={c.id} className="in-conflict-alert">
                <AlertTriangle size={15} />
                <div>
                  <strong>{c.summary}</strong>
                  <div className="tiny muted">
                    {formatTimestamp(c.overlapStart, tz)} – {formatTimestamp(c.overlapEnd, tz)}
                  </div>
                </div>
              </div>
            ))}
          </div>
        )}

        {/* Events */}
        <div className="stack-sm">
          <div className="small"><strong>未来 {days} 天日程</strong></div>
          {loading ? (
            <div className="row muted small"><Spinner /> 正在加载日程…</div>
          ) : !calendar || calendar.events.length === 0 ? (
            <p className="small muted">未来 {days} 天暂无已同步的日历事件。添加 ICS 订阅或开启 Google 日历同步即可看到。</p>
          ) : (
            <div className="in-event-list">
              {calendar.events.map((ev) => (
                <div key={ev.id} className="in-event-row">
                  <CalendarDays size={14} className="muted" style={{ flex: 'none', marginTop: 2 }} />
                  <div className="grow" style={{ minWidth: 0 }}>
                    <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                      <strong>{ev.title}</strong>
                      {ev.allDay && <Tag>全天</Tag>}
                    </div>
                    <div className="tiny muted" style={{ marginTop: 2 }}>
                      {formatTimestamp(ev.startsAt, tz)}
                      {ev.location ? (
                        <>
                          {' · '}
                          <MapPin size={11} style={{ verticalAlign: '-1px' }} /> {ev.location}
                        </>
                      ) : ''}
                    </div>
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      </div>
    </SideSheet>
  )
}
