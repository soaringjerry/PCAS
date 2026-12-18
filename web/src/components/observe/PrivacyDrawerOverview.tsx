import { useState } from 'react'
import { Lock } from 'lucide-react'
import {
  resolveModelTrustTier,
  type ModelTrustTier,
  drawerCounts,
  drawerThresholds,
  PRIVACY_DRAWER_LABEL,
  PRIVACY_DRAWER_NOTE,
  PRIVACY_DRAWERS,
  type MemoryPolicy,
  type MemoryPolicySnapshot,
  type PrivacyDrawer,
} from '../../domain/memoryPolicy'

import { useStore } from '../../store/context'
import { useMcpKeys } from '../../store/mcp'
import { Switch } from '../ui'

const tiers: Record<ModelTrustTier, string> = { local: '本地', trusted_cloud: '可信云', restricted: '受限' }

// Matches memorypolicy.AllowedDrawersForTrustTier. Individual record and kind filters still apply.
function allows(drawer: PrivacyDrawer, tier: ModelTrustTier, cloud: boolean) {
  return drawer === 'public' || drawer === 'work' || tier === 'local' ||
    (drawer === 'private' && tier === 'trusted_cloud' && cloud)
}

export function PrivacyDrawerOverview({ policy, snapshot, setDraft }: {
  policy: MemoryPolicy
  snapshot: MemoryPolicySnapshot | null
  setDraft: (update: (current: MemoryPolicy) => MemoryPolicy) => void
}) {
  const { state: { agents } } = useStore()
  const keys = useMcpKeys()
  const [selection, setSelection] = useState('')
  const models = agents.map((a) => ({ ...a, tier: resolveModelTrustTier(policy, a.id, a.channel) }))
  const selected = models.find((m) => m.id === selection) ?? models.find((m) => m.enabled) ?? models[0]
  const cloud = policy.sensitivity.allowTrustedCloudSensitive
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
      <p className="obs-meta-text">模型信任等级在四个抽屉间同步。仅将本机或内网部署的模型标为本地。单条记忆的可见范围仍然有效。</p>
      <div className="obs-drawer-grid">
        {PRIVACY_DRAWERS.map((d) => {
          const name = PRIVACY_DRAWER_LABEL[d]
          const readers = models.filter((m) => m.enabled && allows(d, m.tier, cloud))
          const scoped = keys.items.filter((k) => k.drawers.includes(d))
          const keyNames = keys.phase === 'ready' ? scoped.map((k) => k.name).join('、') || '无' : keys.phase === 'loading' ? '读取中' : '未能读取'
          return (
            <div key={d} className={`obs-drawer-card pd-${d}`} data-drawer={d} aria-label={name + '抽屉'} role="group">
              <div className="obs-drawer-head">
                {(d === 'private' || d === 'vault') && <Lock size={14} aria-hidden />}
                <strong>{name}</strong>
                <span className="obs-drawer-range obs-mono">{range[d][0].toFixed(2)} – {range[d][1].toFixed(2)}</span>
                <span className="obs-drawer-count obs-mono">{counts ? counts[d] + ' 条' : '—'}</span>
              </div>
              {d === 'vault' ? (
                <p role="note" className="obs-vault-lock">保险箱严禁发往公网云端 API 或外发邮件，仅限本地/内网模型。</p>
              ) : <p className="obs-meta-text">{PRIVACY_DRAWER_NOTE[d]}</p>}
              <p className="obs-readers">可读模型 · {readers.map((m) => m.name).join('、') || '无'} · MCP 钥匙 · {keyNames}</p>
              {d === 'private' && (
                <div className="spread obs-meta-text">
                  允许可信云读取私人记忆
                  <Switch label="允许可信云读取私人记忆" checked={cloud} onChange={(v) => setDraft((cur) => ({
                    ...cur, sensitivity: { ...cur.sensitivity, allowTrustedCloudSensitive: v },
                  }))} />
                </div>
              )}
              {selected && (
                <div className="obs-drawer-rule">
                  <select className="input" aria-label={name + '抽屉的模型'} value={selected.id} onChange={(e) => setSelection(e.target.value)}>
                    {models.map((m) => <option key={m.id} value={m.id}>{m.name}{!m.enabled && '（已停用）'}</option>)}
                  </select>
                  <div className="obs-tier-pills" role="group" aria-label={selected.name + ' 信任圈分级'}>
                    {(Object.keys(tiers) as ModelTrustTier[]).map((tier) => (
                      <button key={tier} type="button" aria-pressed={selected.tier === tier}
                        className={`obs-tier-pill${tier === selected.tier ? ' active' : ''}`}
                        onClick={() => setDraft((cur) => ({
                          ...cur,
                          sensitivity: { ...cur.sensitivity, modelTrustTiers: { ...cur.sensitivity.modelTrustTiers, [selected.id]: tier } },
                        }))}>
                        {tiers[tier]}
                      </button>
                    ))}
                  </div>
                </div>
              )}
            </div>
          )
        })}
      </div>
      {!known && <p className="obs-meta-text">服务端还没报告分档阈值，这里按默认分档显示。</p>}
      {!counts && <p className="obs-meta-text">服务端还没报告各抽屉的条数。</p>}
    </section>
  )
}
