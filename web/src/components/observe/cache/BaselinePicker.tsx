import { formatTokens } from '../../../domain/observe'
import { BASELINE_MODE_LABEL, type CacheCallRef } from './types'

interface Props {
  baselineMode: string
  baseline: CacheCallRef | null
  candidates: CacheCallRef[]
  compareTo: string | null
  onSelectBaseline: (callId: string | null) => void
}

function describe(c: CacheCallRef): string {
  const when = c.at ? c.at.replace('T', ' ').slice(5, 19) : ''
  const what = c.label || c.role || c.function || c.model || c.callId.slice(0, 8)
  return [when, what, c.inputTokens ? `${formatTokens(c.inputTokens)} tok` : ''].filter(Boolean).join(' · ')
}

export function BaselinePicker({ baselineMode, baseline, candidates, compareTo, onSelectBaseline }: Props) {
  const mode = BASELINE_MODE_LABEL[baselineMode] ?? '自动'
  if (!candidates.length && !compareTo) {
    return baseline && <span className="cx-baseline-now" title={describe(baseline)}>对比 {mode}</span>
  }
  const options = baseline && !candidates.some(c => c.callId === baseline.callId) ? [baseline, ...candidates] : candidates
  const chosen = options.find(c => c.callId === compareTo)
  return (
    <div className="cx-baseline" role="group" aria-label="对比基线">
      {compareTo && <button type="button" className="cx-auto-reset" onClick={() => onSelectBaseline(null)}>切回自动</button>}
      <select
        className="cx-baseline-select"
        aria-label="选择对比基线调用"
        title={baseline ? describe(baseline) : '选择对比基线调用'}
        value={compareTo ?? ''}
        onChange={e => onSelectBaseline(e.target.value || null)}
      >
        <option value="">{compareTo ? '自动选择基线' : `对比 · ${mode}`}</option>
        {compareTo && !chosen && <option value={compareTo}>手动指定</option>}
        {options.map(c => <option key={c.callId} value={c.callId}>{describe(c)}</option>)}
      </select>
    </div>
  )
}
