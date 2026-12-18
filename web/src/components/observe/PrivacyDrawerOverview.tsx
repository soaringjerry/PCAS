import { Lock, ShieldAlert } from 'lucide-react'
import {
  drawerCounts,
  drawerThresholds,
  PRIVACY_DRAWER_LABEL,
  PRIVACY_DRAWER_NOTE,
  PRIVACY_DRAWERS,
  type MemoryPolicy,
  type MemoryPolicySnapshot,
  type PrivacyDrawer,
} from '../../domain/memoryPolicy'

/** The four privacy drawers with live counts, the 0–1 score bands and the vault lock rule. */
export function PrivacyDrawerOverview({ policy, snapshot }: { policy: MemoryPolicy; snapshot: MemoryPolicySnapshot | null }) {
  const t = drawerThresholds(policy)
  const counts = drawerCounts(snapshot)
  const known = Boolean(policy.sensitivity.drawerThresholds)
  const range: Record<PrivacyDrawer, [number, number]> = {
    public: [0, t.work],
    work: [t.work, t.private],
    private: [t.private, t.vault],
    vault: [t.vault, 1],
  }
  return (
    <section className="obs-drawers" aria-label="四层隐私抽屉">
      <div className="obs-vault-lock" role="note">
        <ShieldAlert size={16} aria-hidden="true" />
        <span>保险箱严禁发往公网云端 API 或外发邮件，仅限本地/内网模型。</span>
      </div>
      <div className="obs-drawer-grid">
        {PRIVACY_DRAWERS.map((d) => (
          <div key={d} className={`obs-drawer-card pd-${d}`} data-drawer={d} aria-label={`${PRIVACY_DRAWER_LABEL[d]}抽屉`} role="group">
            <div className="obs-drawer-head">
              {(d === 'private' || d === 'vault') && <Lock size={13} aria-hidden="true" />}
              <strong>{PRIVACY_DRAWER_LABEL[d]}</strong>
              <span className="obs-drawer-count obs-mono">{counts ? `${counts[d]} 条` : '—'}</span>
            </div>
            <span className="obs-drawer-range obs-mono">
              {range[d][0].toFixed(2)} – {range[d][1].toFixed(2)}
            </span>
            <p className="obs-meta-text">{PRIVACY_DRAWER_NOTE[d]}</p>
          </div>
        ))}
      </div>
      <div className="obs-drawer-scale" aria-label={`敏感度分档：工作 ≥ ${t.work.toFixed(2)}，私人 ≥ ${t.private.toFixed(2)}，保险箱 ≥ ${t.vault.toFixed(2)}`} role="img">
        {PRIVACY_DRAWERS.map((d) => (
          <span key={d} className={`obs-drawer-band pd-${d}`} style={{ width: `${(range[d][1] - range[d][0]) * 100}%` }} />
        ))}
      </div>
      <div className="obs-drawer-scale-labels obs-mono" aria-hidden="true">
        <span>0</span>
        <span>1</span>
      </div>
      {!known && <p className="obs-meta-text">服务端还没报告分档阈值，这里按默认分档显示。</p>}
      {!counts && <p className="obs-meta-text">服务端还没报告各抽屉的条数。</p>}
    </section>
  )
}
