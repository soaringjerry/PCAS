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

/** Compact inline baseline selector for Linear 4.0 Cache X-Ray instrument strip. */
export function BaselinePicker({ baselineMode, baseline, candidates, compareTo, onSelectBaseline }: Props) {
  const modeText = BASELINE_MODE_LABEL[baselineMode] ?? '上一轮'
  const others = candidates.filter((c) => c.callId !== compareTo)
  const chosen =
    candidates.find((c) => c.callId === compareTo) ??
    (compareTo && baseline?.callId === compareTo ? baseline : null)

  return (
    <div className="cx-baseline" role="group" aria-label="对比基线">
      {compareTo !== null && (
        <button
          type="button"
          className="cx-auto-reset"
          onClick={() => onSelectBaseline(null)}
        >
          切回自动（{modeText}）
        </button>
      )}
      {candidates.length > 0 ? (
        <select
          className="cx-baseline-select"
          aria-label="选择对比基线调用"
          value={compareTo ?? ''}
          onChange={(e) => onSelectBaseline(e.target.value || null)}
        >
          <option value="">
            {baseline ? `基线：${modeText}（${describe(baseline)}）` : `基线：自动（${modeText}）`}
          </option>
          {chosen && <option value={chosen.callId}>手动：{describe(chosen)}</option>}
          {others.map((c) => (
            <option key={c.callId} value={c.callId}>
              {describe(c)}
            </option>
          ))}
        </select>
      ) : (
        baseline && <span className="cx-baseline-now obs-meta-text">基线：{describe(baseline)}</span>
      )}
    </div>
  )
}
