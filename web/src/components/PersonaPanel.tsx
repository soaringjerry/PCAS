import { useState, type ReactNode } from 'react'
import { ArrowUpRight, BookOpen, Compass, Layers, Orbit, RotateCw, Scale, TrendingUp } from 'lucide-react'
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

const INLINE_CITE_RE = /[[【［]\s*(E\d+(?:\s*[,，、/;\s]\s*E\d+)*)\s*[\]】］]/g

function renderCitedText(text: string, previews: Set<string>, onSelect: (alias: string) => void): ReactNode {
  if (!text || !INLINE_CITE_RE.test(text)) return text
  INLINE_CITE_RE.lastIndex = 0
  const parts: ReactNode[] = []
  let last = 0
  let m: RegExpExecArray | null
  while ((m = INLINE_CITE_RE.exec(text))) {
    if (m.index > last) {
      parts.push(text.slice(last, m.index))
    }
    const aliases = [...new Set(m[1].match(/E\d+/g) ?? [])].filter((a) => previews.has(a))
    for (const alias of aliases) {
      parts.push(
        <button
          type="button"
          key={`${m.index}-${alias}`}
          className="persona-inline-cite"
          aria-haspopup="dialog"
          onClick={() => onSelect(alias)}
        >
          {alias}
        </button>,
      )
    }
    last = m.index + m[0].length
  }
  if (last < text.length) parts.push(text.slice(last))
  return parts
}

function Detail({ label, value, renderText }: { label: string; value: string; renderText: (s: string) => ReactNode }) {
  return value ? <p className="persona-detail"><strong>{label}</strong>{renderText(value)}</p> : null
}

function Insights({
  mirror,
  citations,
  renderText,
}: {
  mirror: PersonaMirror
  citations: (aliases: string[]) => ReactNode
  renderText: (s: string) => ReactNode
}) {
  const { coreMotifs, personaVsCore: facets, statedVsRevealed, relationalGravity: relations, recentArc: arc, workingAdviceForTeam } = mirror
  const hasRelations = relations.statedIdeal || relations.actualAttraction || relations.boundaryRules || relations.keyPeoplePatterns
  const hasArc = arc.currentMoodAndMomentum || arc.rising.length > 0 || arc.cooling.length > 0
  return (
    <>
      <div className="persona-grid">
        {coreMotifs.length > 0 && (
          <section>
            <h3><Compass size={16} />反复出现的驱动力</h3>
            {coreMotifs.map((item, i) => (
              <div className="stack-sm" key={i}>
                <h4>{renderText(item.title)}</h4>
                <p>{renderText(item.insight)}</p>
                {citations(item.evidence)}
              </div>
            ))}
          </section>
        )}
        {(facets.publicMask || facets.innerCore || facets.protectiveLogic) && (
          <section>
            <h3><Layers size={16} />外显气场与内在底色</h3>
            <div className="stack-sm">
              <Detail label="对外风格" value={facets.publicMask} renderText={renderText} />
              <Detail label="私下状态" value={facets.innerCore} renderText={renderText} />
              <Detail label="守护的边界" value={facets.protectiveLogic} renderText={renderText} />
              {citations(facets.evidence)}
            </div>
          </section>
        )}
        {statedVsRevealed.length > 0 && (
          <section>
            <h3><Scale size={16} />言行反差与真实投入</h3>
            {statedVsRevealed.map((item, i) => (
              <div className="stack-sm" key={i}>
                <div className="row">
                  <h4>{renderText(item.title)}</h4>
                  {item.kind === 'implicit_love'
                    ? <Tag tone="success">藏不住的偏爱</Tag>
                    : <Tag tone="warning">卡住的一步</Tag>}
                </div>
                <Detail label="他的说法" value={item.statedSide} renderText={renderText} />
                <Detail label="实际行动" value={item.revealedSide} renderText={renderText} />
                <Detail label="背后原因" value={item.psychologicalRead} renderText={renderText} />
                {citations(item.evidence)}
              </div>
            ))}
          </section>
        )}
        {hasRelations && (
          <section>
            <h3><Orbit size={16} />重要关系与相处边界</h3>
            <div className="stack-sm">
              <Detail label="交往标准" value={relations.statedIdeal} renderText={renderText} />
              <Detail label="吸引他的特质" value={relations.actualAttraction} renderText={renderText} />
              <Detail label="相处边界" value={relations.boundaryRules} renderText={renderText} />
              <Detail label="身边的人" value={relations.keyPeoplePatterns} renderText={renderText} />
              {citations(relations.evidence)}
            </div>
          </section>
        )}
        {hasArc && (
          <section>
            <h3><TrendingUp size={16} />近期重心与变化</h3>
            <div className="stack-sm">
              {arc.currentMoodAndMomentum && <p>{renderText(arc.currentMoodAndMomentum)}</p>}
              {arc.rising.length > 0 && <div className="row small">升温{arc.rising.map((s, i) => <Tag tone="warning" key={i}>{s}</Tag>)}</div>}
              {arc.cooling.length > 0 && <div className="row small">降温{arc.cooling.map((s, i) => <Tag tone="info" key={i}>{s}</Tag>)}</div>}
              {citations(arc.evidence)}
            </div>
          </section>
        )}
      </div>
      {workingAdviceForTeam.length > 0 && (
        <Fold title="双脑协作建议" summary={`${workingAdviceForTeam.length} 条`}>
          <ul className="stack-sm persona-advice">{workingAdviceForTeam.map((s, i) => <li key={i}>{renderText(s)}</li>)}</ul>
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

  const renderText = (s: string) => renderCitedText(s, previews, setSelected)

  return (
    <div className="persona-panel">
      <div className="persona-banner">
        <div className="row small muted">
          {stale && <Tag tone="warning">记忆已变化，画像待更新</Tag>}
          {builtAt && <time dateTime={builtAt}>生成于 {formatDateTime(builtAt, timeZone)}</time>}
          {model && <span>{model}</span>}
        </div>
        <p className="persona-headline">{mirror?.headline ? renderText(mirror.headline) : (stale ? '重新计算，查看基于当前记忆的画像。' : '从记忆和来源中梳理反复出现的偏好、关系与近期变化。')}</p>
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
      {mirror && <Insights mirror={mirror} citations={citations} renderText={renderText} />}
      {mirror && shown.length > 0 && <EvidenceSheet items={shown} timeZone={timeZone} onClose={() => setSelected(null)} {...links} />}
    </div>
  )
}
