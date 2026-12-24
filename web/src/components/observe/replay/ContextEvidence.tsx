import { contextActions, contextActors, contextReasons, contextRole, contextSources } from './contextEvents'
import { contextPath } from './contextTimeline'
import type { EvidenceProps } from './ReplayEvidence'
import { canvasLabel } from './types'
import { usable } from './evidence'

// Keep the event note in this online panel. The map uses only short labels.
export function ContextEvidence({ bundle, node, frame, onSelect }: EvidenceProps) {
  const events = contextPath(node, frame)
  if (!events.length) return null
  return (
    <section className="rp-context" aria-label="上下文变更">
      {events.map((e) => {
        const parent =
          e.parentId && bundle.nodes.find((n) => n.memoryId === e.parentId && usable(n) && frame.visibleNodes.has(n.id))
        const who = [
          e.round ? '第 ' + e.round + ' 轮' : '',
          contextRole(e),
          e.actor && contextActors[e.actor],
          e.toolIndex ? '工具 ' + e.toolIndex : '',
        ].filter(Boolean)
        const what = [
          contextActions[e.action],
          e.source && contextSources[e.source],
          e.layer ? '目标 ' + e.layer : '',
        ].filter(Boolean)
        const reason = e.reason && contextReasons[e.reason]
        return (
          <div className="rp-context-step" key={e.seq}>
            <b>
              #{e.seq} · {what.join(' · ')}
            </b>
            {!!who.length && <small>{who.join(' · ')}</small>}
            {parent && (
              <button type="button" onClick={() => onSelect(parent.id)}>
                来自「{canvasLabel(parent)}」↗
              </button>
            )}
            {(reason || e.note || e.retained) && (
              <span>
                {[reason, e.retained ? '其余副本保留' : '', e.note !== reason ? e.note : '']
                  .filter(Boolean)
                  .join(' · ')}
              </span>
            )}
          </div>
        )
      })}
    </section>
  )
}
