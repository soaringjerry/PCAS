import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router'
import { Plus, Sparkles, Trash2 } from 'lucide-react'
import type { PoolStatus, RoutingPolicy, SelectionDecision } from '../../domain/inputs'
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

const money = (n: number) => (n === 0 ? '¥0' : formatCost(n))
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
        <Stepper label="每日额度" prefix="¥" value={s.dailyBudget} onChange={(v) => void run(() => dispatch({ type: 'updateSettings', patch: { dailyBudget: v } }))} />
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

function AgentRow({ agent }: { agent: Agent }) {
  const { dispatch } = useStore()
  const [mark, run] = useSaving()
  const update = (patch: Partial<Agent>) => run(() => dispatch({ type: 'updateAgent', id: agent.id, patch }))
  const kinds = (Object.keys(memoryKindLabel) as MemoryKind[]).filter((k) => agent.memoryKinds.includes(k))
  const scope = kinds.length ? `能看 ${kinds.map((k) => memoryKindLabel[k]).join('、')}${agent.includeInferred ? '，含未确认推测' : ''}` : '不给它看记忆'
  const statusDesc = !agent.enabled
    ? '已停用，秘书和副手不会用它'
    : agent.channel === 'manual'
      ? '由你复制给别的 AI，再把回答贴回来'
      : agent.available
        ? '已启用，秘书和副手可以把事交给它'
        : '已启用，但它的连接还没配置好，看下面的「连接」'

  return (
    <div className={`agent-row${agent.enabled ? '' : ' off'}`}>
      <div className="setting">
        <div className="setting-text">
          <div className="ink">
            <h3>{agent.name}</h3>
            <Tag tone="info">{agent.protocol === 'codex' || agent.protocol === 'siwc' ? '订阅' : channelText[agent.channel]}</Tag>
            <SaveMark state={mark} />
          </div>
          <div className={`small ${agent.enabled && !agent.available && agent.channel !== 'manual' ? 'warn-text' : 'muted'}`}>{statusDesc}</div>
        </div>
        <Switch label={`启用 ${agent.name}`} checked={agent.enabled} disabled={mark === 'saving'} onChange={(v) => void update({ enabled: v })} />
      </div>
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

/**
 * Single authoritative hub for ALL models, subscriptions, multi-model pool,
 * daily budget, and budget-aware auto-routing. Eliminates duplication between
 * Settings and Inputs.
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

  // Local slider value with debounce to prevent racing PUT storms while dragging.
  const [sliderPct, setSliderPct] = useState<number>(80)
  const sliderTimer = useRef<number | undefined>(undefined)

  // Budget simulation preview
  const [simHighBudget, setSimHighBudget] = useState(false)
  const [simDecision, setSimDecision] = useState<SelectionDecision | null>(null)

  // Add custom model form
  const [pId, setPId] = useState('')
  const [pName, setPName] = useState('')
  const [pProtocol, setPProtocol] = useState('openai')
  const [pBaseURL, setPBaseURL] = useState('http://127.0.0.1:11434/v1')
  const [pKey, setPKey] = useState('')
  const [pModel, setPModel] = useState('qwen2.5:14b')
  const [pTier, setPTier] = useState('local')
  const [pLocal, setPLocal] = useState(true)
  const [pUncensored, setPUncensored] = useState(false)
  const [pVision, setPVision] = useState(false)
  const [pInPrice, setPInPrice] = useState('0')
  const [pOutPrice, setPOutPrice] = useState('0')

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
    if (!simHighBudget) return
    let alive = true
    api<SelectionDecision>('/v1/models/routing/preview?role=deputy&budgetUtilization=0.88')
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

  const addPoolProvider = async () => {
    if (!pId.trim() || !pName.trim() || !pBaseURL.trim() || !pModel.trim()) {
      toast.show('请完整填写标识 ID、名称、接口地址与模型名')
      return
    }
    setBusy(true)
    try {
      const updated = await api<PoolStatus>('/v1/models/pool', {
        id: pId.trim().toLowerCase(),
        name: pName.trim(),
        protocol: pProtocol,
        base_url: pBaseURL.trim(),
        api_key: pKey.trim(),
        model: pModel.trim(),
        tier: pTier,
        local: pLocal,
        uncensored: pUncensored,
        vision: pVision,
        input_cny_per_million: Number(pInPrice) || 0,
        output_cny_per_million: Number(pOutPrice) || 0,
        cost_mode: pLocal && (Number(pInPrice) || 0) === 0 ? 'free' : 'paid',
        enabled: true,
      })
      setPool(updated)
      setPId('')
      setPName('')
      setPKey('')
      toast.show('已加入多模型池并实时生效')
      void refresh()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '保存模型失败，请检查地址与必填项')
    } finally {
      setBusy(false)
    }
  }

  const deletePoolProvider = async (id: string) => {
    setBusy(true)
    try {
      const updated = await api<PoolStatus>(`/v1/models/pool/${encodeURIComponent(id)}`, undefined, 'DELETE')
      setPool(updated)
      toast.show('已从模型池移除')
      void refresh()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '移除模型失败')
    } finally {
      setBusy(false)
    }
  }

  const usableCount = state.agents.filter((a) => a.enabled && a.available && a.channel !== 'manual').length

  return (
    <div className="stack">
      {/* 1. Daily Budget */}
      <Sheet>
        <BudgetCard />
      </Sheet>

      {/* 2. Registered Workspace Agents */}
      {state.agents.length > 0 && (
        <Sheet>
          {usableCount === 0 && <p className="set-next">还没有配置好的模型，秘书没法回答。在下面「连接」里连一个。</p>}
          {state.agents.map((agent) => (
            <AgentRow key={agent.id} agent={agent} />
          ))}
        </Sheet>
      )}

      {/* 3. Core Accounts, Default Channels & Multi-Model Pool */}
      <section className="stack-sm">
        <div className="set-sub">连接与多模型路由</div>
        <Sheet>
          {state.agents.length === 0 && <p className="set-next">还没有模型。连上下面任意一种，秘书就能开始工作。</p>}
          <ChatGPTConnection />
          <OpenAIConnection />
          <Fold
            key={expandPool ? 'pool-open' : 'pool-folded'}
            title="多模型池与智能自动调度"
            summary={
              pool
                ? `${pool.providers.length} 个模型 · ${pool.routing.auto_enabled ? `自动调度（${pool.routing.budget_downgrade_pct}% 降级）` : '手动模式'}`
                : '自由接入 Ollama / DeepSeek / Claude，按角色与预算自动切换'
            }
            defaultOpen={expandPool}
          >
            <div className="hub-pool-panel">
              {poolLoading && !pool ? (
                <div className="mem-state" role="status">
                  <Spinner /> 正在加载模型池与路由预览…
                </div>
              ) : poolError ? (
                <div className="stack-sm">
                  <p className="form-error" role="alert">{poolError}</p>
                  <div><Button size="sm" onClick={() => void loadPool()}>重试</Button></div>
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
                                    {p.name} ({p.model})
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
                      <span className="small"><strong>实时路由预览</strong></span>
                      <label className="hub-check-inline">
                        <input
                          type="checkbox"
                          checked={simHighBudget}
                          onChange={(e) => setSimHighBudget(e.target.checked)}
                        />
                        <span className="tiny">模拟当日预算达 88%（查看自动降级效果）</span>
                      </label>
                    </div>

                    {simHighBudget && simDecision && (
                      <div className="callout">
                        <strong><Sparkles size={13} style={{ verticalAlign: '-2px' }} /> 模拟 88% 预算下的副手路由：</strong>
                        <span>{simDecision.provider_name}（{simDecision.model}）— {simDecision.reason}</span>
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
                          <p className="tiny muted" style={{ margin: '4px 0 0' }}>{pr.reason}</p>
                        </div>
                      ))}
                    </div>
                  </div>

                  {/* Configured Model Pool List */}
                  <div className="stack-sm">
                    <div className="spread">
                      <span className="small"><strong>当前模型池（{pool.providers.length}）</strong></span>
                    </div>
                    <div className="hub-pool-list">
                      {pool.providers.map((p) => (
                        <div key={p.id} className="hub-pool-item">
                          <div className="hub-pool-info">
                            <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                              <strong>{p.name}</strong>
                              <Tag tone={p.available ? 'success' : 'warning'}>{p.available ? '可用' : '未就绪'}</Tag>
                              <Tag tone="info">{TIER_LABELS[p.tier] ?? p.tier}</Tag>
                              {p.local && <Tag tone="neutral">本地</Tag>}
                              {p.uncensored && <Tag tone="neutral">无审查</Tag>}
                              {p.vision && <Tag tone="neutral">视觉</Tag>}
                              {p.search && <Tag tone="neutral">联网</Tag>}
                            </div>
                            <div className="tiny muted">
                              ID: <code>{p.id}</code> · 模型: <code>{p.model}</code>
                              {p.base_url ? ` · ${p.base_url}` : ''}
                              {p.cost_mode === 'subscription' ? ' · 订阅制' : p.cost_mode === 'free' ? ' · 免费' : ` · ¥${p.input_cny_per_million}/¥${p.output_cny_per_million} /1M`}
                            </div>
                          </div>
                          {p.managed && (
                            <Button size="sm" variant="quiet" disabled={busy} onClick={() => void deletePoolProvider(p.id)} aria-label={`移除 ${p.name}`}>
                              <Trash2 size={14} /> 移除
                            </Button>
                          )}
                        </div>
                      ))}
                    </div>
                  </div>

                  {/* Add Custom Model Form */}
                  {pool.editable && (
                    <Fold title="添加自定义模型（Ollama / DeepSeek / Claude / OpenAI 兼容）" summary="支持本地零成本模型与第三方 API">
                      <div className="stack-sm" style={{ paddingTop: 6 }}>
                        <div className="hub-form-grid">
                          <label className="field">
                            <span className="tiny muted">模型 ID（英文/数字/短横线）</span>
                            <input className="input" placeholder="ollama-qwen 或 deepseek-v3" value={pId} onChange={(e) => setPId(e.target.value)} />
                          </label>
                          <label className="field">
                            <span className="tiny muted">显示名称</span>
                            <input className="input" placeholder="本地 Ollama Qwen2.5" value={pName} onChange={(e) => setPName(e.target.value)} />
                          </label>
                          <label className="field">
                            <span className="tiny muted">接口协议</span>
                            <select className="input" value={pProtocol} onChange={(e) => setPProtocol(e.target.value)}>
                              <option value="openai">OpenAI Chat Completions</option>
                              <option value="responses">OpenAI Responses</option>
                              <option value="anthropic">Anthropic Messages</option>
                            </select>
                          </label>
                          <label className="field">
                            <span className="tiny muted">能力档位</span>
                            <select className="input" value={pTier} onChange={(e) => setPTier(e.target.value)}>
                              <option value="local">本地零费 (local)</option>
                              <option value="fast">轻量高速 (fast)</option>
                              <option value="balanced">均衡主力 (balanced)</option>
                              <option value="reasoning">深度推理 (reasoning)</option>
                            </select>
                          </label>
                          <label className="field">
                            <span className="tiny muted">Base URL</span>
                            <input className="input" placeholder="http://127.0.0.1:11434/v1" value={pBaseURL} onChange={(e) => setPBaseURL(e.target.value)} />
                          </label>
                          <label className="field">
                            <span className="tiny muted">模型名</span>
                            <input className="input" placeholder="qwen2.5:14b / deepseek-chat" value={pModel} onChange={(e) => setPModel(e.target.value)} />
                          </label>
                          <label className="field">
                            <span className="tiny muted">API Key（本地模型可留空）</span>
                            <input className="input" type="password" placeholder="sk-..." value={pKey} onChange={(e) => setPKey(e.target.value)} />
                          </label>
                          <div className="row" style={{ gap: 8 }}>
                            <label className="field grow">
                              <span className="tiny muted">输入单价 (¥/1M)</span>
                              <input className="input" type="number" min={0} step="0.1" value={pInPrice} onChange={(e) => setPInPrice(e.target.value)} />
                            </label>
                            <label className="field grow">
                              <span className="tiny muted">输出单价 (¥/1M)</span>
                              <input className="input" type="number" min={0} step="0.1" value={pOutPrice} onChange={(e) => setPOutPrice(e.target.value)} />
                            </label>
                          </div>
                        </div>
                        <div className="row" style={{ gap: 16, flexWrap: 'wrap' }}>
                          <label className="hub-check-inline">
                            <input type="checkbox" checked={pLocal} onChange={(e) => setPLocal(e.target.checked)} />
                            <span className="small">本地私有模型</span>
                          </label>
                          <label className="hub-check-inline">
                            <input type="checkbox" checked={pUncensored} onChange={(e) => setPUncensored(e.target.checked)} />
                            <span className="small">支持无审查/深度隐私对话</span>
                          </label>
                          <label className="hub-check-inline">
                            <input type="checkbox" checked={pVision} onChange={(e) => setPVision(e.target.checked)} />
                            <span className="small">支持识图 (Vision)</span>
                          </label>
                        </div>
                        <div>
                          <Button variant="primary" size="sm" disabled={busy} onClick={() => void addPoolProvider()}>
                            <Plus size={14} /> 加入模型池
                          </Button>
                        </div>
                      </div>
                    </Fold>
                  )}
                </div>
              ) : null}
            </div>
          </Fold>
        </Sheet>
      </section>
    </div>
  )
}
