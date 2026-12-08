import { useEffect, useState } from 'react'
import { Link } from 'react-router'
import {
  CheckCircle2,
  Clock,
  FileSearch,
  Lightbulb,
  MapPin,
  PackageCheck,
  RotateCcw,
  Truck,
  Users,
} from 'lucide-react'
import { formatHitPct, formatYuan, type TaskDossier } from '../domain/team'
import { formatAgo } from '../domain/time'
import { api } from '../store/api'
import { useStore } from '../store/context'
import { useToast } from '../store/toast'
import { CallPayloadSheet } from './observe/CallPayloadSheet'
import { RoleBadge } from './RoleBadge'

/** Six-Element Case File ("时间 · 地点 · 人物 · 起因 · 经过 · 结果") for any
 *  task, project, or idea on /t/:id. */
export function TaskDossierCard({ itemId }: { itemId: string }) {
  const { state, undo } = useStore()
  const toast = useToast()
  const tz = state.settings.timezone ?? 'UTC'
  const [dossier, setDossier] = useState<TaskDossier | null>(null)
  const [payloadCallId, setPayloadCallId] = useState('')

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
  }, [itemId, state.revision])

  if (!dossier) return null

  const undoLatest = async () => {
    if (!dossier.outcome.undoableActionId) return
    const ok = await undo(dossier.outcome.undoableActionId)
    if (ok) {
      toast.show('已撤销最近一次变更')
    }
  }

  return (
    <>
      <section className="dossier-card" aria-label="任务六要素案卷">
        <div className="dossier-head">
          <div className="dossier-title">
            <PackageCheck size={16} />
            <span>六要素案卷</span>
            <span className="muted" style={{ fontWeight: 400, fontSize: 12 }}>
              时间 · 地点 · 人物 · 起因 · 经过 · 结果
            </span>
          </div>
          <div className="row" style={{ gap: 8 }}>
            {dossier.shopkeeper && <RoleBadge role={dossier.shopkeeper} showTitle />}
            {dossier.outcome.undoableActionId && (
              <button type="button" className="order-foot-btn danger" onClick={() => void undoLatest()}>
                <RotateCcw size={12} style={{ verticalAlign: '-2px', marginRight: 3 }} />
                撤销最近改动
              </button>
            )}
          </div>
        </div>

        {/* Row 1: When · Where · Who */}
        <div className="dossier-meta-grid">
          <div className="dossier-cell">
            <div className="dossier-cell-label">
              <Clock size={12} /> 时间
              {dossier.when.overdue && <span className="health-pill critical">已超期</span>}
              {!dossier.when.overdue && dossier.when.urgent && <span className="health-pill busy">尽快</span>}
            </div>
            <div className="dossier-cell-value">{dossier.when.summary}</div>
          </div>

          <div className="dossier-cell">
            <div className="dossier-cell-label"><MapPin size={12} /> 地点</div>
            <div className="dossier-cell-value">
              {dossier.where.shopId && dossier.where.shopId !== dossier.itemId ? (
                <>
                  门店：
                  <Link to={`/t/${dossier.where.shopId}`} style={{ color: 'var(--blue)', fontWeight: 600 }}>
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

          <div className="dossier-cell">
            <div className="dossier-cell-label"><Users size={12} /> 人物与经手团队</div>
            <div className="dossier-cell-value">
              {dossier.who.realPeople.length > 0 && (
                <div style={{ marginBottom: 5 }}>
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

        {/* Row 2: Origin -> Journey -> Outcome */}
        <div className="dossier-story">
          <div className="dossier-story-block">
            <div className="dossier-story-head"><Lightbulb size={13} /> 起因</div>
            <div className="dossier-cell-value">{dossier.origin.summary}</div>
            {(dossier.origin.turnQuestion || dossier.origin.excerpt) && (
              <blockquote className="dossier-quote" style={{ marginTop: 6 }}>
                {dossier.origin.turnQuestion || dossier.origin.excerpt}
              </blockquote>
            )}
          </div>

          <div className="dossier-story-block">
            <div className="dossier-story-head">
              <Truck size={13} /> 经过（全程物流轨迹 · {dossier.journey.length} 步）
            </div>
            {dossier.journey.length === 0 ? (
              <div className="small muted">刚建好案卷，向前台交代下一步后轨迹会实时记在这里。</div>
            ) : (
              <ol className="dossier-timeline">
                {dossier.journey.slice(-8).map((st, idx) => {
                  const hitPct =
                    st.inputTokens && st.inputTokens > 0 && st.cachedInputTokens
                      ? (st.cachedInputTokens * 100) / st.inputTokens
                      : 0
                  return (
                    <li key={idx} className={`dossier-step ${st.status}`}>
                      <div className="dossier-step-line">
                        {st.role && <RoleBadge role={st.role} compact />}
                        <strong>{st.title}</strong>
                        {st.detail && <span className="muted">{st.detail}</span>}
                        {hitPct > 0 && <span className="order-cache-pill">缓存 {formatHitPct(hitPct)}</span>}
                        {st.cost ? <span className="muted">{formatYuan(st.cost)}</span> : null}
                        <span className="muted" style={{ fontSize: 11 }}>{formatAgo(st.at, tz)}</span>
                        {st.callId && st.hasPayload && (
                          <button
                            type="button"
                            className="order-foot-btn"
                            onClick={() => setPayloadCallId(st.callId!)}
                          >
                            <FileSearch size={11} style={{ verticalAlign: '-1px', marginRight: 2 }} />
                            看包裹
                          </button>
                        )}
                      </div>
                    </li>
                  )
                })}
              </ol>
            )}
          </div>

          <div className="dossier-story-block">
            <div className="dossier-story-head">
              <CheckCircle2 size={13} /> 结果 · <span className="order-status-pill delivered">{dossier.outcome.statusLabel}</span>
            </div>
            <div className="dossier-cell-value">{dossier.outcome.summary}</div>
            {dossier.outcome.handoverBlockers && (
              <div className="small" style={{ color: 'var(--orange)', marginTop: 4 }}>
                当前卡点：{dossier.outcome.handoverBlockers}
              </div>
            )}
            {dossier.outcome.handoverNext && (
              <div className="small" style={{ color: 'var(--blue)', marginTop: 4 }}>
                下一步：{dossier.outcome.handoverNext}
              </div>
            )}
            {dossier.outcome.documents.length > 0 && (
              <div className="small muted" style={{ marginTop: 5 }}>
                交付文档：{dossier.outcome.documents.map((d) => `《${d.title}》v${d.version}`).join('、')}
              </div>
            )}
          </div>
        </div>
      </section>

      {payloadCallId && <CallPayloadSheet callId={payloadCallId} onClose={() => setPayloadCallId('')} />}
    </>
  )
}
