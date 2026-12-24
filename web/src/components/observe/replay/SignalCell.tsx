import type { ContextStep } from './contextTimeline'
import { LockKeyhole } from 'lucide-react'
import type { Caption } from './skyLayout'
import type { KeyboardEvent } from 'react'
import { estimateTextWidth } from '../../graph/layout'
import { truncateName } from './memoryMap'
import { canvasLabel, type JevVerdict, type ReplayNode } from './types'
import { DecisionIcon } from './SignalKey'
import { routeLabel, type RetrievalRoute } from './retrieval'
import { verdictText } from './signal'

type CellProps = {
  p: { x: number; y: number }
  r: number
  id: string
  label: string
  sub?: string
  age: number
  muted?: boolean
  above?: boolean
  node?: ReplayNode
  pick: (key: string) => void
  selected?: boolean
  kind?: 'input' | 'memory' | 'hub' | 'agent' | 'block' | 'note'
  small: boolean
  caption?: Caption
  labelScale?: number
  onPeek?: (id: string) => void
  peek?: boolean
  review?: string
  context?: ContextStep
  track?: string
  inputLayer?: string
  delivery?: string
  related?: boolean
  evidence?: boolean
  extra?: string
  route?: RetrievalRoute
  verdict?: JevVerdict
  captionId?: string
  captionLabel?: string
  opacity?: number
  nodeKey?: string
  mapMatch?: string
  match?: boolean
}

export function Cell({
  p,
  r,
  id,
  label,
  sub,
  age,
  muted,
  above,
  node,
  pick,
  selected,
  kind = 'memory',
  small,
  caption,
  labelScale = 1,
  onPeek,
  peek,
  review,
  delivery,
  context,
  track,
  inputLayer,
  related,
  evidence,
  extra,
  route,
  verdict,
  captionId,
  captionLabel,
  nodeKey,
  opacity = 1,
  match,
  mapMatch,
}: CellProps) {
  const emphasis = Math.min(1.55, Math.sqrt(labelScale))
  const background =
    labelScale > 1 &&
    kind === 'memory' &&
    !related &&
    !peek &&
    !match &&
    !evidence &&
    !verdict &&
    delivery !== 'sent' &&
    route === 'reference'
  const size = (background ? r * (track === 'context_dependency' ? 0.48 : 0.76) : r) * (small ? 0.79 : 1) * emphasis
  const hub = kind === 'hub',
    agent = kind === 'agent'
  const radius = agent
    ? (small ? 10 : 11) * (labelScale > 1 ? Math.min(labelScale, 2.7) : 1)
    : size * (muted ? 0.58 : 0.71)
  const reading = kind === 'memory'
  const width = reading
    ? labelScale > 1
      ? Math.min(130, (caption?.width ?? 130) / labelScale)
      : 150
    : agent
      ? 148
      : small
        ? 116
        : 140
  const action = (key: string) => ({
    tabIndex: 0,
    role: 'button',
    onClick: () => pick(key),
    onKeyDown: (e: KeyboardEvent) => {
      if (e.key === 'Enter' || e.key === ' ') {
        e.preventDefault()
        e.stopPropagation()
        pick(key)
      }
    },
  })
  const alias = node?.alias
  const titleText = reading && match && alias && !label.startsWith(alias) ? alias + ' · ' + label : label
  const info = reading && node?.preview !== label ? node?.preview?.replace(/\s+/g, ' ').trim() : ''
  const first = info && match ? truncateName(info, width, 12) : ''
  const lines = first ? [first] : []
  const desc = reading && match && node?.score != null ? (sub ? ' · ' : '得分 ') + node.score.toFixed(2) : ''
  const footer = (sub || '') + desc
  const title = caption
    ? (caption.y - p.y - caption.height / 2) / labelScale + 14
    : above
      ? -radius - 14 - (footer ? 18 : 0) - (extra ? 16 : 0) - lines.length * 16
      : radius + (small ? 18 : 23)
  const shift = caption ? caption.x - p.x : 0
  const labelWidth = caption ? caption.width / labelScale : width
  const end = title + 18 + lines.length * 16
  const hot = age >= 0 && age < 1 && !muted
  const mark = agent ? String(node?.attrs?.round ?? '') : ''
  const origin = route && routeLabel[route]
  const toolTip = [label, origin, alias, info, verdict && 'JEV ' + verdictText(verdict), sub]
    .filter(Boolean)
    .join(' · ')
  const stem =
    caption &&
    !hub &&
    Math.hypot(
      Math.max(0, Math.abs(shift) - caption.width / 2),
      Math.max(0, Math.abs(caption.y - p.y) - caption.height / 2),
    ) > (hub ? 32 : 23)
  const data = kind === 'memory' ? node?.id : nodeKey
  const footLabel = truncateName(footer, width - (verdict ? 16 : 0), small ? 11 : 12)
  const tone = node?.memorySource === 'tool' ? 'source' : (route ?? (agent ? 'agent' : kind))
  return (
    <g
      transform={'translate(' + p.x + ' ' + p.y + ')'}
      className={'sn-cell ' + kind + (muted ? ' faded' : '')}
      data-spot={node?.id}
      data-peek={peek || undefined}
      onPointerEnter={onPeek && node ? () => onPeek(node.id) : undefined}
      onPointerLeave={onPeek ? () => onPeek('') : undefined}
      onFocus={onPeek && node ? () => onPeek(node.id) : undefined}
      onBlur={onPeek ? () => onPeek('') : undefined}
      data-route={tone}
      data-track={track}
      data-verdict={verdict}
      data-review-path={review}
      data-delivery={delivery}
      data-context-action={context?.action}
      data-context-source={context?.source}
      data-context-reason={context?.reason}
      data-input-layer={inputLayer}
      data-owner-private={node?.ownerVisible || undefined}
      data-background={background || undefined}
      data-related={related || undefined}
      data-source-hit={evidence || undefined}
      data-found={match}
      data-match={kind === 'memory' ? (mapMatch ?? 'call') : undefined}
      opacity={opacity}
    >
      {stem && (
        <line
          pointerEvents="none"
          x1="0"
          y1="0"
          x2={shift}
          y2={caption.y - p.y}
          stroke="currentColor"
          opacity=".38"
          strokeWidth=".9"
        />
      )}
      <g
        {...(node ? action(node.id) : {})}
        className={selected ? 'is-focused' : ''}
        data-node-id={data}
        aria-label={node ? (data ? '节点：' : '查看') + canvasLabel(node) : undefined}
        aria-description={
          [origin, info, verdict && 'JEV ' + verdictText(verdict), sub].filter(Boolean).join('，') || undefined
        }
        aria-pressed={node ? !!selected : undefined}
      >
        <title>{toolTip}</title>
        <g pointerEvents="none">
          {delivery === 'sent' && (
            <circle
              className="sn-admitted-ring"
              stroke="var(--sn-input)"
              strokeWidth={2}
              fill="var(--bg)"
              r={radius + (labelScale > 1 ? 6 : 4)}
            />
          )}
          {evidence && (
            <circle
              className="sn-source-halo"
              strokeWidth={2.25}
              stroke="var(--sn-agent)"
              fill="none"
              r={radius + (delivery === 'sent' ? 8 : 5)}
            />
          )}
          {hub && <circle r={size * 3.3} fill={'url(#' + id + 'wash)'} />}
          {hot && (
            <circle
              className="sn-pulse"
              r={radius + 3 + age * size * 1.95}
              stroke="currentColor"
              strokeWidth={1.5}
              fill="none"
              opacity={0.66 * (1 - age)}
            />
          )}
          <circle className="sn-focus" r={radius + 5} fill="none" stroke="currentColor" strokeWidth={1.5} />
          {kind === 'block' ? (
            <>
              <circle r={13} fill="var(--red)" stroke="var(--bg)" strokeWidth={2} />
              <LockKeyhole x={-7} y={-7} width={14} height={14} stroke="white" strokeWidth={2.4} />
            </>
          ) : agent ? (
            <>
              <rect
                className="sn-orb"
                x={-radius}
                y={-radius}
                width={2 * radius}
                height={2 * radius}
                rx={radius * 0.35}
                fill="currentColor"
                stroke="var(--bg)"
                strokeWidth={3}
                paintOrder="stroke fill"
              />
              <text className="sn-number" transform={'scale(' + radius / 11 + ')'} y={4}>
                {mark}
              </text>
            </>
          ) : route === 'hop' || muted || track === 'summary_anchor' || track === 'plan_entity' ? (
            <rect
              className="sn-orb"
              x={-radius}
              y={-radius}
              width={2 * radius}
              height={2 * radius}
              transform={muted || route === 'hop' ? 'rotate(45)' : undefined}
              rx={radius * 0.28}
              fill="currentColor"
              stroke="var(--bg)"
              strokeWidth={2.5}
              paintOrder="stroke fill"
            />
          ) : (
            <circle
              className="sn-orb"
              r={radius}
              fill={hub ? 'url(#' + id + 'core)' : tone === 'reference' ? 'var(--bg)' : 'currentColor'}
              stroke={tone === 'reference' ? 'currentColor' : 'var(--bg)'}
              strokeWidth={hub ? 4 : 2.3}
              paintOrder="stroke fill"
            />
          )}
          {hub && <circle r={radius} fill={'url(#' + id + 'light)'} />}
        </g>
        <circle r={Math.max(22, size + 4, Math.min(34, labelScale * (small ? 16 : 11)))} fill="transparent" />
      </g>
      {(caption || !onPeek) && (
        <g className="sn-label" transform={'translate(' + shift + ' 0) scale(' + labelScale + ')'}>
          <g onClick={node ? () => pick(node.id) : undefined} aria-hidden="true">
            <rect
              x={-labelWidth / 2}
              width={labelWidth}
              y={title - 14}
              height={18 + 16 * lines.length}
              fill="transparent"
            />
            <text className="sn-title" y={title}>
              {truncateName(titleText, width, reading ? 14 : small ? 13 : 16)}
            </text>
            {lines.map((line, i) => (
              <text key={i} y={title + 16 * (1 + i)} className="sn-excerpt">
                {line}
              </text>
            ))}
          </g>
          {footer && (
            <g
              {...(captionId ? action(captionId) : node ? { onClick: () => pick(node.id) } : {})}
              className="sn-decision"
              data-node-id={captionId}
              aria-label={captionLabel ?? footer + ' ' + label}
            >
              <rect fill="transparent" x={-labelWidth * 0.5} y={end - 13} width={labelWidth} height={18} />
              {verdict && (
                <DecisionIcon
                  verdict={verdict}
                  x={-8 - estimateTextWidth(footLabel, small ? 11 : 12) / 2}
                  y={end - 11}
                />
              )}
              <text x={verdict ? 8 : 0} y={end}>
                {footLabel}
              </text>
            </g>
          )}
          {extra && (
            <text className="sn-extra" y={end + 16} onClick={() => node && pick(node.id)}>
              {truncateName(extra, width, 12)}
            </text>
          )}
        </g>
      )}
    </g>
  )
}
