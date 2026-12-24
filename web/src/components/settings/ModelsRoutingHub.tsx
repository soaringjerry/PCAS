import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router'
import { Plus } from 'lucide-react'
import type {
  OpenRouterStatus,
  PoolProviderView,
  PoolStatus,
  ProviderTestResult,
  RoutingPolicy,
  SelectionDecision,
} from '../../domain/inputs'
import { spentToday } from '../../domain/lines'
import { defaultMemoryPolicy, type MemoryPolicy, type ModelTrustTier } from '../../domain/memoryPolicy'
import { formatCost } from '../../domain/observe'
import { api } from '../../store/api'
import { useStore } from '../../store/context'
import { useMemoryPolicy } from '../../store/observe'
import { useShell } from '../../store/shell'
import { useToast } from '../../store/toast'
import { ChatGPTConnection } from '../ChatGPTConnection'
import { OpenAIConnection } from '../OpenAIConnection'
import { Stepper } from '../controls'
import { Button, Progress, SaveMark, Sheet, Tag, type SaveState } from '../ui'
import { DecisionProviderCard } from './DecisionProviderCard'
import { ModelProviderSheet } from './ModelProviderSheet'
import { ModelRoutingControlCard } from './ModelRoutingControlCard'
import { OpenRouterHubCard } from './OpenRouterHubCard'
import { SearchProviderCard } from './SearchProviderCard'
import { TranscriptionProviderCard } from './TranscriptionProviderCard'
import { UnifiedProviderRow } from './UnifiedProviderRow'

const money = (n: number) => (n === 0 ? '$0' : formatCost(n))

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
        <Stepper
          label="每日额度"
          prefix="$"
          value={s.dailyBudget}
          onChange={(v) => void run(() => dispatch({ type: 'updateSettings', patch: { dailyBudget: v } }))}
        />
      </div>
      <Progress value={s.dailyBudget > 0 ? Math.min(1, spent / s.dailyBudget) : 0} />
      <div className="spread" style={{ gap: 8, flexWrap: 'wrap' }}>
        <p className="tiny muted">
          每天 0 点（{s.timezone ?? 'UTC'}）重置。按量 API 与订阅通道折算值均计入此保护上限，防止后台任务刷爆额度。
        </p>
        <Link className="tiny" to="/observe?tab=usage">
          查看花费趋势与调用明细 →
        </Link>
      </div>
    </div>
  )
}

/**
 * Single unified hub for ALL models, subscriptions, custom providers,
 * top-level 4-role model selectors, inline per-model memory/trust restrictions,
 * and clearly separated auxiliary capabilities (Embedding / ASR / Decision / Web Search).
 */
export function ModelsRoutingHub({ expandPool: _expandPool = false }: { expandPool?: boolean }) {
  void _expandPool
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
  const [expandedRestrictions, setExpandedRestrictions] = useState<Record<string, boolean>>({})

  const anyRestrictionOpen = useMemo(
    () => Object.values(expandedRestrictions).some(Boolean),
    [expandedRestrictions],
  )
  const polState = useMemoryPolicy(anyRestrictionOpen)
  const effectivePolicy = useMemo<MemoryPolicy | null>(() => {
    if (!anyRestrictionOpen) return null
    const raw = polState.data?.policy
    if (!raw?.decay || !raw?.trust || !raw?.sensitivity) return defaultMemoryPolicy()
    return {
      decay: {
        ...defaultMemoryPolicy().decay,
        ...raw.decay,
        groupOverrides: Array.isArray(raw.decay.groupOverrides) ? raw.decay.groupOverrides : [],
      },
      trust: { ...defaultMemoryPolicy().trust, ...raw.trust },
      sensitivity: {
        ...defaultMemoryPolicy().sensitivity,
        ...raw.sensitivity,
        sensitiveGroups: Array.isArray(raw.sensitivity.sensitiveGroups) ? raw.sensitivity.sensitiveGroups : [],
        sensitiveConnectors: Array.isArray(raw.sensitivity.sensitiveConnectors) ? raw.sensitivity.sensitiveConnectors : [],
        modelTrustTiers: raw.sensitivity.modelTrustTiers ?? {},
      },
      updatedAt: raw.updatedAt ?? null,
    }
  }, [anyRestrictionOpen, polState.data])

  const updateModelTrustTier = useCallback(
    async (agentId: string, tier: ModelTrustTier) => {
      const base = effectivePolicy ?? defaultMemoryPolicy()
      const nextSensitivity = {
        ...base.sensitivity,
        modelTrustTiers: {
          ...base.sensitivity.modelTrustTiers,
          [agentId]: tier,
        },
      }
      const ok = await polState.save({
        decay: base.decay,
        trust: base.trust,
        sensitivity: nextSensitivity,
        syncAgents: false,
      })
      if (ok) toast.show('已更新该模型的隐私信任等级')
    },
    [effectivePolicy, polState, toast],
  )

  const [sliderPct, setSliderPct] = useState<number>(80)
  const sliderTimer = useRef<number>(undefined)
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
        toast.show('场景模型与自动调度策略已更新')
        void refresh()
      } catch (e) {
        toast.show(e instanceof Error ? e.message : '保存路由策略失败')
      }
    },
    [refresh, toast],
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
      {/* Zone 1: Top Command Deck — Daily Budget + 4-Role Model Selectors Directly Visible */}
      <Sheet>
        <BudgetCard />
        <ModelRoutingControlCard
          pool={pool}
          poolLoading={poolLoading}
          poolError={poolError}
          sliderPct={sliderPct}
          simHighBudget={simHighBudget}
          simDecision={simDecision}
          customTierRoles={customTierRoles}
          onRetry={() => void loadPool()}
          onSaveRouting={(next) => void saveRouting(next)}
          onSliderChange={onSliderChange}
          onToggleSimHighBudget={setSimHighBudget}
        />
      </Sheet>

      {/* Zone 2: Unified Dialogue Model Pool & Inline Restrictions */}
      <section className="stack-sm">
        <div className="spread set-head-row">
          <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
            <div className="set-sub" style={{ margin: 0 }}>
              对话模型池与权限限制
            </div>
            <Tag tone={usableCount > 0 ? 'success' : 'warning'}>
              {usableCount > 0 ? `${usableCount} 个已就绪` : '待接入'}
            </Tag>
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
              const expanded = Boolean(expandedRestrictions[agent.id])
              return (
                <UnifiedProviderRow
                  key={agent.id}
                  agent={agent}
                  meta={meta}
                  policy={effectivePolicy}
                  policySaving={polState.saving}
                  expanded={expanded}
                  busy={busy}
                  testing={Boolean(testingIds[agent.id])}
                  testResult={testResults[agent.id]}
                  onToggleExpand={() =>
                    setExpandedRestrictions((prev) => ({ ...prev, [agent.id]: !prev[agent.id] }))
                  }
                  onChangeTrustTier={(tier) => void updateModelTrustTier(agent.id, tier)}
                  onTest={() =>
                    void testProvider(agent.id, meta?.name || agent.name, meta?.model || '', agent.protocol || '')
                  }
                  onEdit={meta?.managed ? () => setDrawer(meta) : undefined}
                  onDelete={meta?.managed ? () => void deletePoolProvider(meta) : undefined}
                />
              )
            })}
            {customProviders.map((provider) => (
              <UnifiedProviderRow
                key={provider.id}
                meta={provider}
                expanded={false}
                busy={busy}
                testing={Boolean(testingIds[provider.id])}
                testResult={testResults[provider.id]}
                onToggleExpand={() => {}}
                onTest={() => void testProvider(provider.id, provider.name, provider.model, provider.protocol)}
                onEdit={() => setDrawer(provider)}
                onDelete={() => void deletePoolProvider(provider)}
              />
            ))}
          </Sheet>
        )}
      </section>

      {/* Zone 3: Subscription Accounts & Aggregated Gateway Onboarding */}
      <section className="stack-sm">
        <div className="set-sub">订阅账号与聚合密钥通道（ChatGPT 订阅 · OpenRouter 目录）</div>
        <Sheet>
          {visibleAgents.length === 0 && customProviders.length === 0 && (
            <p className="set-next">还没有模型。点上方「添加模型供应商」，或连接下方任意通道即可开始。</p>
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
        </Sheet>
      </section>

      {/* Zone 4: Non-Chat Auxiliary Capabilities (Vector / Speech / Fast Screening / Web Search) */}
      <section className="stack-sm">
        <div className="set-sub">专项能力接口（语义向量 · 语音输入 · 证据快筛 · 联网搜索）</div>
        <Sheet>
          <OpenAIConnection refreshSignal={modalitySignal} openRouterKeyAvailable={openRouterConfigured} />
          <TranscriptionProviderCard
            refreshSignal={modalitySignal}
            onChanged={() => {
              setModalitySignal((n) => n + 1)
              void refresh()
            }}
          />
          <DecisionProviderCard refreshSignal={modalitySignal} onChanged={() => setModalitySignal((n) => n + 1)} />
          <SearchProviderCard />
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
