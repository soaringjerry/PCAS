import { useEffect, useRef, useState } from 'react'
import { Link } from 'react-router'
import { CheckCircle2, Cpu, Database, FlaskConical, Hand, Mic, Pencil, Server, Shield, Sparkles, Trash2, XCircle } from 'lucide-react'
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
import { SideSheet } from '../Overlay'
import { Button, SaveMark, Switch, Tag, type SaveState } from '../ui'
import { MODALITY_LABELS } from './accountPresets'

const channelText = { mcp: 'MCP', api: '按量', manual: '手动' } as const

const TRUST_CHOICES: Array<{ key: ModelTrustTier; label: string; desc: string }> = [
  { key: 'local', label: '本地 / 私有', desc: '最高信任，可读敏感分组与保险箱抽屉' },
  { key: 'trusted_cloud', label: '云端主力', desc: '常规主力，可读公开、工作与私人抽屉' },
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
  const mod = p.modality || 'chat'
  if (p.cost_mode === 'subscription') {
    const inPrice = providerInputPrice(p)
    const outPrice = providerOutputPrice(p)
    return inPrice > 0 ? `折算 $${inPrice}/$${outPrice} /1M` : '订阅额度'
  }
  if (mod === 'transcription') {
    if (p.cost_mode === 'free' || (p.local && (p.audio_usd_per_minute ?? 0) === 0)) return '免费'
    return `$${p.audio_usd_per_minute ?? 0}/分`
  }
  const inPrice = providerInputPrice(p)
  const outPrice = providerOutputPrice(p)
  if (p.cost_mode === 'free' || (p.local && inPrice + outPrice === 0)) {
    return '免费'
  }
  if (mod === 'embedding' || mod === 'decision') {
    return `$${inPrice} /1M`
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
          ? `连通正常 · ${result.latency_ms}ms${result.reply_preview ? ` · ${result.reply_preview}` : ''}`
          : `${result.error || '连通测试失败'}${result.latency_ms > 0 ? `（${result.latency_ms}ms）` : ''}`}
      </span>
    </div>
  )
}

export interface UnifiedProviderRowProps {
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
  const modality = meta?.modality || 'chat'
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

  const channelBadge = meta?.local
    ? '本地'
    : meta?.protocol === 'codex' || meta?.protocol === 'siwc' || agent?.protocol === 'codex' || agent?.protocol === 'siwc'
      ? '订阅'
      : meta?.cost_mode === 'free'
        ? '免费'
        : agent
          ? channelText[agent.channel]
          : '按量'

  const badgeTone = !enabled
    ? 'neutral'
    : !available && !isManual
      ? 'warning'
      : channelBadge === '订阅' || channelBadge === '按量'
        ? 'info'
        : 'success'

  const metaParts: string[] = []
  if (!enabled) {
    if (meta?.model) metaParts.push(meta.model)
    metaParts.push('已停用')
  } else if (isManual) {
    metaParts.push('手动复制粘贴离线交接')
  } else if (!available) {
    metaParts.push('待在下方供应商完成连接')
  } else {
    if (meta?.model) metaParts.push(meta.model)
    if (meta?.dimensions) metaParts.push(`${meta.dimensions}d`)
    if (meta) metaParts.push(priceLabel(meta))
    else metaParts.push('已就绪')
  }
  const conciseMeta = metaParts.join(' · ')

  const icon = isManual ? (
    <Hand size={16} />
  ) : modality === 'embedding' ? (
    <Database size={16} />
  ) : modality === 'transcription' ? (
    <Mic size={16} />
  ) : modality === 'decision' ? (
    <Sparkles size={16} />
  ) : meta?.local ? (
    <Server size={16} />
  ) : isManaged ? (
    <Sparkles size={16} />
  ) : (
    <Cpu size={16} />
  )

  return (
    <>
      <article className={`in-channel-card mhub-dapp-card agent-row${isManaged ? ' custom-provider-row' : ''}${enabled ? '' : ' off'}`}>
        <div className="in-channel-top">
          <span className="in-icon-badge" aria-hidden="true">
            {icon}
          </span>
          <div className="grow" style={{ minWidth: 0 }}>
            <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
              <h3 className="in-channel-name">{displayName}</h3>
              {!isManual && <Tag tone="neutral">{MODALITY_LABELS[modality] ?? modality}</Tag>}
              <Tag tone={badgeTone}>{!enabled ? '已停用' : !available && !isManual ? '未就绪' : channelBadge}</Tag>
              {meta?.account_name && <Tag tone="neutral">{meta.account_name}</Tag>}
              <SaveMark state={mark} />
            </div>
            <p className={`tiny in-channel-meta ${enabled && !available && !isManual ? 'warn-text' : 'muted'}`}>
              {conciseMeta}
            </p>
          </div>
          {agent && (
            <Switch
              label={`启用 ${displayName}`}
              checked={agent.enabled}
              disabled={mark === 'saving'}
              onChange={(v) => void updateAgent({ enabled: v })}
            />
          )}
        </div>

        <ProviderTestFeedback result={testResult} />

        <div className="in-channel-actions">
          {!isManual && (
            <Button
              size="sm"
              variant="quiet"
              disabled={busy || testing || !available}
              onClick={onTest}
              aria-label={`测试 ${displayName}`}
            >
              <FlaskConical size={12} /> {testing ? '测试中…' : '测试连通'}
            </Button>
          )}
          {agent && (
            <Button
              size="sm"
              variant="quiet"
              aria-haspopup="dialog"
              aria-expanded={expanded}
              onClick={onToggleExpand}
            >
              <Shield size={12} /> 权限与限制
            </Button>
          )}
          {isManaged && onEdit && (
            <Button size="sm" variant="quiet" disabled={busy || testing} onClick={onEdit} aria-label={`编辑 ${displayName}`}>
              <Pencil size={12} /> 编辑
            </Button>
          )}
          {isManaged && onDelete && (
            <Button size="sm" variant="quiet" disabled={busy || testing} onClick={onDelete} aria-label={`移除 ${displayName}`}>
              <Trash2 size={12} /> 移除
            </Button>
          )}
        </div>
      </article>

      {agent && expanded && (
        <SideSheet title={`${displayName} · 记忆与权限`} onClose={onToggleExpand}>
          <div className="stack">
            <div className="companion-note">
              <strong>当前范围：</strong>
              {scopeText}
              {meta?.base_url ? <div className="tiny muted" style={{ marginTop: 4 }}>接口：{meta.base_url}</div> : null}
            </div>

            {!isManual && onChangeTrustTier && policy && (
              <div className="stack-sm">
                <div className="small">
                  <strong>隐私红线信任等级</strong>
                </div>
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
                <strong className="small">允许读取的记忆分类</strong>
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
                    全禁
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
              <span className="small muted">
                {agent.includeInferred ? '允许参考未确认的 AI 推测与旁证' : '仅使用已确认的客观记忆'}
              </span>
              <Switch
                label={`${displayName} 包含推测`}
                checked={agent.includeInferred}
                disabled={!agent.enabled || mark === 'saving'}
                onChange={(v) => void updateAgent({ includeInferred: v })}
              />
            </div>

            <div className="row">
              <Link className="btn btn-quiet btn-sm" to="/observe?tab=memory" onClick={onToggleExpand}>
                去观察面板调整全局记忆规则 →
              </Link>
            </div>
          </div>
        </SideSheet>
      )}
    </>
  )
}
