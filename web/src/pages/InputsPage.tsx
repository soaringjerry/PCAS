import { useCallback, useEffect, useState } from 'react'
import { Link, Navigate, useSearchParams } from 'react-router'
import { ArrowUpRight, CalendarDays, Compass, Radio, Sliders, Upload } from 'lucide-react'
import { CalendarSensorsTab } from '../components/inputs/CalendarSensorsTab'
import { ConnectionsTab } from '../components/inputs/ConnectionsTab'
import { ImportCenterTab } from '../components/inputs/ImportCenterTab'
import type { CalendarView, ConnectionItem, GeofenceEntry, GoogleStatusView } from '../domain/inputs'
import { api } from '../store/api'
import '../styles/inputs.css'

type InputsTab = 'connectors' | 'import' | 'sensors'

interface SummaryCounts {
  activeConnections: number
  googleConnected: boolean
  geofences: number
  conflicts: number
}

export function InputsPage() {
  const [params, setParams] = useSearchParams()
  const rawTab = params.get('tab') || 'connectors'

  const [summary, setSummary] = useState<SummaryCounts>({
    activeConnections: 0,
    googleConnected: false,
    geofences: 0,
    conflicts: 0,
  })

  const refreshSummary = useCallback(async () => {
    const [connRes, googleRes, geoRes, calRes] = await Promise.allSettled([
      api<ConnectionItem[]>('/v1/connectors'),
      api<GoogleStatusView>('/v1/connectors/google/status'),
      api<{ items: GeofenceEntry[] }>('/v1/places/geofences'),
      api<CalendarView>('/v1/workspace/calendar?days=14'),
    ])
    setSummary({
      activeConnections:
        connRes.status === 'fulfilled' && Array.isArray(connRes.value)
          ? connRes.value.filter((c) => c.enabled).length
          : 0,
      googleConnected: googleRes.status === 'fulfilled' && Boolean(googleRes.value?.connected),
      geofences: geoRes.status === 'fulfilled' ? (geoRes.value.items?.length ?? 0) : 0,
      conflicts: calRes.status === 'fulfilled' ? (calRes.value.conflicts?.length ?? 0) : 0,
    })
  }, [])

  useEffect(() => {
    if (rawTab === 'models') return
    let alive = true
    Promise.allSettled([
      api<ConnectionItem[]>('/v1/connectors'),
      api<GoogleStatusView>('/v1/connectors/google/status'),
      api<{ items: GeofenceEntry[] }>('/v1/places/geofences'),
      api<CalendarView>('/v1/workspace/calendar?days=14'),
    ]).then(([connRes, googleRes, geoRes, calRes]) => {
      if (!alive) return
      setSummary({
        activeConnections:
          connRes.status === 'fulfilled' && Array.isArray(connRes.value)
            ? connRes.value.filter((c) => c.enabled).length
            : 0,
        googleConnected: googleRes.status === 'fulfilled' && Boolean(googleRes.value?.connected),
        geofences: geoRes.status === 'fulfilled' ? (geoRes.value.items?.length ?? 0) : 0,
        conflicts: calRes.status === 'fulfilled' ? (calRes.value.conflicts?.length ?? 0) : 0,
      })
    })
    return () => {
      alive = false
    }
  }, [rawTab])

  // Model pool & auto-routing have been consolidated into Settings -> Models & Routing
  // so there is only ONE place to add and configure models across the entire app.
  if (rawTab === 'models') {
    return <Navigate to="/settings?tab=models" replace />
  }

  const activeTab: InputsTab =
    rawTab === 'import' ? 'import' : rawTab === 'sensors' || rawTab === 'calendar' ? 'sensors' : 'connectors'
  const focusSection: 'calendar' | 'sensors' = rawTab === 'calendar' ? 'calendar' : 'sensors'

  const switchTab = (next: InputsTab) => {
    setParams(
      (cur) => {
        const updated = new URLSearchParams(cur)
        if (next === 'connectors') updated.delete('tab')
        else updated.set('tab', next)
        return updated
      },
      { replace: true },
    )
  }

  const liveChannelTotal = summary.activeConnections + (summary.googleConnected ? 1 : 0)

  return (
    <main className="in-page">
      <header className="in-hero">
        <div className="in-hero-top">
          <div>
            <h1 className="in-hero-title">
              <Radio size={20} />
              接入中心
            </h1>
            <p className="in-hero-sub">
              统一把外部世界接入 PCAS：持续自动同步的通道在「实时连接」，一次性聊天/邮件/日历文件走「文件导入」，日程冲突与随身围栏在「日历与感知」。
            </p>
          </div>
          <Link className="btn btn-quiet btn-sm" to="/settings?tab=models">
            <Sliders size={13} /> 模型与路由设置 <ArrowUpRight size={13} />
          </Link>
        </div>

        <div className="in-kpi-strip" role="group" aria-label="接入状态概览">
          <button type="button" className="in-kpi" onClick={() => switchTab('connectors')}>
            <span className="in-kpi-val blue">{liveChannelTotal}</span>
            <span className="in-kpi-label">
              <Radio size={12} /> 活跃实时通道{summary.googleConnected ? '（含 Gmail）' : ''}
            </span>
          </button>
          <button type="button" className="in-kpi" onClick={() => switchTab('import')}>
            <span className="in-kpi-val purple">自动识别</span>
            <span className="in-kpi-label">
              <Upload size={12} /> ChatGPT / IM / 转录 / .eml / .ics
            </span>
          </button>
          <button type="button" className="in-kpi" onClick={() => switchTab('sensors')}>
            <span className={`in-kpi-val${summary.conflicts > 0 ? ' orange' : ' green'}`}>
              {summary.conflicts > 0 ? `${summary.conflicts} 处冲突` : `${summary.geofences} 个围栏`}
            </span>
            <span className="in-kpi-label">
              <CalendarDays size={12} /> 日历雷达与 0-LLM 随身感知
            </span>
          </button>
        </div>

        <div className="in-tabs" role="tablist" aria-label="接入中心分区">
          <button
            type="button"
            role="tab"
            aria-selected={activeTab === 'connectors'}
            className={`in-tab${activeTab === 'connectors' ? ' active' : ''}`}
            onClick={() => switchTab('connectors')}
          >
            <Radio size={14} />
            实时连接
            {liveChannelTotal > 0 && <span className="in-tab-badge">{liveChannelTotal}</span>}
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={activeTab === 'import'}
            className={`in-tab${activeTab === 'import' ? ' active' : ''}`}
            onClick={() => switchTab('import')}
          >
            <Upload size={14} />
            文件导入
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={activeTab === 'sensors'}
            className={`in-tab${activeTab === 'sensors' ? ' active' : ''}`}
            onClick={() => switchTab('sensors')}
          >
            <Compass size={14} />
            日历与感知
            {summary.conflicts > 0 && <span className="in-tab-badge warn">{summary.conflicts}</span>}
          </button>
        </div>
      </header>

      {activeTab === 'connectors' && <ConnectionsTab onSynced={() => void refreshSummary()} />}
      {activeTab === 'import' && <ImportCenterTab onImported={() => void refreshSummary()} />}
      {activeTab === 'sensors' && <CalendarSensorsTab focusSection={focusSection} />}
    </main>
  )
}
