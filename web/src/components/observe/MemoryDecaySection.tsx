import { DECAY_PRESETS, type MemoryPolicy } from '../../domain/memoryPolicy'
import { Fold, Sheet } from '../ui'

export function MemoryDecaySection({ draft, setDraft }: {
  draft: MemoryPolicy
  setDraft: (update: (current: MemoryPolicy) => MemoryPolicy) => void
}) {
  return (
    <Sheet>
      <Fold title="记忆保留偏好" summary="选择预设">
        <div className="obs-preset-row" role="group" aria-label="遗忘曲线快捷预设">
          {DECAY_PRESETS.map((p) => {
            const active =
              draft.decay.semanticHalfLifeDays === p.semanticHalfLifeDays &&
              draft.decay.episodicHalfLifeDays === p.episodicHalfLifeDays &&
              draft.decay.referenceHalfLifeDays === p.referenceHalfLifeDays &&
              draft.decay.reinforcementCap === p.reinforcementCap
            return (
              <button
                key={p.id}
                type="button"
                aria-pressed={active}
                className={`obs-preset-card${active ? ' active' : ''}`}
                onClick={() =>
                  setDraft((cur) => ({
                    ...cur,
                    decay: {
                      ...cur.decay,
                      semanticHalfLifeDays: p.semanticHalfLifeDays,
                      episodicHalfLifeDays: p.episodicHalfLifeDays,
                      referenceHalfLifeDays: p.referenceHalfLifeDays,
                      reinforcementCap: p.reinforcementCap,
                    },
                  }))
                }
              >
                <div className="obs-preset-title">{p.label}</div>
                <div className="obs-preset-note">{p.note}</div>
              </button>
            )
          })}
        </div>
      </Fold>
    </Sheet>
  )
}
