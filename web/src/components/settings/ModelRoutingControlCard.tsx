import { useState } from 'react'
import { Link } from 'react-router'
import { Settings2, Sliders } from 'lucide-react'
import type { PoolStatus, RoutingPolicy } from '../../domain/inputs'
import type { RoleProfile } from '../../domain/team'
import { SideSheet } from '../Overlay'
import { Button, Spinner, Switch, Tag } from '../ui'

const ROLE_LABELS: Record<string, string> = {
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
}: ModelRoutingControlCardProps) {
  const [policyOpen, setPolicyOpen] = useState(false)

  if (poolLoading && !pool) {
    return (
      <article className="in-channel-card mhub-dapp-card" role="status">
        <div className="row small muted">
          <Spinner /> 正在读取场景分工…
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
            重试读取路由
          </Button>
        </div>
      </article>
    )
  }

  if (!pool) return null

  const previewByRole = new Map((pool.previews ?? []).map((pr) => [pr.role, pr]))
  const activeCandidates = pool.providers.filter((p) => p.enabled && p.available)

  return (
    <>
      <article className="in-channel-card mhub-dapp-card">
        <div className="in-channel-top">
          <span className="in-icon-badge" aria-hidden="true">
            <Sliders size={16} />
          </span>
          <div className="grow" style={{ minWidth: 0 }}>
            <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
              <h3 className="in-channel-name">场景分工</h3>
              <Tag tone={pool.routing.auto_enabled ? 'success' : 'neutral'}>
                {pool.routing.auto_enabled ? `自动调度 · ${pool.routing.budget_downgrade_pct}% 降级` : '固定指派'}
              </Tag>
            </div>
            <p className="tiny muted in-channel-meta">按四个场景分别指定模型或交由预算智能调度。</p>
          </div>
        </div>

        <div className="mhub-scene-grid" role="group" aria-label="四大场景模型选择">
          {(['secretary', 'deputy', 'background', 'private'] as const).map((role) => {
            const field = `${role}_provider` as keyof RoutingPolicy
            const curVal = (pool.routing[field] as string) || 'auto'
            const preview = previewByRole.get(role)
            const pinnedMissing = curVal !== 'auto' && !activeCandidates.some((p) => p.id === curVal)
            return (
              <label key={role} className="mhub-scene-slot">
                <span className="mhub-scene-label">
                  <span>{ROLE_LABELS[role]}</span>
                  {curVal === 'auto' && preview?.provider_name && (
                    <span className="mhub-scene-hint">{preview.provider_name}</span>
                  )}
                </span>
                <select
                  className="input mhub-scene-select"
                  aria-label={`${ROLE_LABELS[role]}模型选择`}
                  value={curVal}
                  onChange={(e) => onSaveRouting({ ...pool.routing, [field]: e.target.value })}
                >
                  <option value="auto">自动调度（推荐）</option>
                  {pinnedMissing && <option value={curVal}>{curVal}（未就绪）</option>}
                  {activeCandidates.map((p) => (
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

        <div className="in-channel-actions">
          <Button size="sm" variant="quiet" aria-haspopup="dialog" onClick={() => setPolicyOpen(true)}>
            <Settings2 size={12} /> 调度与降级策略
          </Button>
          {customTierRoles.length > 0 && (
            <div className="tiny muted" role="note">
              有 {customTierRoles.length} 个角色设了自己的档位 · <Link to="/settings?tab=team">查看 ›</Link>
            </div>
          )}
        </div>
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
                  <div className="tiny muted">当 5 小时/7 天订阅窗口达到上限且账户仍有可用积分（未触发消费限额）时，允许后台任务继续消耗积分运行。</div>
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
