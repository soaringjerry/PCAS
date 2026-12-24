import { Link } from 'react-router'
import { Sparkles } from 'lucide-react'
import type { PoolStatus, RoutingPolicy, SelectionDecision } from '../../domain/inputs'
import type { RoleProfile } from '../../domain/team'
import { Button, Spinner, Switch, Tag } from '../ui'

const ROLE_LABELS: Record<string, string> = {
  secretary: '日常对话前台',
  deputy: '副手深度执行',
  background: '后台整理 · 做梦 · 逛街',
  private: '隐私与本地专场',
}

const ROLE_HINTS: Record<string, string> = {
  secretary: '大厅与工作区日常聊天、工具调度与自检',
  deputy: '长文起草、方案拆解与多步深度任务',
  background: '记忆抽取、夜间私房日记、好奇心夜读与图谱编织',
  private: '命中隐私红线或本地专属分组时优先调用',
}

interface ModelRoutingControlCardProps {
  pool: PoolStatus | null
  poolLoading: boolean
  poolError: string
  sliderPct: number
  simHighBudget: boolean
  simDecision: SelectionDecision | null
  customTierRoles: RoleProfile[]
  onRetry: () => void
  onSaveRouting: (next: RoutingPolicy) => void
  onSliderChange: (pct: number) => void
  onToggleSimHighBudget: (checked: boolean) => void
}

export function ModelRoutingControlCard({
  pool,
  poolLoading,
  poolError,
  sliderPct,
  simHighBudget,
  simDecision,
  customTierRoles,
  onRetry,
  onSaveRouting,
  onSliderChange,
  onToggleSimHighBudget,
}: ModelRoutingControlCardProps) {
  if (poolLoading && !pool) {
    return (
      <div className="sheet-pad mem-state" role="status">
        <Spinner /> 正在读取四大场景模型路由与生效状态…
      </div>
    )
  }

  if (poolError && !pool) {
    return (
      <div className="sheet-pad stack-sm">
        <p className="form-error" role="alert">
          {poolError}
        </p>
        <div>
          <Button size="sm" onClick={onRetry}>
            重试读取路由
          </Button>
        </div>
      </div>
    )
  }

  if (!pool) return null

  const previewByRole = new Map((pool.previews ?? []).map((pr) => [pr.role, pr]))
  const activeCandidates = pool.providers.filter((p) => p.enabled && p.available)

  return (
    <div className="hub-command-deck stack">
      <div className="spread" style={{ gap: 10, flexWrap: 'wrap' }}>
        <div>
          <h3 className="hub-deck-title">四大场景模型总控</h3>
          <div className="tiny muted">
            所有前台对话、副手执行与夜间做梦/好奇心后台任务统一在此指定或自动调度，告别多处分散选择。
          </div>
        </div>
        <Tag tone={pool.routing.auto_enabled ? 'info' : 'neutral'}>
          {pool.routing.auto_enabled ? `智能调度已开 · ${pool.routing.budget_downgrade_pct}% 预算降级` : '固定指派模式'}
        </Tag>
      </div>

      {/* 2x2 Unified Selector + Live Effective Resolution Cards */}
      <div className="hub-role-grid" role="group" aria-label="四大场景模型选择">
        {(['secretary', 'deputy', 'background', 'private'] as const).map((role) => {
          const field = `${role}_provider` as keyof RoutingPolicy
          const curVal = (pool.routing[field] as string) || 'auto'
          const preview = previewByRole.get(role)
          const pinnedMissing = curVal !== 'auto' && !activeCandidates.some((p) => p.id === curVal)
          return (
            <div key={role} className="hub-role-card">
              <div className="spread" style={{ gap: 6 }}>
                <strong className="small">{ROLE_LABELS[role]}</strong>
                {preview?.local ? (
                  <Tag tone="success">本地</Tag>
                ) : curVal === 'auto' ? (
                  <Tag tone="neutral">自动</Tag>
                ) : (
                  <Tag tone="info">已锁定</Tag>
                )}
              </div>
              <div className="tiny muted">{ROLE_HINTS[role]}</div>
              <select
                className="input"
                aria-label={`${ROLE_LABELS[role]}模型选择`}
                value={curVal}
                onChange={(e) => onSaveRouting({ ...pool.routing, [field]: e.target.value })}
              >
                <option value="auto">自动选择（推荐）</option>
                {pinnedMissing && <option value={curVal}>{curVal}（当前未就绪）</option>}
                {activeCandidates.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name} ({p.model || p.id})
                  </option>
                ))}
              </select>
              <div className="hub-role-effective tiny">
                <span className="muted">当前生效：</span>
                <strong>{preview?.provider_name || '暂无可用模型'}</strong>
                {preview?.model ? <code className="muted"> {preview.model}</code> : null}
                {preview?.reason ? <div className="muted">{preview.reason}</div> : null}
              </div>
            </div>
          )
        })}
      </div>

      {customTierRoles.length > 0 && (
        <div className="callout tiny" role="note">
          有 {customTierRoles.length} 个团队角色单独指定了档位偏好（
          {customTierRoles
            .slice(0, 3)
            .map((r) => r.name)
            .join('、')}
          {customTierRoles.length > 3 ? ' 等' : ''}），会优先于上方默认场景 · <Link to="/settings?tab=team">查看团队角色 ›</Link>
        </div>
      )}

      {/* Compact Auto-Routing & Budget Downgrade Controls */}
      <div className="hub-routing-box">
        <div className="hub-switch-grid">
          <div className="hub-switch-row">
            <Switch
              label="启用预算感知自动路由"
              checked={pool.routing.auto_enabled}
              onChange={(v) => onSaveRouting({ ...pool.routing, auto_enabled: v })}
            />
            <div>
              <strong className="small">启用多模型自动调度</strong>
              <div className="tiny muted">按场景自动挑最合适的模型；关闭后仅按上方选定的固定模型执行。</div>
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
              <div className="tiny muted">抽取、做梦日记、好奇心夜读等后台任务优先走 ChatGPT 订阅、免费或本地模型，不乱烧按量旗舰。</div>
            </div>
          </div>
        </div>

        <div className="hub-slider-row">
          <div className="spread" style={{ flexWrap: 'wrap', gap: 8 }}>
            <label htmlFor="budget-downgrade-slider" className="small">
              <strong>预算自动降级保护线</strong>
            </label>
            <div className="row" style={{ gap: 10, flexWrap: 'wrap' }}>
              <Tag tone="warning">{sliderPct > 0 ? `当日达 ${sliderPct}% 自动切轻量模型` : '已关闭自动降级'}</Tag>
              <label className="hub-check-inline">
                <input type="checkbox" checked={simHighBudget} onChange={(e) => onToggleSimHighBudget(e.target.checked)} />
                <span className="tiny">模拟 88% 预算预演</span>
              </label>
            </div>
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
          {simHighBudget && simDecision && (
            <div className="callout tiny">
              <strong>
                <Sparkles size={13} style={{ verticalAlign: '-2px' }} /> 88% 预算下副手自动降级结果：
              </strong>{' '}
              <span>
                {simDecision.provider_name}（{simDecision.model}）— {simDecision.reason}
              </span>
            </div>
          )}
        </div>
      </div>
    </div>
  )
}
