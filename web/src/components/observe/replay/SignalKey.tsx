import { ArrowRight, BookOpen, Check, Minus } from 'lucide-react'
import type { JevVerdict } from './types'
import { lensInfo } from './retrieval'
export type Lens = keyof typeof lensInfo
const decisionIcons = { keep: Check, open: BookOpen, dropped: Minus }
export function DecisionIcon({ verdict, x, y }: { verdict: JevVerdict; x: number; y: number }) {
  const Icon = decisionIcons[verdict]
  return <Icon x={x} y={y} width={13} height={13} strokeWidth={verdict === 'open' ? 1.9 : 2.5} aria-hidden="true" />
}

export function SignalKey({
  lens,
  onChange,
  directoryOnly,
}: {
  directoryOnly?: boolean
  lens: Lens | null
  onChange: (value: Lens | null) => void
}) {
  return (
    <div role="group" aria-label="在图中突出显示" className="sn-key">
      {(Object.keys(lensInfo) as Lens[]).map((key) => {
        const onlyPlan = key === 'hop' && directoryOnly
        const item = onlyPlan
          ? { name: '目录依据', description: '青绿虚线连接记忆和它支持的目录实体。本次尚无沿关系继续检索的记录。' }
          : lensInfo[key]
        return (
          <button
            key={key}
            type="button"
            data-key={key}
            data-directory={onlyPlan || undefined}
            aria-pressed={lens === key}
            aria-label={'突出显示' + (key === 'jev' ? '筛选决定' : item.name)}
            title={item.description}
            onClick={() => onChange(lens === key ? null : key)}
          >
            {key === 'input' ? (
              <ArrowRight size={17} strokeWidth={2.6} aria-hidden="true" />
            ) : key === 'jev' ? (
              <Check size={14} strokeWidth={2.6} />
            ) : (
              <i aria-hidden="true">{key === 'agent' ? '1' : ''}</i>
            )}
            <span>{item.name}</span>
          </button>
        )
      })}
    </div>
  )
}
