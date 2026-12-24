import { useEffect, useRef } from 'react'
import { Link } from 'react-router'
import { CheckCircle2, ChevronDown, ChevronUp, FlaskConical, Pencil, Shield, Trash2, XCircle } from 'lucide-react'
import {
  providerInputPrice,
  providerOutputPrice,
  type PoolProviderView,
  type ProviderTestResult,
} from '../../domain/inputs'
import { memoryKindLabel } from '../../domain/labels'
import { resolveModelTrustTier, type MemoryPolicy, type ModelTrustTier } from '../../domain/memoryPolicy'
import type { Agent, MemoryKind } from '../../domain/types'
import { useStore } from '../../store/context'
import { Chip } from '../controls'
import { Button, SaveMark, Switch, Tag, type SaveState } from '../ui'
import { useState } from 'react'

const channelText = { mcp: 'MCP', api: '按量计费', manual: '不调用模型' } as const

const TIER_LABELS: Record<string, string> = {
  local: '本地零费',
  fast: '轻量高速',
  balanced: '均衡主力',
  reasoning: '深度推理',
}

const TRUST_CHOICES: Array<{ key: ModelTrustTier; label: string; desc: string }> = [
  { key: 'local', label: '本地 / 私有', desc: '最高信任，可读敏感分组与通道' },
  { key: 'trusted_cloud', label: '云端主力', desc: '常规主力，遵守全局云端敏感开关' },
  { key: 'restricted', label: '受限外部', desc: '严禁发送敏感红线分组与敏感通道原文' },
]

const ALL_MEMORY_KINDS = Object.keys(memoryKindLabel) as MemoryKind[]

function useSaving(): [SaveState, (work: () => Promise<boolean>) => Promise<void>] {
  const [state, setState] = useState<SaveState>('idle')
  const timer = useRef<number>(undefined)
  useEffect(() => () => window.clearTimeout(timer.current), [])
  return [
    state,
    async (work) => {
      window.clearTimeout(timer.current)
      setState('saving')
      const ok = await work()
      setState(ok ? 'saved' : 'failed')
      if (ok) timer.current = window.setTimeout(() => setState('idle'), 2500)
    },
  ]
}

function priceLabel(p: PoolProviderView): string {
  const inPrice = providerInputPrice(p)
  const outPrice = providerOutputPrice(p)
  if (p.cost_mode === 'subscription') {
    return inPrice > 0 ? `订阅 · 折算 $${inPrice}/$${outPrice} /1M` : '订阅制'
  }
  if (p.cost_mode === 'free' || (p.local && inPrice + outPrice === 0)) {
    return '免费'
  }
  return `$${inPrice}/$${outPrice} /1M`
}

function ProviderTestFeedback({ result }: { result?: ProviderTestResult }) {
  if (!result) return null
  return (
    <div className={`provider-test-result ${result.ok ? 'ok' : 'err'}`} role={result.ok ? 'status' : 'alert'}>
      {result.ok ? <CheckCircle2 size={13} aria-hidden /> : <XCircle size={13} aria-hidden />}
      <span>
        {result.ok
          ? `连通正常 · ${result.latency_ms}ms${result.reply_preview ? ` · 回复：${result.reply_preview}` : ''}`
          : `${result.error || '连通测试失败'}${result.latency_ms > 0 ? `（${result.latency_ms}ms）` : ''}`}
      </span>
    </div>
  )
}

interface UnifiedProviderRowProps {
  agent?: Agent
  meta?: PoolProviderView
  policy?: MemoryPolicy | null
  policySaving?: boolean
  expanded: boolean
  busy: boolean
  testing: boolean
  testResult?: ProviderTestResult
  onToggleExpand: () => void
  onChangeTrustTier?: (tier: ModelTrustTier) => void
  onTest: () => void
  onEdit?: () => void
  onDelete?: () => void
}

export function UnifiedProviderRow({
  agent,
  meta,
  policy,
  policySaving = false,
  expanded,
  busy,
  testing,
  testResult,
  onToggleExpand,
  onChangeTrustTier,
  onTest,
  onEdit,
  onDelete,
}: UnifiedProviderRowProps) {
  const { dispatch } = useStore()
  const [mark, run] = useSaving()

  const id = agent?.id ?? meta?.id ?? ''
  const displayName = meta?.name || agent?.name || id
  const enabled = agent ? agent.enabled : Boolean(meta?.enabled)
  const available = agent ? agent.available : Boolean(meta?.available)
  const isManual = agent?.channel === 'manual'
  const isManaged = Boolean(meta?.managed)

  const updateAgent = (patch: Partial<Agent>) => {
    if (!agent) return Promise.resolve()
    return run(() => dispatch({ type: 'updateAgent', id: agent.id, patch }))
  }

  const kinds = agent ? ALL_MEMORY_KINDS.filter((k) => agent.memoryKinds.includes(k)) : []
  const scopeText = agent
    ? kinds.length
      ? `能看 ${kinds.map((k) => memoryKindLabel[k]).join('、')}${agent.includeInferred ? '，含未确认推测' : ''}`
      : '不给它看记忆'
    : '跟随全局默认记忆权限'

  const effectiveTrust: ModelTrustTier | null =
    policy && !isManual
      ? resolveModelTrustTier(policy, id, meta?.local ? 'local' : (agent?.channel ?? 'api'))
      : null
  const trustLabel =
    effectiveTrust === 'local' ? '信任：本地' : effectiveTrust === 'restricted' ? '信任：受限' : effectiveTrust === 'trusted_cloud' ? '信任：云端主力' : null

  const statusDesc = !enabled
    ? '已停用，秘书和副手不会用它'
    : isManual
      ? '由你复制给别的 AI，再把回答贴回来'
      : available
        ? '已启用，秘书和副手可以把事交给它'
        : '已启用，但它的连接还没配置好，在下方展开账号或接口完成连接'

  const channelBadge = agent
    ? agent.protocol === 'codex' || agent.protocol === 'siwc'
      ? '订阅'
      : meta?.cost_mode === 'free'
        ? '免费'
        : channelText[agent.channel]
    : meta?.cost_mode === 'subscription'
      ? '订阅'
      : meta?.cost_mode === 'free'
        ? '免费'
        : '按量计费'

  return (
    <div className={`agent-row${isManaged ? ' custom-provider-row' : ''}${enabled ? '' : ' off'}`}>
      <div className="setting">
        <div className="setting-text">
          <div className="ink">
            <h3>{displayName}</h3>
            <Tag tone="info">{channelBadge}</Tag>
            {!agent && <Tag tone={available ? 'success' : 'warning'}>{available ? '可用' : '未就绪'}</Tag>}
            {meta?.tier && <Tag tone="neutral">{TIER_LABELS[meta.tier] ?? meta.tier}</Tag>}
            {trustLabel && <Tag tone={effectiveTrust === 'restricted' ? 'warning' : effectiveTrust === 'local' ? 'success' : 'neutral'}>{trustLabel}</Tag>}
            {meta?.local && <Tag tone="neutral">本地</Tag>}
            {meta?.search && <Tag tone="neutral">联网</Tag>}
            {meta?.vision && isManaged && <Tag tone="neutral">视觉</Tag>}
            {meta?.uncensored && <Tag tone="neutral">隐私</Tag>}
            {meta?.model && <code className="tiny muted">{meta.model}</code>}
            <SaveMark state={mark} />
          </div>
          <div className={`small ${enabled && !available && !isManual ? 'warn-text' : 'muted'}`}>
            {statusDesc}
            {isManaged && meta?.base_url ? ` · ${meta.base_url}` : ''}
            {meta ? ` · ${priceLabel(meta)}` : ''}
          </div>
        </div>
        <div className="agent-row-actions">
          {!isManual && (
            <Button
              size="sm"
              variant="quiet"
              disabled={busy || testing || !available}
              onClick={onTest}
              aria-label={`测试 ${displayName}`}
            >
              <FlaskConical size={13} /> {testing ? '测试中…' : '测试连通'}
            </Button>
          )}
          {isManaged && onEdit && (
            <Button size="sm" variant="quiet" disabled={busy || testing} onClick={onEdit} aria-label={`编辑 ${displayName}`}>
              <Pencil size={13} /> 编辑
            </Button>
          )}
          {isManaged && onDelete && (
            <Button size="sm" variant="quiet" disabled={busy || testing} onClick={onDelete} aria-label={`移除 ${displayName}`}>
              <Trash2 size={13} /> 移除
            </Button>
          )}
          {agent && (
            <Switch
              label={`启用 ${displayName}`}
              checked={agent.enabled}
              disabled={mark === 'saving'}
              onChange={(v) => void updateAgent({ enabled: v })}
            />
          )}
        </div>
      </div>

      <ProviderTestFeedback result={testResult} />

      {agent && (
        <>
          <div className="scope-toggle" style={{ cursor: 'default' }}>
            <span>记忆与权限限制</span>
            <span className="muted grow">{scopeText}</span>
            <Button
              size="sm"
              variant="quiet"
              aria-expanded={expanded}
              onClick={onToggleExpand}
            >
              <Shield size={12} /> {expanded ? '收起限制' : '就地调整'}
              {expanded ? <ChevronUp size={12} /> : <ChevronDown size={12} />}
            </Button>
            <Link className="btn btn-quiet btn-sm" to="/observe?tab=memory">
              去观察面板调整
            </Link>
          </div>

          {expanded && (
            <div className="hub-inline-restrictions stack-sm">
              {!isManual && onChangeTrustTier && policy && (
                <div className="stack-sm">
                  <div className="tiny muted">隐私红线信任等级（控制能否接触敏感分组与敏感通道原文）：</div>
                  <div className="row" style={{ gap: 6, flexWrap: 'wrap' }} role="group" aria-label={`${displayName} 隐私信任等级`}>
                    {TRUST_CHOICES.map((tc) => {
                      const active = effectiveTrust === tc.key
                      return (
                        <button
                          key={tc.key}
                          type="button"
                          className={`provider-model-chip${active ? ' on' : ''}`}
                          disabled={policySaving}
                          aria-pressed={active}
                          title={tc.desc}
                          onClick={() => onChangeTrustTier(tc.key)}
                        >
                          {tc.label}
                        </button>
                      )
                    })}
                  </div>
                </div>
              )}

              <div className="stack-sm">
                <div className="spread" style={{ gap: 8, flexWrap: 'wrap' }}>
                  <span className="tiny muted">允许带入提示词的记忆分类：</span>
                  <div className="row" style={{ gap: 6 }}>
                    <button
                      type="button"
                      className="act-btn tiny"
                      disabled={!agent.enabled || mark === 'saving' || kinds.length === ALL_MEMORY_KINDS.length}
                      onClick={() => void updateAgent({ memoryKinds: [...ALL_MEMORY_KINDS] })}
                    >
                      全选
                    </button>
                    <button
                      type="button"
                      className="act-btn tiny"
                      disabled={!agent.enabled || mark === 'saving' || kinds.length === 0}
                      onClick={() => void updateAgent({ memoryKinds: [] })}
                    >
                      全禁（无记忆模式）
                    </button>
                  </div>
                </div>
                <div className="row" style={{ gap: 6, flexWrap: 'wrap' }} role="group" aria-label={`${displayName} 可读取的记忆类型`}>
                  {ALL_MEMORY_KINDS.map((kind) => {
                    const on = agent.memoryKinds.includes(kind)
                    return (
                      <Chip
                        key={kind}
                        on={on}
                        disabled={!agent.enabled || mark === 'saving'}
                        onToggle={() =>
                          void updateAgent({
                            memoryKinds: on ? agent.memoryKinds.filter((k) => k !== kind) : [...agent.memoryKinds, kind],
                          })
                        }
                      >
                        {memoryKindLabel[kind]}
                      </Chip>
                    )
                  })}
                </div>
              </div>

              <div className="spread">
                <span className="tiny muted">
                  {agent.includeInferred ? '当前允许参考未确认的 AI 推测与旁证' : '当前仅使用你亲口说过或已确认的客观记忆'}
                </span>
                <Switch
                  label={`${displayName} 包含推测`}
                  checked={agent.includeInferred}
                  disabled={!agent.enabled || mark === 'saving'}
                  onChange={(v) => void updateAgent({ includeInferred: v })}
                />
              </div>
            </div>
          )}
        </>
      )}
    </div>
  )
}
