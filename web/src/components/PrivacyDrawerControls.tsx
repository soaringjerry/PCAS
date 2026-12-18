import { useState } from 'react'
import { Lock, LockOpen, Vault } from 'lucide-react'
import { PRIVACY_DRAWER_LABEL, PRIVACY_DRAWER_NOTE, PRIVACY_DRAWERS, type PrivacyDrawer } from '../domain/memoryPolicy'
import type { Memory } from '../domain/types'
import { useStore } from '../store/context'
import { useToast } from '../store/toast'

const ICON: Record<PrivacyDrawer, typeof Lock> = { public: LockOpen, work: LockOpen, private: Lock, vault: Vault }

/** Small badge naming the drawer a memory sits in; "手动" when the owner put it there. */
export function DrawerBadge({ drawer, manual = false }: { drawer: PrivacyDrawer; manual?: boolean }) {
  const Icon = ICON[drawer]
  return (
    <span className={`pd-badge pd-${drawer}`} title={PRIVACY_DRAWER_NOTE[drawer]}>
      <Icon size={11} aria-hidden="true" />
      {PRIVACY_DRAWER_LABEL[drawer]}
      {manual && <span className="pd-manual">手动</span>}
    </span>
  )
}

/** 0–1 sensitivity meter. */
export function SensitivityMeter({ score }: { score: number }) {
  const v = Math.min(1, Math.max(0, score))
  const tone = v >= 0.85 ? 'vault' : v >= 0.6 ? 'private' : v >= 0.3 ? 'work' : 'public'
  return (
    <span className="pd-meter" role="meter" aria-valuemin={0} aria-valuemax={1} aria-valuenow={Number(v.toFixed(2))} aria-label={`敏感度 ${v.toFixed(2)}`}>
      <span className="pd-meter-track" aria-hidden="true">
        <span className={`pd-meter-fill pd-${tone}`} style={{ width: `${v * 100}%` }} />
      </span>
      <span className="pd-meter-num">{v.toFixed(2)}</span>
    </span>
  )
}

/** Manual 4-drawer switcher for one memory. */
export function DrawerSwitcher({ memory }: { memory: Memory }) {
  const { dispatch } = useStore()
  const toast = useToast()
  const [busy, setBusy] = useState(false)
  const current = memory.privacyDrawer
  const pick = async (drawer: PrivacyDrawer) => {
    if (busy || drawer === current) return
    setBusy(true)
    const ok = await dispatch({ type: 'setMemoryPrivacyDrawer', id: memory.id, drawer })
    setBusy(false)
    if (ok) toast.show(`已放进「${PRIVACY_DRAWER_LABEL[drawer]}」抽屉`)
  }
  return (
    <div className="stack-sm">
      <div className="pd-switch-head">
        <h3 className="sheet-subtitle">隐私抽屉</h3>
        {current && <DrawerBadge drawer={current} manual={memory.privacyManual} />}
        {typeof memory.sensitivityScore === 'number' && <SensitivityMeter score={memory.sensitivityScore} />}
      </div>
      <div className="pd-switch" role="radiogroup" aria-label="手动调整隐私抽屉">
        {PRIVACY_DRAWERS.map((d) => (
          <button
            key={d}
            type="button"
            role="radio"
            aria-checked={current === d}
            disabled={busy}
            className={`pd-switch-btn pd-${d}${current === d ? ' on' : ''}`}
            onClick={() => void pick(d)}
          >
            {PRIVACY_DRAWER_LABEL[d]}
          </button>
        ))}
      </div>
      {current === 'vault' && <p className="small pd-vault-note">{PRIVACY_DRAWER_NOTE.vault}</p>}
    </div>
  )
}
