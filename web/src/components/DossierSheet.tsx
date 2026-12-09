import { useCallback, useEffect, useState } from 'react'
import { Link } from 'react-router'
import {
  ArrowUpRight,
  CheckCircle2,
  Clock,
  FileText,
  Lightbulb,
  MapPin,
  PackageCheck,
  Users,
} from 'lucide-react'
import type { TaskDossier } from '../domain/team'
import { formatAgo } from '../domain/time'
import { api } from '../store/api'
import { useStore } from '../store/context'
import { SideSheet } from './Overlay'
import { RoleBadge } from './RoleBadge'
import { SourceSheet } from './SourceSheet'

/**
 * Fetches an item's Six-Element Case File once per itemId (never re-polling on
 * every workspace revision), with an explicit `refresh` called when the drawer opens.
 */
export function useItemDossier(itemId: string) {
  const [dossier, setDossier] = useState<TaskDossier | null>(null)

  const refresh = useCallback(async () => {
    try {
      const res = await api<TaskDossier>(`/v1/workspace/items/${itemId}/dossier`)
      if (res?.when && res?.where && res?.who && res?.origin && res?.outcome) setDossier(res)
    } catch {
      // Optional enrichment.
    }
  }, [itemId])

  useEffect(() => {
    let alive = true
    api<TaskDossier>(`/v1/workspace/items/${itemId}/dossier`)
      .then((res) => {
        if (alive && res?.when && res?.where && res?.who && res?.origin && res?.outcome) setDossier(res)
      })
      .catch(() => {})
    return () => {
      alive = false
    }
  }, [itemId])

  return { dossier, refresh }
}

/**
 * Compact 1-line provenance strip in ThingPage's Header: shows where this item
 * came from (with clickable source opener when available) and a calm "案卷 ›"
 * trigger to open the full Six-Element Case File drawer on demand.
 */
export function OriginLine({
  dossier,
  onOpenDossier,
}: {
  dossier: TaskDossier | null
  onOpenDossier: () => void
}) {
  const [sourceOpen, setSourceOpen] = useState(false)
  if (!dossier) return null

  const originText = dossier.origin.turnQuestion || dossier.origin.excerpt || dossier.origin.summary
  const hasSource = Boolean(dossier.origin.sourceId)

  return (
    <div className="origin-line" role="region" aria-label="起因与案卷">
      <Lightbulb size={13} className="origin-line-icon" aria-hidden="true" />
      <span className="origin-line-copy">
        {hasSource ? (
          <button type="button" className="origin-source-btn" onClick={() => setSourceOpen(true)}>
            {originText}
          </button>
        ) : (
          <span>{originText}</span>
        )}
      </span>
      <span className="origin-line-end">
        {dossier.shopkeeper && <RoleBadge role={dossier.shopkeeper} compact />}
        <button type="button" className="origin-dossier-btn" onClick={onOpenDossier}>
          <FileText size={12} aria-hidden="true" />
          案卷 ›
        </button>
      </span>
      {sourceOpen && dossier.origin.sourceId && (
        <SourceSheet id={dossier.origin.sourceId} onClose={() => setSourceOpen(false)} />
      )}
    </div>
  )
}

/**
 * On-demand Six-Element Case File SideSheet ("时间 · 地点 · 人物 · 起因 · 经过 · 结果").
 * Strictly adheres to principles.md §5: exposes ZERO cost, cache hit %, or raw
 * payload inspectors — links directly to /observe when deeper call inspection is wanted.
 */
export function DossierSheet({
  dossier,
  isProject,
  onClose,
}: {
  dossier: TaskDossier
  isProject: boolean
  onClose: () => void
}) {
  const { state } = useStore()
  const tz = state.settings.timezone ?? 'UTC'
  const [sourceOpen, setSourceOpen] = useState(false)

  return (
    <>
      <SideSheet
        title="六要素案卷"
        onClose={onClose}
        top={
          <div className="row" style={{ gap: 8 }}>
            <span className="tiny muted">时间 · 地点 · 人物 · 起因 · 经过 · 结果</span>
            {dossier.shopkeeper && <RoleBadge role={dossier.shopkeeper} compact showTitle />}
          </div>
        }
      >
        <div className="stack">
          {/* 1. When · Where · Who */}
          <div className="dossier-sheet-grid">
            <div className="dossier-sheet-cell">
              <div className="dossier-cell-label">
                <Clock size={12} /> 时间
                {dossier.when.overdue && <span className="health-pill critical">已超期</span>}
                {!dossier.when.overdue && dossier.when.urgent && <span className="health-pill busy">尽快</span>}
              </div>
              <div className="dossier-cell-value">{dossier.when.summary}</div>
            </div>

            <div className="dossier-sheet-cell">
              <div className="dossier-cell-label">
                <MapPin size={12} /> 地点
              </div>
              <div className="dossier-cell-value">
                {dossier.where.shopId && dossier.where.shopId !== dossier.itemId ? (
                  <>
                    项目：
                    <Link to={`/t/${dossier.where.shopId}`} onClick={onClose} style={{ color: 'var(--blue)', fontWeight: 600 }}>
                      {dossier.where.shopName}
                    </Link>
                    {dossier.where.areaName ? `（${dossier.where.areaName}）` : ''}
                    {dossier.where.places.length > 0 ? ` · ${dossier.where.places.join('、')}` : ''}
                  </>
                ) : (
                  dossier.where.summary
                )}
              </div>
            </div>

            <div className="dossier-sheet-cell">
              <div className="dossier-cell-label">
                <Users size={12} /> 人物与经手团队
              </div>
              <div className="dossier-cell-value">
                {dossier.who.realPeople.length > 0 && (
                  <div style={{ marginBottom: 6 }}>
                    {dossier.who.realPeople.map((p, i) => (
                      <span key={i} style={{ marginRight: 8 }}>
                        <strong>{p.name}</strong>
                        <span className="muted">({p.relation})</span>
                      </span>
                    ))}
                  </div>
                )}
                <div className="order-roles-row">
                  {dossier.who.aiTeam.map((r) => (
                    <RoleBadge key={r.key} role={r} compact />
                  ))}
                </div>
              </div>
            </div>
          </div>

          {/* 2. Origin */}
          <section className="dossier-sheet-block">
            <div className="dossier-story-head">
              <Lightbulb size={13} /> 起因
            </div>
            <div className="dossier-cell-value">{dossier.origin.summary}</div>
            {(dossier.origin.turnQuestion || dossier.origin.excerpt) && (
              <blockquote className="dossier-quote" style={{ marginTop: 6 }}>
                {dossier.origin.turnQuestion || dossier.origin.excerpt}
              </blockquote>
            )}
            {dossier.origin.sourceId && (
              <div style={{ marginTop: 6 }}>
                <button type="button" className="link-btn small" onClick={() => setSourceOpen(true)}>
                  查看来源原文 ›
                </button>
              </div>
            )}
          </section>

          {/* 3. Journey (clean timeline, no cost/cache noise) */}
          <section className="dossier-sheet-block">
            <div className="dossier-story-head">
              <PackageCheck size={13} /> 经过（{dossier.journey.length} 步）
            </div>
            {dossier.journey.length === 0 ? (
              <div className="small muted">刚建好案卷，交代下一步后经过会记在这里。</div>
            ) : (
              <ol className="dossier-timeline">
                {dossier.journey.slice(-12).map((st, idx) => (
                  <li key={idx} className={`dossier-step ${st.status}`}>
                    <div className="dossier-step-line">
                      {st.role && <RoleBadge role={st.role} compact />}
                      <strong>{st.title}</strong>
                      {st.detail && <span className="muted">{st.detail}</span>}
                      <span className="muted" style={{ fontSize: 11 }}>{formatAgo(st.at, tz)}</span>
                      {st.callId && (
                        <Link
                          to={st.usageId ? `/observe?tab=usage&call=${encodeURIComponent(st.usageId)}` : '/observe?tab=orders'}
                          className="link-btn"
                          style={{ fontSize: 12 }}
                          onClick={onClose}
                        >
                          看调用内容
                          <ArrowUpRight size={11} aria-hidden="true" />
                        </Link>
                      )}
                    </div>
                  </li>
                ))}
              </ol>
            )}
          </section>

          {/* 4. Outcome (projects link to top StatusBlock; tasks/ideas show outcome directly) */}
          <section className="dossier-sheet-block">
            <div className="dossier-story-head">
              <CheckCircle2 size={13} /> 结果 · <span className="order-status-pill delivered">{dossier.outcome.statusLabel}</span>
            </div>
            {isProject ? (
              <p className="small muted" style={{ margin: 0 }}>
                项目最新结论、卡点与下一步已置顶展示在页面顶部「现状」区块中。
              </p>
            ) : (
              <div className="dossier-cell-value">{dossier.outcome.summary}</div>
            )}
            {dossier.outcome.documents.length > 0 && (
              <div className="row" style={{ gap: 6, flexWrap: 'wrap', marginTop: 8 }}>
                {dossier.outcome.documents.map((d) => (
                  <Link
                    key={d.id}
                    to={`/t/${dossier.itemId}?doc=${encodeURIComponent(d.id)}`}
                    className="order-foot-btn"
                    onClick={onClose}
                  >
                    📄 {d.title}（v{d.version}）
                  </Link>
                ))}
              </div>
            )}
          </section>
        </div>
      </SideSheet>

      {sourceOpen && dossier.origin.sourceId && (
        <SourceSheet id={dossier.origin.sourceId} onClose={() => setSourceOpen(false)} />
      )}
    </>
  )
}
