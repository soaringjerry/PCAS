import { useCallback, useEffect, useState } from 'react'
import { Link } from 'react-router'
import { ArrowUpRight, LocateFixed, MapPin, Pencil, Plus, Send, Sparkles, Trash2 } from 'lucide-react'
import type { GeofenceEntry, ProactiveSuggestion, SignalTimeline } from '../../domain/inputs'
import { formatTimestamp } from '../../domain/time'
import { api } from '../../store/api'
import { useStore } from '../../store/context'
import { useToast } from '../../store/toast'
import { ConfirmModal, Modal, SideSheet } from '../Overlay'
import { Button, Spinner, Tag } from '../ui'

const SIGNAL_LABELS: Record<string, string> = {
  location: '位置到达',
  calendar: '日历同步',
  screen: '屏幕摘要',
  spend: '消费记录',
  mood: '状态快记',
  audio_session: '语音备忘',
  activity: '活动轨迹',
}

/**
 * Single-purpose Sensors & Geofences Drawer (?panel=sensors).
 * Voice memo has moved directly onto the Secretary composer where it belongs.
 */
export function SensorsDrawer({ onChanged, onClose }: { onChanged?: () => void; onClose: () => void }) {
  const tz = useStore().state.settings.timezone ?? 'UTC'
  const toast = useToast()
  const [loading, setLoading] = useState(true)
  const [geofences, setGeofences] = useState<GeofenceEntry[]>([])
  const [suggestions, setSuggestions] = useState<ProactiveSuggestion[]>([])
  const [signals, setSignals] = useState<SignalTimeline | null>(null)
  const [busy, setBusy] = useState(false)

  // Add geofence
  const [adding, setAdding] = useState(false)
  const [geoName, setGeoName] = useState('')
  const [geoLat, setGeoLat] = useState('')
  const [geoLng, setGeoLng] = useState('')
  const [geoRadius, setGeoRadius] = useState('180')
  const [geoAddr, setGeoAddr] = useState('')

  // Edit / Delete geofence
  const [editGeo, setEditGeo] = useState<GeofenceEntry | null>(null)
  const [editName, setEditName] = useState('')
  const [editLat, setEditLat] = useState('')
  const [editLng, setEditLng] = useState('')
  const [editRadius, setEditRadius] = useState('180')
  const [editAddr, setEditAddr] = useState('')
  const [deleteGeo, setDeleteGeo] = useState<GeofenceEntry | null>(null)

  // Quick 0-token note
  const [noteText, setNoteText] = useState('')

  const loadData = useCallback(async () => {
    const [gRes, sugRes, sRes] = await Promise.allSettled([
      api<{ items: GeofenceEntry[] }>('/v1/places/geofences'),
      api<{ items?: ProactiveSuggestion[] }>('/v1/workspace/suggestions?status=active'),
      api<SignalTimeline>('/v1/signals?limit=12'),
    ])
    if (gRes.status === 'fulfilled' && Array.isArray(gRes.value?.items)) setGeofences(gRes.value.items)
    if (sugRes.status === 'fulfilled' && Array.isArray(sugRes.value?.items)) setSuggestions(sugRes.value.items)
    if (sRes.status === 'fulfilled' && sRes.value) setSignals(sRes.value)
    setLoading(false)
  }, [])

  useEffect(() => {
    let alive = true
    Promise.allSettled([
      api<{ items: GeofenceEntry[] }>('/v1/places/geofences'),
      api<{ items?: ProactiveSuggestion[] }>('/v1/workspace/suggestions?status=active'),
      api<SignalTimeline>('/v1/signals?limit=12'),
    ]).then(([gRes, sugRes, sRes]) => {
      if (!alive) return
      if (gRes.status === 'fulfilled' && Array.isArray(gRes.value?.items)) setGeofences(gRes.value.items)
      if (sugRes.status === 'fulfilled' && Array.isArray(sugRes.value?.items)) setSuggestions(sugRes.value.items)
      if (sRes.status === 'fulfilled' && sRes.value) setSignals(sRes.value)
      setLoading(false)
    })
    return () => {
      alive = false
    }
  }, [])

  const fillCurrentGPS = (setterLat: (v: string) => void, setterLng: (v: string) => void) => {
    if (!navigator.geolocation) {
      toast.show('当前浏览器不支持地理定位')
      return
    }
    navigator.geolocation.getCurrentPosition(
      (pos) => {
        setterLat(pos.coords.latitude.toFixed(6))
        setterLng(pos.coords.longitude.toFixed(6))
        toast.show('已填入当前位置坐标')
      },
      () => toast.show('无法获取当前定位，请检查浏览器定位权限'),
      { timeout: 8000 },
    )
  }

  const saveGeofence = async () => {
    const lat = Number(geoLat)
    const lng = Number(geoLng)
    if (!geoName.trim() || Number.isNaN(lat) || Number.isNaN(lng)) {
      toast.show('请填写地点名称与经纬度')
      return
    }
    setBusy(true)
    try {
      await api('/v1/places/geofences', {
        name: geoName.trim(),
        lat,
        lng,
        radiusM: Number(geoRadius) || 180,
        address: geoAddr.trim(),
      })
      setGeoName('')
      setGeoLat('')
      setGeoLng('')
      setGeoAddr('')
      setAdding(false)
      toast.show('已保存常用地点围栏')
      await loadData()
      onChanged?.()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '保存地点失败')
    } finally {
      setBusy(false)
    }
  }

  const openEdit = (g: GeofenceEntry) => {
    setEditGeo(g)
    setEditName(g.name)
    setEditLat(String(g.lat))
    setEditLng(String(g.lng))
    setEditRadius(String(g.radiusM || 180))
    setEditAddr(g.address || '')
  }

  const saveEdit = async () => {
    if (!editGeo) return
    const lat = Number(editLat)
    const lng = Number(editLng)
    if (!editName.trim() || Number.isNaN(lat) || Number.isNaN(lng)) {
      toast.show('请填写有效的地点名称和坐标')
      return
    }
    setBusy(true)
    try {
      await api('/v1/places/geofences', {
        entityId: editGeo.entityId,
        name: editName.trim(),
        lat,
        lng,
        radiusM: Number(editRadius) || 180,
        address: editAddr.trim(),
      })
      setEditGeo(null)
      toast.show('已更新地点围栏')
      await loadData()
      onChanged?.()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '更新围栏失败')
    } finally {
      setBusy(false)
    }
  }

  const confirmDelete = async () => {
    if (!deleteGeo) return
    const target = deleteGeo
    setDeleteGeo(null)
    setBusy(true)
    try {
      await api(`/v1/places/geofences/${encodeURIComponent(target.entityId)}`, undefined, 'DELETE')
      toast.show(`已删除「${target.name}」`)
      await loadData()
      onChanged?.()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '删除失败')
    } finally {
      setBusy(false)
    }
  }

  const testArrival = async (g: GeofenceEntry) => {
    setBusy(true)
    try {
      await api('/v1/signals', {
        kind: 'location',
        payload: { lat: g.lat, lng: g.lng, source: 'manual-test' },
      })
      toast.show(`已触发一次「${g.name}」到达测试`)
      await loadData()
      onChanged?.()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '测试失败')
    } finally {
      setBusy(false)
    }
  }

  const dismissSuggestion = async (id: string) => {
    try {
      await api(`/v1/workspace/suggestions/${encodeURIComponent(id)}/dismiss`, {}, 'POST')
      setSuggestions((prev) => prev.filter((s) => s.id !== id))
      toast.show('已忽略该建议')
      onChanged?.()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '操作失败')
    }
  }

  const sendNote = async () => {
    if (!noteText.trim()) return
    setBusy(true)
    try {
      await api('/v1/signals', { kind: 'mood', payload: { note: noteText.trim() } })
      setNoteText('')
      toast.show('已记下当前状态')
      await loadData()
      onChanged?.()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '记录状态失败')
    } finally {
      setBusy(false)
    }
  }

  return (
    <>
      <SideSheet
        title="随身感知与常用地点"
        top={<span className="tiny muted">常用地点围栏与 0-LLM 状态信号记录</span>}
        onClose={onClose}
      >
        {loading ? (
          <div className="row muted small"><Spinner /> 正在加载地点与信号…</div>
        ) : (
          <div className="stack">
            {/* 0. Active arrival / proactive suggestions */}
            {suggestions.length > 0 && (
              <section className="stack-sm" aria-label="当前主动到达建议">
                <strong className="small">当前主动建议（{suggestions.length}）</strong>
                {suggestions.map((s) => {
                  const target = s.projectId ? `/t/${s.projectId}` : s.taskId ? `/t/${s.taskId}` : ''
                  return (
                    <div key={s.id} className="in-sug-row">
                      <Sparkles size={15} className="muted" aria-hidden="true" />
                      <div className="grow" style={{ minWidth: 0 }}>
                        <strong className="small">{s.title}</strong>
                        {s.reason && <div className="tiny muted">{s.reason}</div>}
                      </div>
                      <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                        {target && (
                          <Link className="btn btn-primary btn-sm" to={target} onClick={onClose}>
                            前往 <ArrowUpRight size={12} />
                          </Link>
                        )}
                        <Button size="sm" variant="quiet" onClick={() => void dismissSuggestion(s.id)}>
                          忽略
                        </Button>
                      </div>
                    </div>
                  )
                })}
              </section>
            )}

            {/* 1. Geofences */}
            <section className="stack-sm">
              <div className="spread">
                <strong className="small">常用地点（{geofences.length}）</strong>
                <Button size="sm" variant="quiet" icon={<Plus size={13} />} onClick={() => setAdding((v) => !v)}>
                  {adding ? '收起' : '添加地点'}
                </Button>
              </div>

              {adding && (
                <div className="in-subpanel stack-sm">
                  <div className="hub-form-grid">
                    <label className="field">
                      <span className="tiny muted">地点名称</span>
                      <input className="input" placeholder="例如：主图书馆 / 公司" value={geoName} onChange={(e) => setGeoName(e.target.value)} />
                    </label>
                    <label className="field">
                      <span className="tiny muted">半径（米）</span>
                      <input className="input" value={geoRadius} onChange={(e) => setGeoRadius(e.target.value)} />
                    </label>
                    <label className="field">
                      <span className="tiny muted">纬度 Lat</span>
                      <input className="input" placeholder="-33.9173" value={geoLat} onChange={(e) => setGeoLat(e.target.value)} />
                    </label>
                    <label className="field">
                      <span className="tiny muted">经度 Lng</span>
                      <input className="input" placeholder="151.2313" value={geoLng} onChange={(e) => setGeoLng(e.target.value)} />
                    </label>
                    <label className="field">
                      <span className="tiny muted">地址备注（可选）</span>
                      <input className="input" value={geoAddr} onChange={(e) => setGeoAddr(e.target.value)} />
                    </label>
                  </div>
                  <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
                    <Button size="sm" variant="quiet" icon={<LocateFixed size={13} />} onClick={() => fillCurrentGPS(setGeoLat, setGeoLng)}>
                      使用当前定位
                    </Button>
                    <Button size="sm" variant="primary" disabled={busy} onClick={() => void saveGeofence()}>
                      保存地点
                    </Button>
                  </div>
                </div>
              )}

              {geofences.length === 0 ? (
                <p className="small muted">还没有常用地点。添好后，通过 Telegram 定位或手机信号到达时会自动提醒相关项目。</p>
              ) : (
                <div className="in-conn-list">
                  {geofences.map((g) => (
                    <div key={g.entityId} className="in-conn-row">
                      <div className="grow" style={{ minWidth: 0 }}>
                        <div className="row" style={{ gap: 6 }}>
                          <MapPin size={14} className="muted" />
                          <strong>{g.name}</strong>
                          <span className="tiny muted">半径 {g.radiusM}m</span>
                        </div>
                        <div className="tiny muted" style={{ marginTop: 2 }}>
                          {g.lat.toFixed(4)}, {g.lng.toFixed(4)}
                          {g.address ? ` · ${g.address}` : ''}
                        </div>
                      </div>
                      <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                        <Button size="sm" variant="quiet" disabled={busy} onClick={() => void testArrival(g)}>
                          测试一下
                        </Button>
                        <Button size="sm" variant="quiet" disabled={busy} onClick={() => openEdit(g)} aria-label={`编辑 ${g.name}`}>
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
            </section>

            {/* 2. Quick signal & recent 12 timeline */}
            <section className="stack-sm">
              <strong className="small">最近信号</strong>
              <form
                className="row"
                style={{ gap: 8 }}
                onSubmit={(e) => {
                  e.preventDefault()
                  void sendNote()
                }}
              >
                <input
                  className="input grow"
                  placeholder="记一条此刻状态（不消耗模型额度）…"
                  value={noteText}
                  onChange={(e) => setNoteText(e.target.value)}
                />
                <Button size="sm" type="submit" disabled={busy || !noteText.trim()} icon={<Send size={13} />}>
                  记下
                </Button>
              </form>

              {!signals || signals.items.length === 0 ? (
                <p className="small muted">还没有状态信号记录。</p>
              ) : (
                <div className="in-event-list">
                  {signals.items.slice(0, 12).map((sig) => (
                    <div key={sig.id} className="in-event-row">
                      <Tag>{SIGNAL_LABELS[sig.kind] ?? sig.kind}</Tag>
                      <div className="grow" style={{ minWidth: 0 }}>
                        <div className="small">
                          {sig.placeName ||
                            (typeof sig.payload?.note === 'string' ? sig.payload.note : '') ||
                            (sig.kind === 'audio_session' ? '语音记录' : '信号记录')}
                        </div>
                        <div className="tiny muted">{formatTimestamp(sig.occurredAt, tz)}</div>
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </section>
          </div>
        )}
      </SideSheet>

      {editGeo && (
        <Modal
          title={`编辑地点 · ${editGeo.name}`}
          onClose={() => setEditGeo(null)}
          onSubmit={() => void saveEdit()}
          actions={
            <>
              <Button type="button" variant="quiet" onClick={() => fillCurrentGPS(setEditLat, setEditLng)}>
                <LocateFixed size={13} /> 当前定位
              </Button>
              <Button type="button" variant="quiet" onClick={() => setEditGeo(null)}>取消</Button>
              <Button type="submit" variant="primary" disabled={busy}>保存</Button>
            </>
          }
        >
          <div className="hub-form-grid">
            <label className="field">
              <span className="tiny muted">地点名称</span>
              <input className="input" value={editName} onChange={(e) => setEditName(e.target.value)} />
            </label>
            <label className="field">
              <span className="tiny muted">半径（米）</span>
              <input className="input" value={editRadius} onChange={(e) => setEditRadius(e.target.value)} />
            </label>
            <label className="field">
              <span className="tiny muted">纬度 Lat</span>
              <input className="input" value={editLat} onChange={(e) => setEditLat(e.target.value)} />
            </label>
            <label className="field">
              <span className="tiny muted">经度 Lng</span>
              <input className="input" value={editLng} onChange={(e) => setEditLng(e.target.value)} />
            </label>
            <label className="field">
              <span className="tiny muted">地址备注</span>
              <input className="input" value={editAddr} onChange={(e) => setEditAddr(e.target.value)} />
            </label>
          </div>
        </Modal>
      )}

      {deleteGeo && (
        <ConfirmModal
          title={`删除「${deleteGeo.name}」？`}
          confirm="确认删除"
          cancel="保留"
          onConfirm={confirmDelete}
          onClose={() => setDeleteGeo(null)}
        >
          <p className="small muted" style={{ margin: 0 }}>
            删除后不再触发该地点的到达提示；历史记忆与信号记录保留。
          </p>
        </ConfirmModal>
      )}
    </>
  )
}
