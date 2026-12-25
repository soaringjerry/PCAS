import { Globe, Pencil, Plus, Server, Shield, Sparkles, Trash2 } from 'lucide-react'
import type { AccountView } from '../../domain/inputs'
import { Button, Tag } from '../ui'
import { ACCOUNT_KIND_LABELS, TRUST_TIER_LABELS } from './accountPresets'

export function ProviderAccountCard({
  account,
  busy,
  onAddModel,
  onEdit,
  onDelete,
}: {
  account: AccountView
  busy: boolean
  onAddModel: () => void
  onEdit: () => void
  onDelete: () => void
}) {
  const icon = account.local ? <Server size={16} /> : account.kind === 'gemini' ? <Sparkles size={16} /> : <Globe size={16} />
  const statusTone = !account.enabled ? 'neutral' : account.available ? 'success' : 'warning'
  const statusLabel = !account.enabled ? '已停用' : account.available ? '已连接' : '待填密钥'

  return (
    <article className="in-channel-card mhub-dapp-card">
      <div className="in-channel-top">
        <span className="in-icon-badge" aria-hidden="true">
          {icon}
        </span>
        <div className="grow" style={{ minWidth: 0 }}>
          <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
            <h3 className="in-channel-name">{account.name}</h3>
            <Tag tone={statusTone}>{statusLabel}</Tag>
            <Tag tone="neutral">{ACCOUNT_KIND_LABELS[account.kind] ?? account.kind}</Tag>
          </div>
          <p className="tiny muted in-channel-meta" style={{ overflowWrap: 'anywhere' }}>
            {account.base_url || '内置连接'} · 已挂 {account.models_count} 个模型
          </p>
          <div className="tiny muted row" style={{ gap: 4, marginTop: 2 }}>
            <Shield size={11} aria-hidden />
            <span>默认隐私：{TRUST_TIER_LABELS[account.default_trust_tier] ?? account.default_trust_tier}</span>
          </div>
        </div>
      </div>

      <div className="in-channel-actions">
        <Button size="sm" variant="default" disabled={busy || !account.available} onClick={onAddModel}>
          <Plus size={12} /> 添加模型
        </Button>
        <Button size="sm" variant="quiet" disabled={busy} onClick={onEdit} aria-label={`编辑供应商 ${account.name}`}>
          <Pencil size={12} /> 编辑
        </Button>
        <Button size="sm" variant="quiet" disabled={busy} onClick={onDelete} aria-label={`移除供应商 ${account.name}`}>
          <Trash2 size={12} /> 移除
        </Button>
      </div>
    </article>
  )
}
