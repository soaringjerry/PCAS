import { useCallback, useEffect, useRef, useState } from 'react'
import { Link } from 'react-router'
import {
  AlertTriangle,
  ArrowUpRight,
  CalendarDays,
  LocateFixed,
  MapPin,
  Mic,
  MicOff,
  Pencil,
  Plus,
  Sparkles,
  Trash2,
} from 'lucide-react'
import type { CalendarView, GeofenceEntry, ProactiveSuggestion, SignalTimeline } from '../../domain/inputs'
import { formatTimestamp } from '../../domain/time'
import { api, apiUpload } from '../../store/api'
import { useStore } from '../../store/context'
import { useShell } from '../../store/shell'
import { useToast } from '../../store/toast'
import { ConfirmModal, Modal } from '../Overlay'
import { Button, Fold, Spinner, Tag } from '../ui'

const SIGNAL_LABELS: Record<string, string> = {
  location: '定位',
  calendar: '日历',
  mood: '状态备注',
  audio_session: '语音',
  activity: '活动',
  spend: '消费',
  screen: '屏幕',
}

const CALENDAR_WINDOWS = [14, 30, 60] as const

export function CalendarSensorsTab({ focusSection }: { focusSection?: 'calendar' | 'sensors' }) {
  const { state } = useStore()
  const { prefill } = useShell()
  const toast = useToast()
  const tz = state.settings.timezone ?? 'UTC'

  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState('')
  const [calendarDays, setCalendarDays] = useState<number>(14)
  const [calendar, setCalendar] = useState<CalendarView | null>(null)
  const [geofences, setGeofences] = useState<GeofenceEntry[]>([])
  const [suggestions, setSuggestions] = useState<ProactiveSuggestion[]>([])
  const [signals, setSignals] = useState<SignalTimeline | null>(null)

  // Add geofence form
  const [gName, setGName] = useState('')
  const [gLat, setGLat] = useState('')
  const [gLng, setGLng] = useState('')
  const [gRadius, setGRadius] = useState('200')
  const [gAddress, setGAddress] = useState('')
  const [locating, setLocating] = useState(false)
  const [busy, setBusy] = useState(false)

  // Edit / Delete geofence modal state
  const [editGeo, setEditGeo] = useState<GeofenceEntry | null>(null)
  const [egName, setEgName] = useState('')
  const [egAddress, setEgAddress] = useState('')
  const [egLat, setEgLat] = useState('')
  const [egLng, setEgLng] = useState('')
  const [egRadius, setEgRadius] = useState('200')
  const [deleteGeo, setDeleteGeo] = useState<GeofenceEntry | null>(null)

  // Quick mood / note signal
  const [noteText, setNoteText] = useState('')

  // Voice recording with GUARANTEED unmount cleanup so microphone hardware never leaks!
  const [recording, setRecording] = useState(false)
  const recorderRef = useRef<MediaRecorder | null>(null)
  const streamRef = useRef<MediaStream | null>(null)
  const chunksRef = useRef<Blob[]>([])
  const mountedRef = useRef(true)

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
      if (recorderRef.current && recorderRef.current.state !== 'inactive') {
        try {
          recorderRef.current.stop()
        } catch {
          // Ignore stop errors during unmount.
        }
      }
      if (streamRef.current) {
        streamRef.current.getTracks().forEach((t) => t.stop())
        streamRef.current = null
      }
    }
  }, [])

  const loadData = useCallback(async (daysOverride?: number) => {
    const days = daysOverride ?? calendarDays
    const [calRes, geoRes, sugRes, sigRes] = await Promise.allSettled([
      api<CalendarView>(`/v1/workspace/calendar?days=${days}`),
      api<{ items: GeofenceEntry[] }>('/v1/places/geofences'),
      api<{ items: ProactiveSuggestion[] }>('/v1/workspace/suggestions?status=active'),
      api<SignalTimeline>('/v1/signals?limit=30'),
    ])
    const errs: string[] = []
    if (calRes.status === 'fulfilled') setCalendar(calRes.value)
    else errs.push('日历')
    if (geoRes.status === 'fulfilled') setGeofences(geoRes.value.items ?? [])
    else errs.push('地理围栏')
    if (sugRes.status === 'fulfilled') setSuggestions(sugRes.value.items ?? [])
    else errs.push('主动建议')
    if (sigRes.status === 'fulfilled') setSignals(sigRes.value)
    else errs.push('信号时间轴')
    setLoadError(errs.length === 4 ? `无法读取 ${errs.join('、')} 数据` : '')
    setLoading(false)
  }, [calendarDays])

  useEffect(() => {
    let alive = true
    Promise.allSettled([
      api<CalendarView>(`/v1/workspace/calendar?days=${calendarDays}`),
      api<{ items: GeofenceEntry[] }>('/v1/places/geofences'),
      api<{ items: ProactiveSuggestion[] }>('/v1/workspace/suggestions?status=active'),
      api<SignalTimeline>('/v1/signals?limit=30'),
    ]).then(([calRes, geoRes, sugRes, sigRes]) => {
      if (!alive) return
      const errs: string[] = []
      if (calRes.status === 'fulfilled') setCalendar(calRes.value)
      else errs.push('日历')
      if (geoRes.status === 'fulfilled') setGeofences(geoRes.value.items ?? [])
      else errs.push('地理围栏')
      if (sugRes.status === 'fulfilled') setSuggestions(sugRes.value.items ?? [])
      else errs.push('主动建议')
      if (sigRes.status === 'fulfilled') setSignals(sigRes.value)
      else errs.push('信号时间轴')
      setLoadError(errs.length === 4 ? `无法读取 ${errs.join('、')} 数据` : '')
      setLoading(false)
    })
    return () => {
      alive = false
    }
  }, [calendarDays])

  const locateCurrentPosition = (target: 'add' | 'edit') => {
    if (!navigator.geolocation) {
      toast.show('当前浏览器不支持地理定位 API')
      return
    }
    setLocating(true)
    navigator.geolocation.getCurrentPosition(
      (pos) => {
        setLocating(false)
        const lat = pos.coords.latitude.toFixed(6)
        const lng = pos.coords.longitude.toFixed(6)
        if (target === 'add') {
          setGLat(lat)
          setGLng(lng)
        } else {
          setEgLat(lat)
          setEgLng(lng)
        }
        toast.show(`已填入当前位置坐标 (${lat}, ${lng})`)
      },
      (err) => {
        setLocating(false)
        toast.show(`获取定位失败：${err.message || '请检查浏览器定位权限'}`)
      },
      { enableHighAccuracy: true, timeout: 10000 },
    )
  }

  const simulateArrival = async (g: GeofenceEntry) => {
    setBusy(true)
    try {
      const res = await api<{ newSuggestions?: ProactiveSuggestion[] }>('/v1/signals', {
        kind: 'location',
        payload: { lat: g.lat, lng: g.lng, source: 'simulate' },
      })
      toast.show(
        res.newSuggestions?.length
          ? `已到达「${g.name}」，生成 ${res.newSuggestions.length} 条场景建议`
          : `已记录到达「${g.name}」（0 Token）`,
      )
      await loadData()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '模拟到达失败')
    } finally {
      setBusy(false)
    }
  }

  const addGeofence = async () => {
    const lat = Number(gLat)
    const lng = Number(gLng)
    if (!gName.trim() || Number.isNaN(lat) || Number.isNaN(lng)) {
      toast.show('请填写地点名称及有效的经纬度')
      return
    }
    setBusy(true)
    try {
      await api('/v1/places/geofences', {
        name: gName.trim(),
        lat,
        lng,
        radiusM: Number(gRadius) || 200,
        address: gAddress.trim(),
      })
      setGName('')
      setGLat('')
      setGLng('')
      setGAddress('')
      toast.show('已保存常用地点围栏')
      await loadData()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '保存围栏失败')
    } finally {
      setBusy(false)
    }
  }

  const openEditGeofence = (g: GeofenceEntry) => {
    setEditGeo(g)
    setEgName(g.name)
    setEgAddress(g.address ?? '')
    setEgLat(String(g.lat))
    setEgLng(String(g.lng))
    setEgRadius(String(g.radiusM || 200))
  }

  const saveEditGeofence = async () => {
    if (!editGeo) return
    const lat = Number(egLat)
    const lng = Number(egLng)
    if (!egName.trim() || Number.isNaN(lat) || Number.isNaN(lng)) {
      toast.show('请填写有效的地点名称与经纬度')
      return
    }
    setBusy(true)
    try {
      await api('/v1/places/geofences', {
        entityId: editGeo.entityId,
        name: egName.trim(),
        lat,
        lng,
        radiusM: Number(egRadius) || 200,
        address: egAddress.trim(),
      })
      toast.show(`已更新围栏「${egName.trim()}」`)
      setEditGeo(null)
      await loadData()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '更新围栏失败')
    } finally {
      setBusy(false)
    }
  }

  const confirmDeleteGeofence = async () => {
    if (!deleteGeo) return
    const target = deleteGeo
    setDeleteGeo(null)
    setBusy(true)
    try {
      await api(`/v1/places/geofences/${encodeURIComponent(target.entityId)}`, undefined, 'DELETE')
      toast.show(`已删除围栏「${target.name}」`)
      await loadData()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '删除围栏失败')
    } finally {
      setBusy(false)
    }
  }

  const sendNoteSignal = async () => {
    if (!noteText.trim()) return
    setBusy(true)
    try {
      await api('/v1/signals', {
        kind: 'mood',
        payload: { note: noteText.trim() },
      })
      setNoteText('')
      toast.show('已记下当前状态信号（0 Token）')
      await loadData()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '记录状态失败')
    } finally {
      setBusy(false)
    }
  }

  const dismissSuggestion = async (id: string) => {
    try {
      await api(`/v1/workspace/suggestions/${id}/dismiss`, undefined, 'POST')
      setSuggestions((prev) => prev.filter((s) => s.id !== id))
      toast.show('已忽略该建议')
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '操作失败')
    }
  }

  const toggleVoice = async () => {
    if (recording) {
      recorderRef.current?.stop()
      setRecording(false)
      return
    }
    if (!navigator.mediaDevices?.getUserMedia) {
      toast.show('当前浏览器不支持麦克风录音')
      return
    }
    try {
      const stream = await navigator.mediaDevices.getUserMedia({ audio: true })
      streamRef.current = stream
      const mr = new MediaRecorder(stream)
      chunksRef.current = []
      mr.ondataavailable = (ev) => {
        if (ev.data.size > 0) chunksRef.current.push(ev.data)
      }
      mr.onstop = async () => {
        stream.getTracks().forEach((t) => t.stop())
        streamRef.current = null
        if (!mountedRef.current || chunksRef.current.length === 0) return
        const blob = new Blob(chunksRef.current, { type: 'audio/webm' })
        try {
          await api('/v1/signals', { kind: 'audio_session', payload: { bytes: blob.size } })
          const fd = new FormData()
          fd.append('audio', blob, 'voice-memo.webm')
          const tr = await apiUpload<{ text?: string }>('/v1/workspace/transcribe', fd)
          if (tr.text) {
            // HallPage listens on 'desk' slot; using the exact same slot guarantees prefill lands in the secretary box!
            prefill('desk', tr.text)
            toast.show('语音已转写并填入首页秘书输入框', { link: { to: '/', label: '去大厅发送' } })
          } else {
            toast.show('已记录语音片段（未配置转写模型）')
          }
          if (mountedRef.current) await loadData()
        } catch (e) {
          if (mountedRef.current) toast.show(e instanceof Error ? e.message : '语音处理失败')
        }
      }
      recorderRef.current = mr
      mr.start()
      setRecording(true)
    } catch {
      toast.show('未能获取麦克风权限')
    }
  }

  if (loading && !calendar && geofences.length === 0) {
    return (
      <div className="mem-state" role="status">
        <Spinner /> 正在加载日历与感知上下文…
      </div>
    )
  }

  const calendarBlock = (
    <section className={`in-card${focusSection === 'calendar' ? ' in-card-featured' : ''}`} id="inputs-calendar-section">
      <div className="in-card-head">
        <div className="in-card-title">
          <span className="in-icon-badge"><CalendarDays size={17} /></span>
          <div>
            <h2>日历日程与冲突雷达（未来 {calendarDays} 天）</h2>
            <p className="small muted">外部日历事件（含周期重复展开）与 PCAS 定时待办/截止时间交叉比对，提前预警重叠。</p>
          </div>
        </div>
        <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
          <div className="in-chip-row" role="group" aria-label="日历时间窗口">
            {CALENDAR_WINDOWS.map((d) => (
              <button
                key={d}
                type="button"
                className={`in-chip${calendarDays === d ? ' active' : ''}`}
                onClick={() => setCalendarDays(d)}
              >
                {d} 天
              </button>
            ))}
          </div>
          {calendar && calendar.conflicts.length > 0 ? (
            <Tag tone="danger">{calendar.conflicts.length} 处冲突</Tag>
          ) : (
            <Tag tone="success">暂无冲突</Tag>
          )}
          <Link className="btn btn-quiet btn-sm" to="/inputs?tab=import">
            导入 .ics
          </Link>
        </div>
      </div>

      {calendar && calendar.conflicts.length > 0 && (
        <div className="in-conflict-list" role="alert">
          {calendar.conflicts.map((c) => (
            <div key={c.id} className="in-conflict-item">
              <AlertTriangle size={15} />
              <div className="grow">
                <strong>{c.summary}</strong>
                <div className="tiny muted">
                  重叠时段：{formatTimestamp(c.overlapStart, tz)} – {formatTimestamp(c.overlapEnd, tz)}
                </div>
              </div>
            </div>
          ))}
        </div>
      )}

      {calendar && calendar.events.length > 0 ? (
        <div className="in-event-list">
          {calendar.events.map((ev) => (
            <div key={ev.id} className="in-event-row">
              <div className="grow">
                <strong className="small">{ev.title}</strong>
                <div className="tiny muted">
                  {ev.allDay ? `${ev.startsAt.slice(0, 10)} 全天` : `${formatTimestamp(ev.startsAt, tz)} – ${formatTimestamp(ev.endsAt, tz)}`}
                  {ev.location ? ` · ${ev.location}` : ''}
                </div>
              </div>
              <Tag tone={ev.status === 'cancelled' ? 'neutral' : 'info'}>{ev.status === 'cancelled' ? '已取消' : '日程'}</Tag>
            </div>
          ))}
        </div>
      ) : (
        <p className="small muted" style={{ margin: '6px 0 0' }}>未来 {calendarDays} 天暂无外部日历事件。连接 Google 日历、订阅 ICS 或导入 `.ics` 文件后将自动呈现。</p>
      )}
    </section>
  )

  const sensorsBlock = (
    <section className={`in-card${focusSection === 'sensors' ? ' in-card-featured' : ''}`} id="inputs-sensors-section">
      <div className="in-card-head">
        <div className="in-card-title">
          <span className="in-icon-badge"><MapPin size={17} /></span>
          <div>
            <h2>随身感知、常用地点围栏与主动建议（0 Token）</h2>
            <p className="small muted">定位打卡与围栏匹配完全零模型开销，到达图书馆/办公室自动推送最该推进的任务。</p>
          </div>
        </div>
        <Button size="sm" variant={recording ? 'danger' : 'quiet'} onClick={() => void toggleVoice()}>
          {recording ? <><MicOff size={14} /> 停止录音</> : <><Mic size={14} /> 语音备忘</>}
        </Button>
      </div>

      {/* Active Proactive Suggestions */}
      {suggestions.length > 0 && (
        <div className="stack-sm" style={{ marginBottom: 14 }}>
          <span className="tiny muted"><strong>当前主动建议</strong></span>
          {suggestions.map((s) => (
            <div key={s.id} className="in-sug-row">
              <Sparkles size={15} />
              <div className="grow">
                <strong className="small">{s.title}</strong>
                <div className="tiny muted">{s.reason}</div>
              </div>
              <div className="row" style={{ gap: 6 }}>
                {s.projectId && (
                  <Link className="btn btn-primary btn-sm" to={`/t/${s.projectId}`}>
                    前往 <ArrowUpRight size={12} />
                  </Link>
                )}
                <Button size="sm" variant="quiet" onClick={() => void dismissSuggestion(s.id)}>忽略</Button>
              </div>
            </div>
          ))}
        </div>
      )}

      {/* Geofence Places */}
      <div className="stack-sm">
        <span className="tiny muted"><strong>常用地点围栏（{geofences.length}）</strong></span>
        {geofences.length === 0 ? (
          <p className="small muted" style={{ margin: 0 }}>暂无地理围栏。添加图书馆、学校、公司等坐标后即可触发到达建议。</p>
        ) : (
          <div className="in-geo-grid">
            {geofences.map((g) => (
              <div key={g.entityId} className="in-geo-card">
                <div className="grow" style={{ minWidth: 0 }}>
                  <strong>{g.name}</strong>
                  <div className="tiny muted">
                    {g.address ? `${g.address} · ` : ''}半径 {g.radiusM}m · ({g.lat.toFixed(4)}, {g.lng.toFixed(4)})
                  </div>
                </div>
                <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                  <Button size="sm" disabled={busy} onClick={() => void simulateArrival(g)}>
                    模拟到达
                  </Button>
                  <Button size="sm" variant="quiet" disabled={busy} onClick={() => openEditGeofence(g)} aria-label={`编辑 ${g.name}`}>
                    <Pencil size={12} />
                  </Button>
                  <Button size="sm" variant="quiet" disabled={busy} onClick={() => setDeleteGeo(g)} aria-label={`删除 ${g.name}`}>
                    <Trash2 size={12} />
                  </Button>
                </div>
              </div>
            ))}
          </div>
        )}

        <Fold title="添加常用地点围栏" summary="支持一键获取当前 GPS 定位或手动填写经纬度">
          <div className="hub-form-grid" style={{ paddingTop: 8 }}>
            <label className="field">
              <span className="tiny muted">地点名称</span>
              <input className="input" placeholder="例如：图书馆 / 实验室" value={gName} onChange={(e) => setGName(e.target.value)} />
            </label>
            <label className="field">
              <span className="tiny muted">地址备注（可选）</span>
              <input className="input" placeholder="Main Library" value={gAddress} onChange={(e) => setGAddress(e.target.value)} />
            </label>
            <label className="field">
              <span className="tiny muted">纬度 (Lat)</span>
              <input className="input" placeholder="-33.9173" value={gLat} onChange={(e) => setGLat(e.target.value)} />
            </label>
            <label className="field">
              <span className="tiny muted">经度 (Lng)</span>
              <input className="input" placeholder="151.2313" value={gLng} onChange={(e) => setGLng(e.target.value)} />
            </label>
            <label className="field">
              <span className="tiny muted">触发半径（米）</span>
              <input className="input" type="number" min={30} max={5000} value={gRadius} onChange={(e) => setGRadius(e.target.value)} />
            </label>
          </div>
          <div className="row" style={{ gap: 8, marginTop: 8, flexWrap: 'wrap' }}>
            <Button size="sm" variant="quiet" disabled={locating || busy} onClick={() => locateCurrentPosition('add')}>
              <LocateFixed size={14} /> {locating ? '定位中…' : '使用当前定位'}
            </Button>
            <Button size="sm" variant="primary" disabled={busy} onClick={() => void addGeofence()}>
              <Plus size={14} /> 保存地点围栏
            </Button>
          </div>
        </Fold>
      </div>

      {/* Quick mood / note signal + Timeline */}
      <div className="stack-sm" style={{ marginTop: 16 }}>
        <div className="in-query-row">
          <input
            className="input grow"
            placeholder="快速记一条当前状态 / 精力 / 环境信号（0 Token 入库）…"
            value={noteText}
            onChange={(e) => setNoteText(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') void sendNoteSignal()
            }}
          />
          <Button size="sm" disabled={busy || !noteText.trim()} onClick={() => void sendNoteSignal()}>记录信号</Button>
        </div>

        <h3 className="small" style={{ margin: '8px 0 0' }}>0-LLM 多模态信号时间轴（共 {signals?.total ?? 0} 条）</h3>
        {signals && signals.items.length > 0 ? (
          <div className="in-signal-list">
            {signals.items.slice(0, 12).map((sig) => (
              <div key={sig.id} className="in-signal-row">
                <Tag tone="neutral">{SIGNAL_LABELS[sig.kind] ?? sig.kind}</Tag>
                <span className="small grow">
                  {sig.placeName ? `到达「${sig.placeName}」` : typeof sig.payload?.note === 'string' ? sig.payload.note : JSON.stringify(sig.payload)}
                </span>
                <span className="tiny muted">{formatTimestamp(sig.occurredAt, tz)}</span>
              </div>
            ))}
          </div>
        ) : (
          <p className="tiny muted" style={{ margin: 0 }}>暂无随身信号记录。</p>
        )}
      </div>
    </section>
  )

  return (
    <div className="stack">
      {loadError && (
        <div className="callout" role="alert">
          <span>{loadError}</span>{' '}
          <Button size="sm" onClick={() => void loadData()}>重试</Button>
        </div>
      )}
      {focusSection === 'calendar' ? (
        <>
          {calendarBlock}
          {sensorsBlock}
        </>
      ) : (
        <>
          {sensorsBlock}
          {calendarBlock}
        </>
      )}

      {editGeo && (
        <Modal
          title={`编辑地点围栏 · ${editGeo.name}`}
          onClose={() => setEditGeo(null)}
          onSubmit={() => void saveEditGeofence()}
          actions={
            <>
              <Button variant="quiet" type="button" disabled={locating || busy} onClick={() => locateCurrentPosition('edit')}>
                <LocateFixed size={13} /> {locating ? '定位中…' : '使用当前定位'}
              </Button>
              <Button variant="quiet" type="button" onClick={() => setEditGeo(null)}>取消</Button>
              <Button variant="primary" type="submit" disabled={busy}>保存</Button>
            </>
          }
        >
          <div className="hub-form-grid">
            <label className="field">
              <span className="tiny muted">地点名称</span>
              <input className="input" value={egName} onChange={(e) => setEgName(e.target.value)} />
            </label>
            <label className="field">
              <span className="tiny muted">地址备注</span>
              <input className="input" value={egAddress} onChange={(e) => setEgAddress(e.target.value)} />
            </label>
            <label className="field">
              <span className="tiny muted">纬度 (Lat)</span>
              <input className="input" value={egLat} onChange={(e) => setEgLat(e.target.value)} />
            </label>
            <label className="field">
              <span className="tiny muted">经度 (Lng)</span>
              <input className="input" value={egLng} onChange={(e) => setEgLng(e.target.value)} />
            </label>
            <label className="field">
              <span className="tiny muted">触发半径（米）</span>
              <input className="input" type="number" min={30} max={5000} value={egRadius} onChange={(e) => setEgRadius(e.target.value)} />
            </label>
          </div>
        </Modal>
      )}

      {deleteGeo && (
        <ConfirmModal
          title={`删除围栏「${deleteGeo.name}」？`}
          confirm="确认删除"
          cancel="保留"
          onConfirm={confirmDeleteGeofence}
          onClose={() => setDeleteGeo(null)}
        >
          <p className="small muted" style={{ margin: 0 }}>
            将移除该地点的地理围栏坐标并停止触发到达建议；此前记录的定位历史与记忆保持不变。
          </p>
        </ConfirmModal>
      )}
    </div>
  )
}
