import { useState } from 'react'
import { Link } from 'react-router'
import { Database, Eye, Lock, Mic, Settings2, Sliders, Sparkles } from 'lucide-react'
import type { PoolProviderView, PoolStatus, RoutingPolicy } from '../../domain/inputs'
import type { RoleProfile } from '../../domain/team'
import { SideSheet } from '../Overlay'
import { Button, Spinner, Switch, Tag } from '../ui'

const CHAT_ROLE_LABELS: Record<string, string> = {
  secretary: '日常对话前台',
  deputy: '副手深度执行',
  background: '后台整理 · 做梦 · 逛街',
  private: '隐私与本地专场',
}

interface ModelRoutingControlCardProps {
  pool: PoolStatus | null
  poolLoading: boolean
  poolError: string
  sliderPct: number
  customTierRoles: RoleProfile[]
  onRetry: () => void
  onSaveRouting: (next: RoutingPolicy) => void
  onSliderChange: (pct: number) => void
  onOpenEmbeddingGuard: () => void
  onOpenLegacyASR?: () => void
  onOpenLegacyDecision?: () => void
}

export function ModelRoutingControlCard({
  pool,
  poolLoading,
  poolError,
  sliderPct,
  customTierRoles,
  onRetry,
  onSaveRouting,
  onSliderChange,
  onOpenEmbeddingGuard,
  onOpenLegacyASR,
  onOpenLegacyDecision,
}: ModelRoutingControlCardProps) {
  const [policyOpen, setPolicyOpen] = useState(false)

  if (poolLoading && !pool) {
    return (
      <article className="in-channel-card mhub-dapp-card" role="status">
        <div className="row small muted">
          <Spinner /> 正在读取模型排班…
        </div>
      </article>
    )
  }

  if (poolError && !pool) {
    return (
      <article className="in-channel-card mhub-dapp-card">
        <p className="form-error small" role="alert">
          {poolError}
        </p>
        <div className="in-channel-actions">
          <Button size="sm" onClick={onRetry}>
            重试读取排班
          </Button>
        </div>
      </article>
    )
  }

  if (!pool) return null

  const previewByRole = new Map((pool.previews ?? []).map((pr) => [pr.role, pr]))
  const catalog: PoolProviderView[] = Array.isArray(pool.catalog) && pool.catalog.length > 0 ? pool.catalog : pool.providers
  const chatCandidates = pool.providers.filter((p) => p.enabled && p.available)
  const visionCandidates = chatCandidates.filter((p) => p.vision)
  const embeddingModels = catalog.filter((p) => p.modality === 'embedding')
  const asrModels = catalog.filter((p) => p.modality === 'transcription' && p.enabled && p.available)
  const decisionModels = catalog.filter((p) => p.modality === 'decision' && p.enabled && p.available)

  const activeEmbeddingId = pool.active_slots?.embedding_provider || pool.routing.embedding_provider || ''
  const activeEmbedding = embeddingModels.find((m) => m.id === activeEmbeddingId)
  const activeASRId = pool.routing.transcription_provider || pool.active_slots?.transcription_provider || ''
  const activeDecisionVal = pool.routing.decision_provider || 'auto'
  const activeVisionVal = pool.routing.vision_provider || 'auto'
  const activeVisionModel = chatCandidates.find((p) => p.id === pool.active_slots?.vision_provider)

  return (
    <>
      <article className="in-channel-card mhub-dapp-card mhub-routing-full">
        <div className="in-channel-top">
          <span className="in-icon-badge" aria-hidden="true">
            <Sliders size={16} />
          </span>
          <div className="grow" style={{ minWidth: 0 }}>
            <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
              <h3 className="in-channel-name">全能力排班表</h3>
              <Tag tone={pool.routing.auto_enabled ? 'success' : 'neutral'}>
                {pool.routing.auto_enabled ? `自动调度 · ${pool.routing.budget_downgrade_pct}% 降级` : '固定指派'}
              </Tag>
            </div>
            <p className="tiny muted in-channel-meta">
              对话、看图、语音、快筛与记忆向量全在这里一眼看清并分配；密钥和模型库在下方管理。
            </p>
          </div>
          <Button size="sm" variant="quiet" aria-haspopup="dialog" onClick={() => setPolicyOpen(true)}>
            <Settings2 size={12} /> 调度与降级策略
          </Button>
        </div>

        {/* Sub-group A: Chat & Reasoning Scenes */}
        <div className="stack-sm" style={{ gap: 6 }}>
          <div className="tiny muted" style={{ fontWeight: 600 }}>
            对话与思考
          </div>
          <div className="mhub-scene-grid" role="group" aria-label="四大场景模型选择">
            {(['secretary', 'deputy', 'background', 'private'] as const).map((role) => {
              const field = `${role}_provider` as keyof RoutingPolicy
              const curVal = (pool.routing[field] as string) || 'auto'
              const preview = previewByRole.get(role)
              const pinnedMissing = curVal !== 'auto' && !chatCandidates.some((p) => p.id === curVal)
              return (
                <label key={role} className="mhub-scene-slot">
                  <span className="mhub-scene-label">
                    <span>{CHAT_ROLE_LABELS[role]}</span>
                    {curVal === 'auto' && preview?.provider_name && (
                      <span className="mhub-scene-hint">{preview.provider_name}</span>
                    )}
                  </span>
                  <select
                    className="input mhub-scene-select"
                    aria-label={`${CHAT_ROLE_LABELS[role]}模型选择`}
                    value={curVal}
                    onChange={(e) => onSaveRouting({ ...pool.routing, [field]: e.target.value })}
                  >
                    <option value="auto">自动调度（推荐）</option>
                    {pinnedMissing && <option value={curVal}>{curVal}（未就绪）</option>}
                    {chatCandidates.map((p) => (
                      <option key={p.id} value={p.id}>
                        {p.name}
                        {p.model ? ` · ${p.model}` : ''}
                      </option>
                    ))}
                  </select>
                </label>
              )
            })}
          </div>
        </div>

        {/* Sub-group B: Multimodal & Specialist Capabilities */}
        <div className="stack-sm" style={{ gap: 6, paddingTop: 6, borderTop: '1px solid var(--sep)' }}>
          <div className="tiny muted" style={{ fontWeight: 600 }}>
            多模态与专项能力
          </div>
          <div className="mhub-scene-grid" role="group" aria-label="多模态与专项模型选择">
            {/* Vision slot */}
            <label className="mhub-scene-slot">
              <span className="mhub-scene-label">
                <span className="row" style={{ gap: 4 }}>
                  <Eye size={12} aria-hidden /> 看图 / 视觉
                </span>
                {activeVisionVal === 'auto' && activeVisionModel && (
                  <span className="mhub-scene-hint">{activeVisionModel.name}</span>
                )}
              </span>
              <select
                className="input mhub-scene-select"
                aria-label="看图视觉模型选择"
                value={activeVisionVal}
                onChange={(e) =>
                  onSaveRouting({ ...pool.routing, vision_provider: e.target.value === 'auto' ? '' : e.target.value })
                }
              >
                <option value="auto">跟随主力对话模型（自动）</option>
                {visionCandidates.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name} · {p.model}
                  </option>
                ))}
              </select>
            </label>

            {/* Transcription (ASR) slot */}
            <div className="mhub-scene-slot">
              <span className="mhub-scene-label">
                <span className="row" style={{ gap: 4 }}>
                  <Mic size={12} aria-hidden /> 语音识别
                </span>
                {onOpenLegacyASR && (
                  <button type="button" className="link-btn tiny" onClick={onOpenLegacyASR}>
                    高级
                  </button>
                )}
              </span>
              <select
                className="input mhub-scene-select"
                aria-label="语音识别模型选择"
                value={pool.routing.transcription_provider || (activeASRId ? activeASRId : '')}
                onChange={(e) => onSaveRouting({ ...pool.routing, transcription_provider: e.target.value })}
              >
                <option value="">{asrModels.length > 0 ? '自动选用已启用语音模型' : '未配置（去模型库添加语音模型）'}</option>
                {asrModels.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name} · {p.model}
                  </option>
                ))}
              </select>
            </div>

            {/* Decision (JEV) slot */}
            <div className="mhub-scene-slot">
              <span className="mhub-scene-label">
                <span className="row" style={{ gap: 4 }}>
                  <Sparkles size={12} aria-hidden /> 证据快筛
                </span>
                {onOpenLegacyDecision && (
                  <button type="button" className="link-btn tiny" onClick={onOpenLegacyDecision}>
                    高级
                  </button>
                )}
              </span>
              <select
                className="input mhub-scene-select"
                aria-label="证据快筛模型选择"
                value={activeDecisionVal}
                onChange={(e) =>
                  onSaveRouting({ ...pool.routing, decision_provider: e.target.value === 'auto' ? '' : e.target.value })
                }
              >
                <option value="auto">自动（已配 OpenRouter 默认启用）</option>
                <option value="off">已停用</option>
                {decisionModels.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name} · {p.model}
                  </option>
                ))}
              </select>
            </div>

            {/* Embedding (Protected / Locked) slot */}
            <div className="mhub-scene-slot mhub-embed-locked">
              <span className="mhub-scene-label">
                <span className="row" style={{ gap: 4 }}>
                  <Database size={12} aria-hidden /> 记忆向量
                </span>
                <span className="tiny warn-text row" style={{ gap: 3 }}>
                  <Lock size={11} aria-hidden /> 慎换
                </span>
              </span>
              <div className="mhub-embed-lock-box">
                <div className="grow" style={{ minWidth: 0 }}>
                  <div className="small" style={{ fontWeight: 600, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                    {activeEmbedding ? `${activeEmbedding.name} · ${activeEmbedding.model}` : activeEmbeddingId || '未配置向量模型'}
                  </div>
                  <div className="tiny muted">更换后需重建历史向量，避免频繁修改</div>
                </div>
                <Button size="sm" variant="quiet" aria-haspopup="dialog" onClick={onOpenEmbeddingGuard}>
                  切换 / 迁移
                </Button>
              </div>
            </div>
          </div>
        </div>

        {customTierRoles.length > 0 && (
          <div className="in-channel-actions">
            <div className="tiny muted" role="note">
              有 {customTierRoles.length} 个角色设了自己的档位 · <Link to="/settings?tab=team">查看 ›</Link>
            </div>
          </div>
        )}
      </article>

      {policyOpen && (
        <SideSheet title="自动调度与预算保护" onClose={() => setPolicyOpen(false)}>
          <div className="stack">
            <div className="hub-routing-box">
              <div className="hub-switch-row">
                <Switch
                  label="启用预算感知自动路由"
                  checked={pool.routing.auto_enabled}
                  onChange={(v) => onSaveRouting({ ...pool.routing, auto_enabled: v })}
                />
                <div>
                  <strong className="small">启用多模型自动调度</strong>
                  <div className="tiny muted">按任务轻重自动挑选合适的模型；关闭后仅按外层场景指定的模型执行。</div>
                </div>
              </div>

              <div className="hub-switch-row">
                <Switch
                  label="后台记忆整理优先本地或免费模型"
                  checked={pool.routing.prefer_local_background}
                  onChange={(v) => onSaveRouting({ ...pool.routing, prefer_local_background: v })}
                />
                <div>
                  <strong className="small">后台优先免费 / 订阅 / 本地通道</strong>
                  <div className="tiny muted">抽取、夜间私房日记、好奇心逛街优先走订阅、免费或本地模型，不消耗按量旗舰。</div>
                </div>
              </div>

              <div className="hub-switch-row">
                <Switch
                  label="订阅窗口用满后允许后台使用 ChatGPT 积分"
                  checked={Boolean(pool.routing.allow_codex_credits)}
                  onChange={(v) => onSaveRouting({ ...pool.routing, allow_codex_credits: v })}
                />
                <div>
                  <strong className="small">额度用满后允许后台使用 ChatGPT 积分</strong>
                  <div className="tiny muted">当 5 小时/7 天订阅窗口达到上限且账户仍有可用积分（未触发消费限额）时，允许后台任务继续消耗积分运行（也可在下方 ChatGPT 订阅卡片直接切换）。</div>
                </div>
              </div>

              <div className="hub-slider-row">
                <div className="spread" style={{ flexWrap: 'wrap', gap: 8 }}>
                  <label htmlFor="budget-downgrade-slider" className="small">
                    <strong>预算自动降级保护线</strong>
                  </label>
                  <Tag tone="warning">{sliderPct > 0 ? `达每日上限 ${sliderPct}% 切轻量模型` : '已关闭自动降级'}</Tag>
                </div>
                <input
                  id="budget-downgrade-slider"
                  type="range"
                  min={0}
                  max={100}
                  step={5}
                  value={sliderPct}
                  onChange={(e) => onSliderChange(Number(e.target.value))}
                />
              </div>
            </div>
          </div>
        </SideSheet>
      )}
    </>
  )
}
