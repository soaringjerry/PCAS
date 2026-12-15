import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router'
import { CheckCircle2, FlaskConical, Pencil, Plus, Sparkles, Trash2, XCircle } from 'lucide-react'
import {
  providerInputPrice,
  providerOutputPrice,
  type OpenRouterStatus,
  type PoolProviderView,
  type PoolStatus,
  type ProviderTestResult,
  type RoutingPolicy,
  type SelectionDecision,
} from '../../domain/inputs'
import { memoryKindLabel } from '../../domain/labels'
import { spentToday } from '../../domain/lines'
import { formatCost } from '../../domain/observe'
import type { Agent, MemoryKind } from '../../domain/types'
import { api } from '../../store/api'
import { useStore } from '../../store/context'
import { useShell } from '../../store/shell'
import { useToast } from '../../store/toast'
import { ChatGPTConnection } from '../ChatGPTConnection'
import { OpenAIConnection } from '../OpenAIConnection'
import { Stepper } from '../controls'
import { Button, Fold, Progress, SaveMark, Sheet, Spinner, Switch, Tag, type SaveState } from '../ui'
import { DecisionProviderCard } from './DecisionProviderCard'
import { ModelProviderSheet } from './ModelProviderSheet'
import { OpenRouterHubCard } from './OpenRouterHubCard'
import { SearchProviderCard } from './SearchProviderCard'
import { TranscriptionProviderCard } from './TranscriptionProviderCard'

const money = (n: number) => (n === 0 ? '$0' : formatCost(n))
const channelText = { mcp: 'MCP', api: '按量计费', manual: '不调用模型' } as const

const ROLE_LABELS: Record<string, string> = {
  secretary: '日常秘书',
  deputy: '副手深度执行',
  background: '后台记忆整理',
  private: '隐私 / 本地场景',
}

const TIER_LABELS: Record<string, string> = {
  local: '本地零费',
  fast: '轻量高速',
  balanced: '均衡主力',
  reasoning: '深度推理',
}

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

function BudgetCard() {
  const { state, dispatch } = useStore()
  const [mark, run] = useSaving()
  const s = state.settings
  const spent = spentToday(state)
  const breakdown = state.budgetBreakdown
  return (
    <div className="budget">
      <div className="setting">
        <div className="setting-text">
          <div className="ink">
            每日模型额度上限
            <SaveMark state={mark} />
          </div>
          <div className="small muted">今天已用和已预留 {money(spent)}，按你填的单价估算，不是供应商账单。</div>
          {breakdown && (breakdown.total > 0 || breakdown.cacheSavings > 0) && (
            <div className="tiny muted">
              按量 API {money(breakdown.apiSettled)} · 订阅折算 {money(breakdown.subscriptionEst)}
              {breakdown.held > 0 ? ` · 预留未结算 ${money(breakdown.held)}` : ''}
              {breakdown.cacheSavings > 0 ? ` · 缓存省 ${money(breakdown.cacheSavings)}` : ''}
            </div>
          )}
        </div>
        <Stepper label="每日额度" prefix="$" value={s.dailyBudget} onChange={(v) => void run(() => dispatch({ type: 'updateSettings', patch: { dailyBudget: v } }))} />
      </div>
      <Progress value={s.dailyBudget > 0 ? Math.min(1, spent / s.dailyBudget) : 0} />
      <div className="spread" style={{ gap: 8, flexWrap: 'wrap' }}>
        <p className="tiny muted">每天 0 点（{s.timezone ?? 'UTC'}）重置。按量 API 与订阅通道折算值均计入此保护上限，防止后台任务刷爆额度。</p>
        <Link className="tiny" to="/observe?tab=usage">
          查看花费趋势与调用明细 →
        </Link>
      </div>
    </div>
  )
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

function AgentRow({
  agent,
  meta,
  busy,
  testing,
  testResult,
  onTest,
  onEdit,
  onDelete,
}: {
  agent: Agent
  meta?: PoolProviderView
  busy: boolean
  testing: boolean
  testResult?: ProviderTestResult
  onTest: () => void
  onEdit?: () => void
  onDelete?: () => void
}) {
  const { dispatch } = useStore()
  const [mark, run] = useSaving()
  const update = (patch: Partial<Agent>) => run(() => dispatch({ type: 'updateAgent', id: agent.id, patch }))
  const displayName = meta?.name || agent.name
  const kinds = (Object.keys(memoryKindLabel) as MemoryKind[]).filter((k) => agent.memoryKinds.includes(k))
  const scope = kinds.length ? `能看 ${kinds.map((k) => memoryKindLabel[k]).join('、')}${agent.includeInferred ? '，含未确认推测' : ''}` : '不给它看记忆'
  const statusDesc = !agent.enabled
    ? '已停用，秘书和副手不会用它'
    : agent.channel === 'manual'
      ? '由你复制给别的 AI，再把回答贴回来'
      : agent.available
        ? '已启用，秘书和副手可以把事交给它'
        : '已启用，但它的连接还没配置好，在下方展开账号或接口完成连接'

  return (
    <div className={`agent-row${meta?.managed ? ' custom-provider-row' : ''}${agent.enabled ? '' : ' off'}`}>
      <div className="setting">
        <div className="setting-text">
          <div className="ink">
            <h3>{displayName}</h3>
            <Tag tone="info">{agent.protocol === 'codex' || agent.protocol === 'siwc' ? '订阅' : channelText[agent.channel]}</Tag>
            {meta?.tier && <Tag tone="neutral">{TIER_LABELS[meta.tier] ?? meta.tier}</Tag>}
            {meta?.local && <Tag tone="neutral">本地</Tag>}
            {meta?.search && <Tag tone="neutral">联网</Tag>}
            {meta?.vision && meta.managed && <Tag tone="neutral">视觉</Tag>}
            {meta?.uncensored && <Tag tone="neutral">隐私</Tag>}
            {meta?.model && <code className="tiny muted">{meta.model}</code>}
            <SaveMark state={mark} />
          </div>
          <div className={`small ${agent.enabled && !agent.available && agent.channel !== 'manual' ? 'warn-text' : 'muted'}`}>
            {statusDesc}
            {meta?.managed && meta.base_url ? ` · ${meta.base_url}` : ''}
            {meta ? ` · ${priceLabel(meta)}` : ''}
          </div>
        </div>
        <div className="agent-row-actions">
          {agent.channel !== 'manual' && (
            <Button
              size="sm"
              variant="quiet"
              disabled={busy || testing || !agent.available}
              onClick={onTest}
              aria-label={`测试 ${displayName}`}
            >
              <FlaskConical size={13} /> {testing ? '测试中…' : '测试连通'}
            </Button>
          )}
          {meta?.managed && onEdit && (
            <Button size="sm" variant="quiet" disabled={busy || testing} onClick={onEdit} aria-label={`编辑 ${displayName}`}>
              <Pencil size={13} /> 编辑
            </Button>
          )}
          {meta?.managed && onDelete && (
            <Button size="sm" variant="quiet" disabled={busy || testing} onClick={onDelete} aria-label={`移除 ${displayName}`}>
              <Trash2 size={13} /> 移除
            </Button>
          )}
          <Switch label={`启用 ${displayName}`} checked={agent.enabled} disabled={mark === 'saving'} onChange={(v) => void update({ enabled: v })} />
        </div>
      </div>
      <ProviderTestFeedback result={testResult} />
      <div className="scope-toggle" style={{ cursor: 'default' }}>
        <span>记忆可见范围</span>
        <span className="muted grow">{scope}</span>
        <Link className="btn btn-quiet btn-sm" to="/observe?tab=memory">
          去观察面板调整
        </Link>
      </div>
    </div>
  )
}

function CustomProviderRow({
  provider,
  busy,
  testing,
  testResult,
  onTest,
  onEdit,
  onDelete,
}: {
  provider: PoolProviderView
  busy: boolean
  testing: boolean
  testResult?: ProviderTestResult
  onTest: () => void
  onEdit: () => void
  onDelete: () => void
}) {
  return (
    <div className="agent-row custom-provider-row">
      <div className="setting">
        <div className="setting-text">
          <div className="ink">
            <h3>{provider.name}</h3>
            <Tag tone={provider.available ? 'success' : 'warning'}>{provider.available ? '可用' : '未就绪'}</Tag>
            <Tag tone="info">{TIER_LABELS[provider.tier] ?? provider.tier}</Tag>
            {provider.local && <Tag tone="neutral">本地</Tag>}
            {provider.search && <Tag tone="neutral">联网</Tag>}
            {provider.vision && <Tag tone="neutral">视觉</Tag>}
            {provider.uncensored && <Tag tone="neutral">隐私</Tag>}
          </div>
          <div className="small muted">
            模型 <code>{provider.model}</code>
            {provider.base_url ? ` · ${provider.base_url}` : ''} · {priceLabel(provider)}
          </div>
        </div>
        <div className="agent-row-actions">
          <Button
            size="sm"
            variant="quiet"
            disabled={busy || testing || !provider.available}
            onClick={onTest}
            aria-label={`测试 ${provider.name}`}
          >
            <FlaskConical size={13} /> {testing ? '测试中…' : '测试连通'}
          </Button>
          <Button size="sm" variant="quiet" disabled={busy || testing} onClick={onEdit} aria-label={`编辑 ${provider.name}`}>
            <Pencil size={13} /> 编辑
          </Button>
          <Button size="sm" variant="quiet" disabled={busy || testing} onClick={onDelete} aria-label={`移除 ${provider.name}`}>
            <Trash2 size={13} /> 移除
          </Button>
        </div>
      </div>
      <ProviderTestFeedback result={testResult} />
    </div>
  )
}

/**
 * Single authoritative hub for ALL models, subscriptions, custom providers,
 * daily budget, and budget-aware auto-routing — with one unified provider list
 * and one drawer for adding/editing providers.
 */
export function ModelsRoutingHub({ expandPool = false }: { expandPool?: boolean }) {
  const { state, refresh } = useStore()
  const { roster } = useShell()
  const toast = useToast()

  const customTierRoles = useMemo(() => {
    if (!roster) return []
    return [...roster.core, ...roster.shopkeepers, ...roster.areas].filter((r) => Boolean(r.preferredTier))
  }, [roster])

  const [pool, setPool] = useState<PoolStatus | null>(null)
  const [poolLoading, setPoolLoading] = useState(true)
  const [poolError, setPoolError] = useState('')
  const [busy, setBusy] = useState(false)
  const [drawer, setDrawer] = useState<'add' | PoolProviderView | null>(null)
  const [testingIds, setTestingIds] = useState<Record<string, boolean>>({})
  const [testResults, setTestResults] = useState<Record<string, ProviderTestResult>>({})
  const [modalitySignal, setModalitySignal] = useState(0)
  const [openRouterConfigured, setOpenRouterConfigured] = useState(false)

  // Local slider value with debounce to prevent racing PUT storms while dragging.
  const [sliderPct, setSliderPct] = useState<number>(80)
  const sliderTimer = useRef<number>(undefined)

  // Budget simulation preview
  const [simHighBudget, setSimHighBudget] = useState(false)
  const [simDecision, setSimDecision] = useState<SelectionDecision | null>(null)

  const loadPool = useCallback(async () => {
    setPoolLoading(true)
    setPoolError('')
    try {
      const next = await api<PoolStatus>('/v1/models/pool')
      if (!next || !Array.isArray(next.providers) || !next.routing) {
        setPool(null)
        setPoolError('模型池暂不可用')
        return
      }
      setPool(next)
      setSliderPct(next.routing.budget_downgrade_pct ?? 80)
    } catch (e) {
      setPoolError(e instanceof Error ? e.message : '模型池加载失败')
    } finally {
      setPoolLoading(false)
    }
  }, [])

  useEffect(() => {
    let alive = true
    api<PoolStatus>('/v1/models/pool')
      .then((next) => {
        if (!alive) return
        if (!next || !Array.isArray(next.providers) || !next.routing) {
          setPool(null)
          setPoolError('模型池暂不可用')
          setPoolLoading(false)
          return
        }
        setPool(next)
        setSliderPct(next.routing.budget_downgrade_pct ?? 80)
        setPoolError('')
        setPoolLoading(false)
      })
      .catch((e: Error) => {
        if (!alive) return
        setPoolError(e.message || '模型池加载失败')
        setPoolLoading(false)
      })
    return () => {
      alive = false
      window.clearTimeout(sliderTimer.current)
    }
  }, [])

  useEffect(() => {
    let alive = true
    api<OpenRouterStatus>('/v1/models/openrouter')
      .then((st) => {
        if (alive && st && typeof st.configured === 'boolean') setOpenRouterConfigured(st.configured)
      })
      .catch(() => {})
    return () => {
      alive = false
    }
  }, [modalitySignal, pool])

  useEffect(() => {
    if (!simHighBudget) return
    let alive = true
    api<SelectionDecision>('/v1/models/routing/preview', { role: 'deputy', budget_utilization: 0.88 })
      .then((d) => {
        if (alive) setSimDecision(d)
      })
      .catch(() => {
        if (alive) setSimDecision(null)
      })
    return () => {
      alive = false
    }
  }, [simHighBudget, pool])

  const saveRouting = useCallback(
    async (next: RoutingPolicy) => {
      try {
        const updated = await api<PoolStatus>('/v1/models/routing', next, 'PUT')
        setPool(updated)
        setSliderPct(updated.routing.budget_downgrade_pct)
        toast.show('模型自动调度策略已更新')
      } catch (e) {
        toast.show(e instanceof Error ? e.message : '保存路由策略失败')
      }
    },
    [toast],
  )

  const onSliderChange = (pct: number) => {
    setSliderPct(pct)
    window.clearTimeout(sliderTimer.current)
    if (!pool) return
    const nextPolicy = { ...pool.routing, budget_downgrade_pct: pct }
    sliderTimer.current = window.setTimeout(() => {
      void saveRouting(nextPolicy)
    }, 350)
  }

  const deletePoolProvider = async (p: PoolProviderView) => {
    setBusy(true)
    try {
      const updated = await api<PoolStatus>(`/v1/models/pool/${encodeURIComponent(p.id)}`, undefined, 'DELETE')
      setPool(updated)
      setTestResults((prev) => {
        const next = { ...prev }
        delete next[p.id]
        return next
      })
      toast.show(`已移除「${p.name}」`)
      void refresh()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '移除模型失败')
    } finally {
      setBusy(false)
    }
  }

  const testProvider = async (id: string, name: string, model = '', protocol = '') => {
    setTestingIds((prev) => ({ ...prev, [id]: true }))
    try {
      const res = await api<ProviderTestResult>(`/v1/models/pool/${encodeURIComponent(id)}/test`, {})
      setTestResults((prev) => ({ ...prev, [id]: res }))
    } catch (e) {
      setTestResults((prev) => ({
        ...prev,
        [id]: {
          ok: false,
          provider_id: id,
          provider_name: name,
          model,
          protocol,
          latency_ms: 0,
          error: e instanceof Error ? e.message : '连通测试失败',
        },
      }))
    } finally {
      setTestingIds((prev) => ({ ...prev, [id]: false }))
    }
  }

  const poolById = useMemo(() => {
    const map = new Map<string, PoolProviderView>()
    for (const p of pool?.providers ?? []) map.set(p.id, p)
    return map
  }, [pool])

  const visibleAgents = useMemo(
    () =>
      state.agents.filter((a) => {
        if (a.channel === 'manual' || poolById.has(a.id) || a.available || a.enabled) return true
        // Hide orphaned custom provider records retained only for historical run FKs.
        return !pool || pool.providers.length === 0
      }),
    [state.agents, pool, poolById],
  )
  const agentIds = useMemo(() => new Set(visibleAgents.map((a) => a.id)), [visibleAgents])
  const customProviders = useMemo(
    () => (pool?.providers ?? []).filter((p) => p.managed && !agentIds.has(p.id)),
    [pool, agentIds],
  )
  const existingProviderIds = useMemo(
    () => [...new Set([...visibleAgents.map((a) => a.id), ...(pool?.providers ?? []).map((p) => p.id)])],
    [visibleAgents, pool],
  )

  const usableCount =
    visibleAgents.filter((a) => a.enabled && a.available && a.channel !== 'manual').length +
    customProviders.filter((p) => p.enabled && p.available).length

  const canAddProvider = pool?.editable !== false

  return (
    <div className="stack">
      {/* 1. Daily Budget */}
      <Sheet>
        <BudgetCard />
      </Sheet>

      {/* 2. Unified Model Providers (Built-in + User-Added Custom Providers in ONE place) */}
      <section className="stack-sm">
        <div className="spread set-head-row">
          <div className="set-sub" style={{ margin: 0 }}>
            模型供应商
          </div>
          {canAddProvider && (
            <Button size="sm" variant="primary" onClick={() => setDrawer('add')}>
              <Plus size={14} /> 添加模型供应商
            </Button>
          )}
        </div>

        {(visibleAgents.length > 0 || customProviders.length > 0) && (
          <Sheet>
            {usableCount === 0 && (
              <p className="set-next">还没有配置好的模型，秘书没法回答。点右上角「添加模型供应商」或展开下方账号完成连接。</p>
            )}
            {visibleAgents.map((agent) => {
              const meta = poolById.get(agent.id)
              return (
                <AgentRow
                  key={agent.id}
                  agent={agent}
                  meta={meta}
                  busy={busy}
                  testing={Boolean(testingIds[agent.id])}
                  testResult={testResults[agent.id]}
                  onTest={() => void testProvider(agent.id, meta?.name || agent.name, meta?.model || '', agent.protocol || '')}
                  onEdit={meta?.managed ? () => setDrawer(meta) : undefined}
                  onDelete={meta?.managed ? () => void deletePoolProvider(meta) : undefined}
                />
              )
            })}
            {customProviders.map((provider) => (
              <CustomProviderRow
                key={provider.id}
                provider={provider}
                busy={busy}
                testing={Boolean(testingIds[provider.id])}
                testResult={testResults[provider.id]}
                onTest={() => void testProvider(provider.id, provider.name, provider.model, provider.protocol)}
                onEdit={() => setDrawer(provider)}
                onDelete={() => void deletePoolProvider(provider)}
              />
            ))}
          </Sheet>
        )}
      </section>

      {/* 3. Built-in Subscription Accounts, OpenRouter Hub, Embedding Vector Model, Speech Recognition & Web Search */}
      <section className="stack-sm">
        <div className="set-sub">账号连接、OpenRouter、向量、语音识别与联网搜索</div>
        <Sheet>
          {visibleAgents.length === 0 && customProviders.length === 0 && (
            <p className="set-next">还没有模型。点上方「添加模型供应商」，或连接下方任意一种即可开始。</p>
          )}
          <OpenRouterHubCard
            refreshSignal={modalitySignal}
            existingProviderIds={existingProviderIds}
            onPoolUpdated={(updated) => {
              setPool(updated)
              setSliderPct(updated.routing.budget_downgrade_pct ?? 80)
              setModalitySignal((n) => n + 1)
              void refresh()
            }}
            onModalityUpdated={() => {
              setModalitySignal((n) => n + 1)
              void refresh()
            }}
          />
          <ChatGPTConnection />
          <OpenAIConnection refreshSignal={modalitySignal} openRouterKeyAvailable={openRouterConfigured} />
          <DecisionProviderCard refreshSignal={modalitySignal} onChanged={() => setModalitySignal((n) => n + 1)} />
          <TranscriptionProviderCard
            refreshSignal={modalitySignal}
            onChanged={() => {
              setModalitySignal((n) => n + 1)
              void refresh()
            }}
          />
          <SearchProviderCard />
        </Sheet>
      </section>

      {/* 3. Smart Auto-Routing & Budget Downgrade (No duplicate provider list or buried nested form) */}
      <section className="stack-sm">
        <div className="set-sub">自动调度与降级策略</div>
        <Sheet>
          <Fold
            key={expandPool ? 'pool-open' : 'pool-folded'}
            title="多模型池与智能自动调度"
            summary={
              pool
                ? `${pool.providers.length} 个模型 · ${pool.routing.auto_enabled ? `自动调度（${pool.routing.budget_downgrade_pct}% 降级）` : '手动模式'}`
                : '按角色与预算自动切换最合适的模型'
            }
            defaultOpen={expandPool}
          >
            <div className="hub-pool-panel">
              {poolLoading && !pool ? (
                <div className="mem-state" role="status">
                  <Spinner /> 正在加载调度策略与路由预览…
                </div>
              ) : poolError ? (
                <div className="stack-sm">
                  <p className="form-error" role="alert">
                    {poolError}
                  </p>
                  <div>
                    <Button size="sm" onClick={() => void loadPool()}>
                      重试
                    </Button>
                  </div>
                </div>
              ) : pool ? (
                <div className="stack">
                  {/* Routing Controls */}
                  <div className="hub-routing-box">
                    <div className="hub-switch-row">
                      <Switch
                        label="启用预算感知自动路由"
                        checked={pool.routing.auto_enabled}
                        onChange={(v) => void saveRouting({ ...pool.routing, auto_enabled: v })}
                      />
                      <div>
                        <strong className="small">启用多模型自动调度</strong>
                        <div className="tiny muted">按场景自动挑最合适的模型：后台高频整理省钱、副手起草用强模型、隐私优先本地。</div>
                      </div>
                    </div>

                    <div className="hub-switch-row">
                      <Switch
                        label="后台记忆整理优先本地或免费模型"
                        checked={pool.routing.prefer_local_background}
                        onChange={(v) => void saveRouting({ ...pool.routing, prefer_local_background: v })}
                      />
                      <div>
                        <strong className="small">后台整理优先本地 / 免费模型</strong>
                        <div className="tiny muted">抽取、归类、比较等高频后台任务自动优先跑本地 Ollama 或零费模型。</div>
                      </div>
                    </div>

                    <div className="hub-slider-row">
                      <div className="spread">
                        <label htmlFor="budget-downgrade-slider" className="small">
                          <strong>预算自动降级阈值</strong>
                        </label>
                        <Tag tone="warning">当日消耗达 {sliderPct}% 自动降级</Tag>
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
                      <div className="tiny muted">设为 0% 表示关闭自动降级；达到阈值后自动切往成本最低的可用模型。</div>
                    </div>

                    {customTierRoles.length > 0 && (
                      <div className="callout tiny" role="note">
                        有 {customTierRoles.length} 个角色设了自己的档位（{customTierRoles.slice(0, 3).map((r) => r.name).join('、')}
                        {customTierRoles.length > 3 ? ' 等' : ''}），会优先于这里的场景设置 ·{' '}
                        <Link to="/settings?tab=team">查看 ›</Link>
                      </div>
                    )}

                    <div className="hub-role-grid">
                      {(['secretary', 'deputy', 'background', 'private'] as const).map((role) => {
                        const field = `${role}_provider` as keyof RoutingPolicy
                        const curVal = (pool.routing[field] as string) || 'auto'
                        return (
                          <label key={role} className="field">
                            <span className="tiny muted">{ROLE_LABELS[role]}</span>
                            <select
                              className="input"
                              value={curVal}
                              onChange={(e) => void saveRouting({ ...pool.routing, [field]: e.target.value })}
                            >
                              <option value="auto">自动选择（推荐）</option>
                              {pool.providers
                                .filter((p) => p.enabled && p.available)
                                .map((p) => (
                                  <option key={p.id} value={p.id}>
                                    {p.name} ({p.model || p.id})
                                  </option>
                                ))}
                            </select>
                          </label>
                        )
                      })}
                    </div>
                  </div>

                  {/* Live Routing Preview */}
                  <div className="stack-sm">
                    <div className="spread" style={{ flexWrap: 'wrap', gap: 8 }}>
                      <span className="small">
                        <strong>实时路由预览</strong>
                      </span>
                      <label className="hub-check-inline">
                        <input type="checkbox" checked={simHighBudget} onChange={(e) => setSimHighBudget(e.target.checked)} />
                        <span className="tiny">模拟当日预算达 88%（查看自动降级效果）</span>
                      </label>
                    </div>

                    {simHighBudget && simDecision && (
                      <div className="callout">
                        <strong>
                          <Sparkles size={13} style={{ verticalAlign: '-2px' }} /> 模拟 88% 预算下的副手路由：
                        </strong>
                        <span>
                          {simDecision.provider_name}（{simDecision.model}）— {simDecision.reason}
                        </span>
                      </div>
                    )}

                    <div className="hub-preview-grid">
                      {(pool.previews ?? []).map((pr) => (
                        <div key={pr.role} className="hub-preview-card">
                          <div className="spread">
                            <span className="tiny muted">{ROLE_LABELS[pr.role] ?? pr.role}</span>
                            {pr.local && <Tag tone="success">本地</Tag>}
                          </div>
                          <strong className="small">{pr.provider_name || '暂无可用模型'}</strong>
                          <div className="tiny muted">{pr.model}</div>
                          <p className="tiny muted" style={{ margin: '4px 0 0' }}>
                            {pr.reason}
                          </p>
                        </div>
                      ))}
                    </div>
                  </div>

                  {pool.editable && (
                    <p className="tiny muted" style={{ margin: 0 }}>
                      当前共有 {pool.providers.length} 个候选模型可参与调度，全部在上方「模型供应商」中统一开关、测试、编辑与移除。
                    </p>
                  )}
                </div>
              ) : null}
            </div>
          </Fold>
        </Sheet>
      </section>

      {drawer && (
        <ModelProviderSheet
          editing={drawer === 'add' ? null : drawer}
          existingIds={existingProviderIds}
          openRouterKeyAvailable={openRouterConfigured}
          onSaved={(updated) => {
            setPool(updated)
            setSliderPct(updated.routing.budget_downgrade_pct ?? 80)
            setModalitySignal((n) => n + 1)
            void refresh()
          }}
          onClose={() => setDrawer(null)}
        />
      )}
    </div>
  )
}
