import { useState, type ReactNode } from 'react'
import { ArrowUpRight, BookOpen, Compass, Layers, Orbit, RotateCw, Scale } from 'lucide-react'
import type { PersonaEvidencePreview, PersonaMirror, PersonaView } from '../domain/persona'
import { formatDateTime } from '../domain/time'
import { APIError } from '../store/api'
import { useToast } from '../store/toast'
import { SideSheet } from './Overlay'
import { Button, Fold, Spinner, Tag } from './ui'

export interface PersonaLinks {
  onOpenMemory?: (id: string) => void
  onOpenSource?: (id: string, version: number, excerpt: string) => void
}

function EvidenceSheet({ items, timeZone, onClose, onOpenMemory, onOpenSource }: PersonaLinks & {
  items: PersonaEvidencePreview[]
  timeZone: string
  onClose: () => void
}) {
  return (
    <SideSheet title="原文依据" onClose={onClose}>
      <div className="stack persona-evidence">
        {items.map(({ alias, title, connector, at, excerpt, ref, current }) => (
          <article className="stack-sm" key={alias}>
            <div className="row">
              <Tag tone="info">{alias}</Tag>
              <h3>{title || (ref.kind === 'claim' ? '记忆' : '来源')}</h3>
            </div>
            {current ? (
              <>
                <div className="row small muted">
                  {connector}
                  {at && <time dateTime={at}>{formatDateTime(at, timeZone)}</time>}
                </div>
                <blockquote>{excerpt}</blockquote>
                {ref.id && ref.kind === 'claim' && onOpenMemory && (
                  <Button size="sm" icon={<ArrowUpRight size={14} />} onClick={() => { onClose(); onOpenMemory(ref.id) }}>打开记忆</Button>
                )}
                {ref.id && ref.kind === 'source' && onOpenSource && (
                  <Button size="sm" icon={<ArrowUpRight size={14} />} onClick={() => { onClose(); onOpenSource(ref.id, ref.version, excerpt) }}>打开来源</Button>
                )}
              </>
            ) : <p className="muted">这条依据已失效，请重新计算画像。</p>}
          </article>
        ))}
      </div>
    </SideSheet>
  )
}

function Detail({ label, value }: { label: string; value: string }) {
  return value ? <p className="persona-detail"><strong>{label}</strong>{value}</p> : null
}

function Insights({ mirror, citations }: { mirror: PersonaMirror; citations: (aliases: string[]) => ReactNode }) {
  const { coreMotifs, personaVsCore: facets, statedVsRevealed, relationalGravity: relations, recentArc: arc, workingAdviceForTeam } = mirror
  const hasRelations = relations.statedIdeal || relations.actualAttraction || relations.boundaryRules || relations.keyPeoplePatterns
  const hasArc = arc.currentMoodAndMomentum || arc.rising.length > 0 || arc.cooling.length > 0
  return (
    <>
      <div className="persona-grid">
        {coreMotifs.length > 0 && (
          <section>
            <h3><Compass size={16} />跨领域核心母题</h3>
            {coreMotifs.map((item, i) => (
              <div className="stack-sm" key={i}>
                <h4>{item.title}</h4>
                <p>{item.insight}</p>
                {citations(item.evidence)}
              </div>
            ))}
          </section>
        )}
        {(facets.publicMask || facets.innerCore || facets.protectiveLogic) && (
          <section>
            <h3><Layers size={16} />外显盔甲 vs 内核底色</h3>
            <div className="stack-sm">
              <Detail label="外显呈现" value={facets.publicMask} />
              <Detail label="深夜内核" value={facets.innerCore} />
              <Detail label="保护机制" value={facets.protectiveLogic} />
              {citations(facets.evidence)}
            </div>
          </section>
        )}
        {statedVsRevealed.length > 0 && (
          <section>
            <h3><Scale size={16} />言行反差与心理阻抗</h3>
            {statedVsRevealed.map((item, i) => (
              <div className="stack-sm" key={i}>
                <div className="row">
                  <h4>{item.title}</h4>
                  {item.kind === 'implicit_love'
                    ? <Tag tone="success">隐性真爱 / 口嫌体正直</Tag>
                    : <Tag tone="warning">心理阻抗 / 未动 Flag</Tag>}
                </div>
                <Detail label="口头表达" value={item.statedSide} />
                <Detail label="真实投入" value={item.revealedSide} />
                <Detail label="深层解读" value={item.psychologicalRead} />
                {citations(item.evidence)}
              </div>
            ))}
          </section>
        )}
        {(hasRelations || hasArc) && (
          <section>
            <h3><Orbit size={16} />关系模式与近期心境</h3>
            {hasRelations && (
              <div className="stack-sm">
                <Detail label="理想关系" value={relations.statedIdeal} />
                <Detail label="实际吸引" value={relations.actualAttraction} />
                <Detail label="相处边界" value={relations.boundaryRules} />
                <Detail label="重要关系" value={relations.keyPeoplePatterns} />
                {citations(relations.evidence)}
              </div>
            )}
            {hasArc && (
              <div className="stack-sm">
                <Detail label="近期心境" value={arc.currentMoodAndMomentum} />
                {arc.rising.length > 0 && <div className="row small">升温{arc.rising.map((s, i) => <Tag tone="warning" key={i}>{s}</Tag>)}</div>}
                {arc.cooling.length > 0 && <div className="row small">降温{arc.cooling.map((s, i) => <Tag tone="info" key={i}>{s}</Tag>)}</div>}
                {citations(arc.evidence)}
              </div>
            )}
          </section>
        )}
      </div>
      {workingAdviceForTeam.length > 0 && (
        <Fold title="双脑协作建议" summary={`${workingAdviceForTeam.length} 条`}>
          <ul className="stack-sm persona-advice">{workingAdviceForTeam.map((s, i) => <li key={i}>{s}</li>)}</ul>
        </Fold>
      )}
    </>
  )
}

function refreshProblem(error: unknown) {
  if (error instanceof APIError) {
    if (error.status === 409) return '画像正在生成中，请稍后再试。'
    if (error.status === 429) return '画像生成已达频率上限，请稍后再试。'
    if (error.status === 503) return '暂无可用模型，请在「设置」中检查模型配置。'
    return error.message
  }
  return '画像生成失败，请检查网络后重试。'
}

export function PersonaPanel({ view, timeZone, refresh, refreshing, ...links }: PersonaLinks & {
  view: PersonaView
  timeZone: string
  refresh: () => Promise<void>
  refreshing: boolean
}) {
  const toast = useToast()
  const [selected, setSelected] = useState<string | null>(null)
  const { stats, evidence, stale, builtAt, model } = view
  const mirror = view.ready ? view.mirror : undefined
  const previews = new Set(evidence.map((item) => item.alias))
  const shown = selected === 'all' ? evidence : evidence.filter((item) => item.alias === selected)
  const citations = (aliases: string[]) => {
    const available = [...new Set(aliases)].filter((alias) => previews.has(alias))
    return available.length > 0 && (
      <div className="row persona-citations">
        {available.map((alias) => (
          <button type="button" key={alias} aria-haspopup="dialog" onClick={() => setSelected(alias)}>{alias}</button>
        ))}
      </div>
    )
  }

  return (
    <div className="persona-panel">
      <div className="persona-banner">
        <div className="row small muted">
          {stale && <Tag tone="warning">记忆已变化，画像待更新</Tag>}
          {builtAt && <time dateTime={builtAt}>生成于 {formatDateTime(builtAt, timeZone)}</time>}
          {model && <span>{model}</span>}
        </div>
        <p className="persona-headline">{mirror?.headline || (stale ? '重新计算，查看基于当前记忆的画像。' : '从记忆和来源中梳理反复出现的偏好、关系与近期变化。')}</p>
        <div className="persona-meta">
          <div className="row small muted">
            <span>{stats.claims || stats.sources
              ? `${stats.claims} 条记忆 · ${stats.sources} 份来源 · ${Object.keys(stats.byConnector).length} 个渠道`
              : `${stats.totalCount} 条可用记录`}</span>
            {!!stats.omittedRows && <span>另有 {stats.omittedRows} 条未纳入</span>}
          </div>
          <div className="row">
            {mirror && evidence.length > 0 && (
              <Button size="sm" variant="quiet" icon={<BookOpen size={14} />} aria-haspopup="dialog" onClick={() => setSelected('all')}>查看原文依据</Button>
            )}
            <Button
              size="sm"
              variant={mirror ? 'default' : 'primary'}
              disabled={refreshing}
              icon={refreshing ? <Spinner /> : <RotateCw size={14} />}
              onClick={() => void refresh().catch((error: unknown) => toast.show(refreshProblem(error)))}
            >
              {refreshing ? '生成中…' : mirror || stale ? '立即重算' : '生成深层画像'}
            </Button>
          </div>
        </div>
      </div>
      {mirror && <Insights mirror={mirror} citations={citations} />}
      {mirror && shown.length > 0 && <EvidenceSheet items={shown} timeZone={timeZone} onClose={() => setSelected(null)} {...links} />}
    </div>
  )
}
