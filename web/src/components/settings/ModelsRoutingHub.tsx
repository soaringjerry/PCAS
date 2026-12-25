import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router'
import { ArrowUpRight, Coins, Plus } from 'lucide-react'
import type {
  AccountView,
  ModelModality,
  OpenRouterStatus,
  PoolProviderView,
  PoolStatus,
  ProviderTestResult,
  RoutingPolicy,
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
import { ConfirmModal } from '../Overlay'
import { Stepper } from '../controls'
import { Button, Fold, Progress, SaveMark, Tag, type SaveState } from '../ui'
import { DecisionProviderCard } from './DecisionProviderCard'
import { EmbeddingGuardSheet } from './EmbeddingGuardSheet'
import { ModelProviderSheet } from './ModelProviderSheet'
import { ModelRoutingControlCard } from './ModelRoutingControlCard'
import { OpenRouterHubCard } from './OpenRouterHubCard'
import { ProviderAccountCard } from './ProviderAccountCard'
import { ProviderAccountSheet } from './ProviderAccountSheet'
import { TranscriptionProviderCard } from './TranscriptionProviderCard'
import { UnifiedProviderRow } from './UnifiedProviderRow'
import '../../styles/inputs.css'

const money = (n: number) => (n === 0 ? '$0' : formatCost(n))

type ModalityFilter = 'all' | ModelModality

const MODALITY_FILTER_TABS: Array<{ key: ModalityFilter; label: string }> = [
  { key: 'all', label: '全部' },
  { key: 'chat', label: '对话' },
  { key: 'embedding', label: '向量' },
  { key: 'transcription', label: '语音' },
  { key: 'decision', label: '快筛' },
]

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
    <article className="in-channel-card mhub-dapp-card budget">
      <div className="in-channel-top">
        <span className="in-icon-badge" aria-hidden="true">
          <Coins size={16} />
        </span>
        <div className="grow" style={{ minWidth: 0 }}>
          <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
            <h3 className="in-channel-name">每日预算</h3>
            <Tag tone="neutral">
              {money(spent)} / ${s.dailyBudget}
            </Tag>
            <SaveMark state={mark} />
          </div>
          <p className="tiny muted in-channel-meta">
            今天已用和已预留 {money(spent)}，按你填的单价估算，不是供应商账单。
          </p>
        </div>
        <Stepper
          label="每日额度"
          prefix="$"
          value={s.dailyBudget}
          onChange={(v) => void run(() => dispatch({ type: 'updateSettings', patch: { dailyBudget: v } }))}
        />
      </div>

      <div className="stack-sm" style={{ gap: 6 }}>
        <Progress value={s.dailyBudget > 0 ? Math.min(1, spent / s.dailyBudget) : 0} />
        {breakdown && (breakdown.total > 0 || breakdown.cacheSavings > 0) && (
          <div className="tiny muted">
            按量 API {money(breakdown.apiSettled)} · 订阅折算 {money(breakdown.subscriptionEst)}
            {breakdown.held > 0 ? ` · 预留未结算 ${money(breakdown.held)}` : ''}
            {breakdown.cacheSavings > 0 ? ` · 缓存省 ${money(breakdown.cacheSavings)}` : ''}
          </div>
        )}
        <div className="tiny muted">
          每天 0 点（{s.timezone ?? 'UTC'}）重置；按量 API 与订阅通道折算值均计入此保护上限。
        </div>
      </div>

      <div className="in-channel-actions">
        <Link className="btn btn-quiet btn-sm" to="/observe?tab=usage">
          花费趋势与调用明细 <ArrowUpRight size={12} />
        </Link>
      </div>
    </article>
  )
}

interface ModelDrawerState {
  editing: PoolProviderView | null
  initialAccountId?: string
  initialModality?: ModelModality
}

/**
 * 3-Tier Unified Multimodal Model Hub (/settings?tab=models):
 *   Tier 1: Assignment Board (select active models for chat, vision, ASR, JEV & locked embedding)
 *   Tier 2: Model Catalog (all configured models across all modalities)
 *   Tier 3: Suppliers & Subscriptions (credentials, OAuth/Codex logins, quotas & aggregators)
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
  const [modelDrawer, setModelDrawer] = useState<ModelDrawerState | null>(null)
  const [accountDrawer, setAccountDrawer] = useState<'add' | AccountView | null>(null)
  const [deleteAccountTarget, setDeleteAccountTarget] = useState<AccountView | null>(null)
  const [embedGuardOpen, setEmbedGuardOpen] = useState(false)
  const [legacyASROpen, setLegacyASROpen] = useState(false)
  const [legacyDecisionOpen, setLegacyDecisionOpen] = useState(false)
  const [modalityFilter, setModalityFilter] = useState<ModalityFilter>('all')
  const [testingIds, setTestingIds] = useState<Record<string, boolean>>({})
  const [testResults, setTestResults] = useState<Record<string, ProviderTestResult>>({})
  const [modalitySignal, setModalitySignal] = useState(0)
  const [openRouterConfigured, setOpenRouterConfigured] = useState(false)
  const [expandedRestrictions, setExpandedRestrictions] = useState<Record<string, boolean>>({})
  const [showStandby, setShowStandby] = useState(false)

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

  const saveRouting = useCallback(
    async (next: RoutingPolicy) => {
      try {
        const updated = await api<PoolStatus>('/v1/models/routing', next, 'PUT')
        setPool(updated)
        setSliderPct(updated.routing.budget_downgrade_pct)
        toast.show('模型排班与调度策略已更新')
        void refresh()
      } catch (e) {
        toast.show(e instanceof Error ? e.message : '保存排班策略失败')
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
      toast.show(`已从模型库移除「${p.name}」`)
      void refresh()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '移除模型失败')
    } finally {
      setBusy(false)
    }
  }

  const confirmDeleteAccount = async () => {
    const acc = deleteAccountTarget
    if (!acc) return
    setBusy(true)
    try {
      await api(`/v1/models/accounts/${encodeURIComponent(acc.id)}?cascade=1`, undefined, 'DELETE')
      setDeleteAccountTarget(null)
      toast.show(`已移除供应商「${acc.name}」`)
      await loadPool()
      setModalitySignal((n) => n + 1)
      void refresh()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '移除供应商失败')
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

  const catalog: PoolProviderView[] = useMemo(
    () => (Array.isArray(pool?.catalog) && pool.catalog.length > 0 ? pool.catalog : pool?.providers ?? []),
    [pool],
  )
  const accounts: AccountView[] = useMemo(() => (Array.isArray(pool?.accounts) ? pool.accounts : []), [pool])
  const managedAccounts = useMemo(
    () => accounts.filter((a) => !a.built_in && a.id !== 'codex' && a.id !== 'siwc' && a.id !== 'openrouter'),
    [accounts],
  )
  const codexModelsCount = useMemo(
    () => accounts.filter((a) => a.id === 'codex' || a.id === 'siwc').reduce((sum, a) => sum + a.models_count, 0),
    [accounts],
  )

  const poolById = useMemo(() => {
    const map = new Map<string, PoolProviderView>()
    for (const p of catalog) map.set(p.id, p)
    return map
  }, [catalog])

  const visibleAgents = useMemo(
    () =>
      state.agents.filter((a) => {
        if (a.channel === 'manual' || poolById.has(a.id) || a.available || a.enabled) return true
        return !pool || pool.providers.length === 0
      }),
    [state.agents, pool, poolById],
  )
  const agentIds = useMemo(() => new Set(visibleAgents.map((a) => a.id)), [visibleAgents])
  const extraCatalogModels = useMemo(
    () => catalog.filter((p) => !agentIds.has(p.id)),
    [catalog, agentIds],
  )
  const existingProviderIds = useMemo(
    () => [...new Set([...visibleAgents.map((a) => a.id), ...catalog.map((p) => p.id)])],
    [visibleAgents, catalog],
  )
  const existingAccountIds = useMemo(() => accounts.map((a) => a.id), [accounts])

  const usableCount =
    visibleAgents.filter((a) => a.enabled && a.available && a.channel !== 'manual').length +
    extraCatalogModels.filter((p) => p.enabled && p.available).length

  const { primaryAgents, standbyAgents } = useMemo(() => {
    if (usableCount === 0) return { primaryAgents: visibleAgents, standbyAgents: [] }
    const primary = visibleAgents.filter((a) => a.enabled || Boolean(poolById.get(a.id)?.managed))
    const standby = visibleAgents.filter((a) => !a.enabled && !poolById.get(a.id)?.managed)
    return { primaryAgents: primary, standbyAgents: standby }
  }, [usableCount, visibleAgents, poolById])

  const shownAgents = showStandby ? [...primaryAgents, ...standbyAgents] : primaryAgents
  const filteredAgents = modalityFilter === 'all' || modalityFilter === 'chat' ? shownAgents : []
  const filteredExtraModels = extraCatalogModels.filter((m) => {
    if (modalityFilter === 'all') return true
    return (m.modality || 'chat') === modalityFilter
  })

  const embeddingModels = useMemo(() => catalog.filter((m) => m.modality === 'embedding'), [catalog])
  const activeEmbeddingId = pool?.active_slots?.embedding_provider || pool?.routing?.embedding_provider || ''
  const canEdit = pool?.editable !== false

  const dependentModelsForDelete = useMemo(() => {
    if (!deleteAccountTarget) return []
    return catalog.filter((m) => m.account_id === deleteAccountTarget.id && m.managed)
  }, [catalog, deleteAccountTarget])

  return (
    <div className="stack mhub-root">
      {/* Tier 1: Selection & Assignment Board + Budget */}
      <section className="mhub-tier" aria-label="一级：用什么模型">
        <div className="mhub-tier-head">
          <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
            <span className="mhub-tier-badge">一级</span>
            <div className="set-sub" style={{ margin: 0 }}>
              用什么模型
            </div>
          </div>
          <span className="tiny muted">选定每个场景、看图、语音、快筛与记忆向量由哪个模型负责</span>
        </div>

        <div className="mhub-overview-stack">
          <BudgetCard />
          <ModelRoutingControlCard
            pool={pool}
            poolLoading={poolLoading}
            poolError={poolError}
            sliderPct={sliderPct}
            customTierRoles={customTierRoles}
            onRetry={() => void loadPool()}
            onSaveRouting={(next) => void saveRouting(next)}
            onSliderChange={onSliderChange}
            onOpenEmbeddingGuard={() => setEmbedGuardOpen(true)}
            onOpenLegacyASR={() => setLegacyASROpen(true)}
            onOpenLegacyDecision={() => setLegacyDecisionOpen(true)}
          />
        </div>
      </section>

      {/* Tier 2: Model Catalog (all modalities) */}
      <section className="mhub-tier" aria-label="二级：我的模型库">
        <div className="mhub-tier-head">
          <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
            <span className="mhub-tier-badge">二级</span>
            <div className="set-sub" style={{ margin: 0 }}>
              我的模型库
            </div>
            <Tag tone={usableCount > 0 ? 'success' : 'warning'}>
              {usableCount > 0 ? `${usableCount} 个已就绪` : '待添加模型'}
            </Tag>
          </div>
          <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
            {standbyAgents.length > 0 && (modalityFilter === 'all' || modalityFilter === 'chat') && (
              <Button size="sm" variant="quiet" onClick={() => setShowStandby((v) => !v)}>
                {showStandby ? '隐藏已停用备用项' : `已停用备用项 (${standbyAgents.length})`}
              </Button>
            )}
            {canEdit && (
              <Button
                size="sm"
                variant="primary"
                onClick={() =>
                  setModelDrawer({
                    editing: null,
                    initialModality: modalityFilter === 'all' ? 'chat' : modalityFilter,
                  })
                }
              >
                <Plus size={14} /> 添加模型
              </Button>
            )}
          </div>
        </div>

        <div className="mhub-filter-row" role="group" aria-label="按模态筛选模型库">
          {MODALITY_FILTER_TABS.map((tab) => {
            const active = modalityFilter === tab.key
            const count =
              tab.key === 'all'
                ? shownAgents.length + extraCatalogModels.length
                : tab.key === 'chat'
                  ? shownAgents.length + extraCatalogModels.filter((m) => (m.modality || 'chat') === 'chat').length
                  : extraCatalogModels.filter((m) => m.modality === tab.key).length
            return (
              <button
                key={tab.key}
                type="button"
                className={`provider-model-chip${active ? ' on' : ''}`}
                aria-pressed={active}
                onClick={() => setModalityFilter(tab.key)}
              >
                {tab.label} ({count})
              </button>
            )
          })}
        </div>

        {usableCount === 0 && (
          <p className="set-next mhub-empty-banner">
            还没有可用模型。先在下方「三级 · 供应商与订阅」接好账号或密钥，再点「+ 添加模型」勾选想要的模型。
          </p>
        )}

        {filteredAgents.length === 0 && filteredExtraModels.length === 0 ? (
          <p className="small muted" style={{ margin: '4px 4px 0' }}>
            当前分类下还没有模型，点右上角「+ 添加模型」从已接入的供应商里挑选即可。
          </p>
        ) : (
          <div className="in-channel-grid mhub-models-grid">
            {filteredAgents.map((agent) => {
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
                  onEdit={meta?.managed ? () => setModelDrawer({ editing: meta }) : undefined}
                  onDelete={meta?.managed ? () => void deletePoolProvider(meta) : undefined}
                />
              )
            })}
            {filteredExtraModels.map((provider) => (
              <UnifiedProviderRow
                key={provider.id}
                meta={provider}
                expanded={false}
                busy={busy}
                testing={Boolean(testingIds[provider.id])}
                testResult={testResults[provider.id]}
                onToggleExpand={() => {}}
                onTest={() => void testProvider(provider.id, provider.name, provider.model, provider.protocol)}
                onEdit={provider.managed ? () => setModelDrawer({ editing: provider }) : undefined}
                onDelete={provider.managed ? () => void deletePoolProvider(provider) : undefined}
              />
            ))}
          </div>
        )}
      </section>

      {/* Tier 3: Suppliers, Aggregators & Subscriptions */}
      <section className="mhub-tier" aria-label="三级：供应商与订阅">
        <div className="mhub-tier-head">
          <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
            <span className="mhub-tier-badge">三级</span>
            <div className="set-sub" style={{ margin: 0 }}>
              供应商与订阅
            </div>
            <Tag tone="neutral">{accounts.length || 2} 个渠道</Tag>
          </div>
          {canEdit && (
            <Button size="sm" variant="default" onClick={() => setAccountDrawer('add')}>
              <Plus size={14} /> 添加供应商
            </Button>
          )}
        </div>
        <p className="tiny muted" style={{ margin: '0 4px' }}>
          在这里统一管理 ChatGPT 订阅、OpenRouter、官方直连、聚合中转站和本地服务；密钥只填一次，名下模型自动共享。联网搜索引擎已移至{' '}
          <Link to="/inputs">设置 → 接入</Link>。
        </p>

        <div className="in-channel-grid mhub-cap-grid">
          <ChatGPTConnection
            allowCodexCredits={Boolean(pool?.routing?.allow_codex_credits)}
            onToggleCodexCredits={
              pool
                ? (allow) => void saveRouting({ ...pool.routing, allow_codex_credits: allow })
                : undefined
            }
            modelsCount={codexModelsCount}
            onAddModel={
              canEdit
                ? (accId) => setModelDrawer({ editing: null, initialAccountId: accId, initialModality: 'chat' })
                : undefined
            }
          />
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
              void loadPool()
              void refresh()
            }}
            onAddModel={
              canEdit
                ? () => setModelDrawer({ editing: null, initialAccountId: 'openrouter', initialModality: 'chat' })
                : undefined
            }
          />
          {managedAccounts.map((acc) => (
            <ProviderAccountCard
              key={acc.id}
              account={acc}
              busy={busy}
              onAddModel={() =>
                setModelDrawer({
                  editing: null,
                  initialAccountId: acc.id,
                  initialModality: acc.kind === 'gemini' ? 'embedding' : 'chat',
                })
              }
              onEdit={() => setAccountDrawer(acc)}
              onDelete={() => setDeleteAccountTarget(acc)}
            />
          ))}
        </div>

        <Fold title="旧版专项高级设置（兼容语音 / 快筛 / 经典 OpenAI 接口）">
          <div className="in-channel-grid mhub-cap-grid">
            <OpenAIConnection refreshSignal={modalitySignal} openRouterKeyAvailable={openRouterConfigured} />
            <TranscriptionProviderCard
              refreshSignal={modalitySignal}
              open={legacyASROpen}
              onOpenChange={setLegacyASROpen}
              onChanged={() => {
                setModalitySignal((n) => n + 1)
                void loadPool()
                void refresh()
              }}
            />
            <DecisionProviderCard
              refreshSignal={modalitySignal}
              open={legacyDecisionOpen}
              onOpenChange={setLegacyDecisionOpen}
              onChanged={() => {
                setModalitySignal((n) => n + 1)
                void loadPool()
              }}
            />
          </div>
        </Fold>
      </section>

      {embedGuardOpen && pool && (
        <EmbeddingGuardSheet
          embeddingModels={embeddingModels}
          activeEmbeddingId={activeEmbeddingId}
          routing={pool.routing}
          onSaveRouting={saveRouting}
          onAddEmbeddingModel={() => setModelDrawer({ editing: null, initialModality: 'embedding' })}
          onClose={() => setEmbedGuardOpen(false)}
        />
      )}

      {modelDrawer && (
        <ModelProviderSheet
          editing={modelDrawer.editing}
          accounts={accounts}
          initialAccountId={modelDrawer.initialAccountId}
          initialModality={modelDrawer.initialModality}
          existingIds={existingProviderIds}
          openRouterKeyAvailable={openRouterConfigured}
          onOpenAddAccount={() => setAccountDrawer('add')}
          onSaved={(updated) => {
            setPool(updated)
            setSliderPct(updated.routing.budget_downgrade_pct ?? 80)
            setModalitySignal((n) => n + 1)
            void refresh()
          }}
          onClose={() => setModelDrawer(null)}
        />
      )}

      {accountDrawer && (
        <ProviderAccountSheet
          editing={accountDrawer === 'add' ? null : accountDrawer}
          existingAccountIds={existingAccountIds}
          existingModelIds={existingProviderIds}
          onSaved={() => {
            void loadPool()
            setModalitySignal((n) => n + 1)
          }}
          onModelsAdded={(updated) => {
            setPool(updated)
            setSliderPct(updated.routing.budget_downgrade_pct ?? 80)
            setModalitySignal((n) => n + 1)
            void refresh()
          }}
          onClose={() => setAccountDrawer(null)}
        />
      )}

      {deleteAccountTarget && (
        <ConfirmModal
          title={`移除供应商「${deleteAccountTarget.name}」？`}
          confirm={dependentModelsForDelete.length > 0 ? '确认一并移除' : '确认移除'}
          cancel="取消"
          onConfirm={() => void confirmDeleteAccount()}
          onClose={() => setDeleteAccountTarget(null)}
        >
          <div className="stack-sm">
            <p className="small muted" style={{ margin: 0 }}>
              {dependentModelsForDelete.length > 0
                ? `该供应商名下还有 ${dependentModelsForDelete.length} 个模型，移除后将一并从模型库删除并清理对应的排班绑定：`
                : '移除后将删除该供应商连接与密钥配置，不影响已有历史记忆与账单记录。'}
            </p>
            {dependentModelsForDelete.length > 0 && (
              <ul className="tiny muted" style={{ margin: 0, paddingLeft: 18 }}>
                {dependentModelsForDelete.map((m) => (
                  <li key={m.id}>
                    {m.name}（<code>{m.model}</code>）
                  </li>
                ))}
              </ul>
            )}
          </div>
        </ConfirmModal>
      )}
    </div>
  )
}
