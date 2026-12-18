import { formatTokens } from '../../../domain/observe'
import { BASELINE_MODE_LABEL, type CacheCallRef } from './types'

interface Props {
  baselineMode: string
  baseline: CacheCallRef | null
  candidates: CacheCallRef[]
  /** The call chosen by hand; null means the automatic baseline. */
  compareTo: string | null
  onSelectBaseline: (callId: string | null) => void
}

function describe(c: CacheCallRef): string {
  const when = c.at ? c.at.replace('T', ' ').slice(5, 16) : ''
  const what = c.label || c.role || c.function || c.model || c.callId.slice(0, 8)
  return [when, what, c.inputTokens ? `${formatTokens(c.inputTokens)} tok` : ''].filter(Boolean).join(' · ')
}

/** Automatic baseline (上一轮 / 同角色上一次) or any candidate call. */
export function BaselinePicker({ baselineMode, baseline, candidates, compareTo, onSelectBaseline }: Props) {
  const autoLabel = BASELINE_MODE_LABEL[baselineMode] ?? '上一轮'
  const others = candidates.filter((c) => c.callId !== compareTo)
  const chosen = candidates.find((c) => c.callId === compareTo) ?? (compareTo && baseline?.callId === compareTo ? baseline : null)
  return (
    <div className="cx-baseline" role="group" aria-label="对比基线">
      <span className="cx-baseline-lbl">对比基线</span>
      <button
        type="button"
        className={`chip chip-toggle${compareTo === null ? ' on' : ''}`}
        aria-pressed={compareTo === null}
        onClick={() => onSelectBaseline(null)}
      >
        自动：{autoLabel}
      </button>
      {candidates.length > 0 && (
        <select
          className="input cx-baseline-select"
          aria-label="选择对比基线调用"
          value={compareTo ?? ''}
          onChange={(e) => onSelectBaseline(e.target.value || null)}
        >
          <option value="">{compareTo ? '换回自动基线' : '手动挑一次调用…'}</option>
          {chosen && <option value={chosen.callId}>{describe(chosen)}</option>}
          {others.map((c) => (
            <option key={c.callId} value={c.callId}>
              {describe(c)}
            </option>
          ))}
        </select>
      )}
      {baseline && <span className="cx-baseline-now obs-meta-text">当前基线：{describe(baseline)}</span>}
    </div>
  )
}
