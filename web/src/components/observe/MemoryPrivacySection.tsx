import { useEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router'
import { ArrowUpRight, ChevronDown, Lock, Search, Shield, X } from 'lucide-react'
import { memoryKindLabel } from '../../domain/labels'
import {
  resolveModelTrustTier,
  type MemoryPolicy,
  type ModelTrustTier,
  type GroupOption,
  type MemoryPolicySnapshot,
} from '../../domain/memoryPolicy'
import { connectorLabel } from '../../domain/observe'
import type { Agent, MemoryKind } from '../../domain/types'
import { useStore } from '../../store/context'
import { useMemoryCount } from '../../store/memories'
import { Chip } from '../controls'
import { MemoryActivitySettings } from '../MemoryActivitySettings'
import { PrivacyDrawerOverview } from './PrivacyDrawerOverview'
import { Empty, Fold, SaveMark, Sheet, Switch, Tag, type SaveState } from '../ui'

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

function truncateMiddle(text: string, maxLen = 34): string {
  if (text.length <= maxLen) return text
  const keep = Math.floor((maxLen - 1) / 2)
  return `${text.slice(0, keep)}…${text.slice(text.length - keep)}`
}

function AgentAccessRow({ agent, totalMemories }: { agent: Agent; totalMemories: number }) {
  const { dispatch } = useStore()
  const [mark, run] = useSaving()
  const seen = useMemoryCount(agent)
  const update = (patch: Partial<Agent>) => run(() => dispatch({ type: 'updateAgent', id: agent.id, patch }))
  const coveragePct = totalMemories > 0 ? Math.min(100, Math.round((seen / totalMemories) * 100)) : 0

  return (
    <div className="item">
      <div className="grow stack-sm" style={{ gap: 8 }}>
        <div className="spread">
          <div className="row" style={{ gap: 8 }}>
            <span className="item-title" title={agent.name}>{truncateMiddle(agent.name, 42)}</span>
            <Tag tone={agent.enabled ? 'success' : 'neutral'}>{agent.enabled ? '已启用' : '已停用'}</Tag>
            <SaveMark state={mark} />
          </div>
          <span className="obs-meta-text">按当前范围最多可用 {seen} 条记忆</span>
        </div>
        {totalMemories > 0 && (
          <div className="obs-agent-cov" aria-label={`${agent.name} 记忆覆盖率 ${coveragePct}%`}>
            <div className="obs-prop-track" aria-hidden="true">
              <div
                className="obs-prop-fill"
                style={{ width: `${coveragePct}%`, background: agent.enabled ? 'var(--chart-1)' : 'var(--label-3)' }}
              />
            </div>
            <span className="obs-mono obs-meta-text">{coveragePct}%</span>
          </div>
        )}
        <div className="row" style={{ gap: 6, flexWrap: 'wrap' }} role="group" aria-label={`${agent.name} 可读取的记忆类型`}>
          {(Object.keys(memoryKindLabel) as MemoryKind[]).map((kind) => {
            const on = agent.memoryKinds.includes(kind)
            return (
              <Chip
                key={kind}
                on={on}
                disabled={!agent.enabled || mark === 'saving'}
                onToggle={() =>
                  void update({ memoryKinds: on ? agent.memoryKinds.filter((k) => k !== kind) : [...agent.memoryKinds, kind] })
                }
              >
                {memoryKindLabel[kind]}
              </Chip>
            )
          })}
        </div>
        <div className="spread">
          <span className="obs-meta-text">
            {agent.includeInferred ? '当前包含未确认的 AI 推测' : '当前仅使用你确认或亲口说过的记忆'}
          </span>
          <Switch
            label={`${agent.name} 包含推测`}
            checked={agent.includeInferred}
            disabled={!agent.enabled || mark === 'saving'}
            onChange={(v) => void update({ includeInferred: v })}
          />
        </div>
      </div>
    </div>
  )
}

const DEFAULT_CONNECTOR_CHOICES = [
  'desk',
  'telegram',
  'archive-records',
  'capture',
  'memory-input',
  'file-import',
]

const TRUST_TIERS: Array<{ key: ModelTrustTier; label: string; short: string; note: string }> = [
  { key: 'local', label: '本地 / 私有', short: '本地', note: '最高信任，可读取全部敏感记忆与通道' },
  { key: 'trusted_cloud', label: '云端主力', short: '云端主力', note: '受上方「允许云端读取敏感」开关控制' },
  { key: 'restricted', label: '受限外部', short: '受限', note: '永不发送任何敏感分组与敏感通道原文' },
]

export function MemoryPrivacySection({
  draft, setDraft, snapshot, groupOptions,
}: {
  draft: MemoryPolicy
  setDraft: (update: (current: MemoryPolicy) => MemoryPolicy) => void
  snapshot: MemoryPolicySnapshot | null
  groupOptions: GroupOption[]
}) {
  const { state } = useStore()
  const [sensitiveSearch, setSensitiveSearch] = useState('')
  const [pickerOpen, setPickerOpen] = useState(false)
  const [showDisabledModels, setShowDisabledModels] = useState(false)
  const excludedThings =
    snapshot?.excludedThings ??
    Object.keys(state.excludedMemories).filter((id) => (state.excludedMemories[id]?.length ?? 0) > 0).length
  const excludedMemories =
    snapshot?.excludedMemories ??
    Object.values(state.excludedMemories).reduce((sum, list) => sum + (list?.length ?? 0), 0)

  const groupNameByKey = useMemo(() => {
    const map = new Map<string, { name: string; count: number }>()
    for (const g of groupOptions) map.set(g.key, { name: g.name, count: g.count })
    return map
  }, [groupOptions])

  const pickerMatches = useMemo(() => {
    const selected = new Set(draft.sensitivity.sensitiveGroups)
    const q = sensitiveSearch.trim().toLowerCase()
    const pool = groupOptions.filter((g) => !selected.has(g.key))
    if (!q) return pool.slice(0, 12)
    return pool
      .filter((g) => g.name.toLowerCase().includes(q) || g.key.toLowerCase().includes(q))
      .slice(0, 20)
  }, [draft.sensitivity.sensitiveGroups, groupOptions, sensitiveSearch])

  const connectorOptions = useMemo(() => {
    const map = new Map<string, number>()
    for (const c of snapshot?.connectors ?? []) map.set(c.connector, c.count)
    for (const c of DEFAULT_CONNECTOR_CHOICES) {
      if (!map.has(c)) map.set(c, 0)
    }
    return [...map.entries()].map(([connector, count]) => ({ connector, count }))
  }, [snapshot])

  const enabledAgents = useMemo(() => state.agents.filter((a) => a.enabled), [state.agents])
  const disabledAgents = useMemo(() => state.agents.filter((a) => !a.enabled), [state.agents])
  const visibleModels = showDisabledModels ? [...enabledAgents, ...disabledAgents] : enabledAgents.length > 0 ? enabledAgents : state.agents

  const addSensitiveGroup = (key: string) => {
    const trimmed = key.trim()
    if (!trimmed) return
    setDraft((cur) => {
      if (cur.sensitivity.sensitiveGroups.includes(trimmed)) return cur
      return {
        ...cur,
        sensitivity: {
          ...cur.sensitivity,
          sensitiveGroups: [...cur.sensitivity.sensitiveGroups, trimmed],
        },
      }
    })
    setSensitiveSearch('')
    setPickerOpen(false)
  }

  const removeSensitiveGroup = (key: string) => {
    setDraft((cur) => ({
      ...cur,
      sensitivity: {
        ...cur.sensitivity,
        sensitiveGroups: cur.sensitivity.sensitiveGroups.filter((k) => k !== key),
      },
    }))
  }

  const toggleSensitiveConnector = (conn: string) => {
    setDraft((cur) => {
      const exists = cur.sensitivity.sensitiveConnectors.includes(conn)
      return {
        ...cur,
        sensitivity: {
          ...cur.sensitivity,
          sensitiveConnectors: exists
            ? cur.sensitivity.sensitiveConnectors.filter((k) => k !== conn)
            : [...cur.sensitivity.sensitiveConnectors, conn],
        },
      }
    })
  }

  return (
    <Sheet
      title={<h3>3. 隐私防火墙与模型信任清单</h3>}
      aside={
        <Link className="obs-action-link" to="/settings?tab=models">
          <span>模型连接与路由</span>
          <ArrowUpRight size={13} />
        </Link>
      }
      pad
    >
      <PrivacyDrawerOverview policy={draft} snapshot={snapshot} />
      <div className="obs-firewall-grid">
        {/* Left: Sensitive Groups Short-List + Search Picker + Sensitive Channels + 2 Switches */}
        <div className="stack">
          <div className="stack-sm">
            <div className="row" style={{ gap: 6 }}>
              <Lock size={15} />
              <span className="obs-slider-lbl">
                已划红线的敏感分组（{draft.sensitivity.sensitiveGroups.length} 组）
              </span>
            </div>

            {draft.sensitivity.sensitiveGroups.length === 0 ? (
              <p className="obs-meta-text" style={{ margin: 0 }}>
                尚未指定敏感分组。在下方搜索分组名即可加入隐私红线。
              </p>
            ) : (
              <div className="obs-redline-list" role="list" aria-label="已选敏感分组">
                {draft.sensitivity.sensitiveGroups.map((key) => {
                  const meta = groupNameByKey.get(key)
                  return (
                    <span key={key} className="obs-redline-pill" role="listitem">
                      <Lock size={12} aria-hidden="true" />
                      <span>
                        {meta ? `${meta.name}（${meta.count}）` : key}
                      </span>
                      <button
                        type="button"
                        className="obs-clear-btn"
                        aria-label={`移出敏感红线 ${meta?.name ?? key}`}
                        onClick={() => removeSensitiveGroup(key)}
                      >
                        <X size={13} />
                      </button>
                    </span>
                  )
                })}
              </div>
            )}

            {/* Searchable Picker replacing 60-chip wall */}
            <div className="obs-picker-wrap">
              <label className="search">
                <Search size={15} />
                <input
                  type="search"
                  placeholder={
                    groupOptions.length > 0
                      ? `搜索并加入敏感分组（共 ${groupOptions.length} 组）…`
                      : '输入敏感分组键名（如 self:identity）…'
                  }
                  aria-label="搜索并添加敏感记忆分组"
                  value={sensitiveSearch}
                  onFocus={() => setPickerOpen(true)}
                  onChange={(e) => {
                    setSensitiveSearch(e.target.value)
                    setPickerOpen(true)
                  }}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' && sensitiveSearch.trim()) {
                      e.preventDefault()
                      if (pickerMatches.length > 0) addSensitiveGroup(pickerMatches[0].key)
                      else addSensitiveGroup(sensitiveSearch)
                    } else if (e.key === 'Escape') {
                      setPickerOpen(false)
                    }
                  }}
                />
                {sensitiveSearch && (
                  <button
                    type="button"
                    className="obs-clear-btn"
                    aria-label="清空敏感分组搜索"
                    onClick={() => setSensitiveSearch('')}
                  >
                    <X size={13} />
                  </button>
                )}
              </label>

              {pickerOpen && (pickerMatches.length > 0 || sensitiveSearch.trim()) && (
                <div className="obs-picker-dropdown" role="listbox" aria-label="候选敏感记忆分组">
                  {pickerMatches.map((g) => (
                    <button
                      key={g.key}
                      type="button"
                      role="option"
                      aria-selected={false}
                      className="obs-picker-option"
                      onClick={() => addSensitiveGroup(g.key)}
                    >
                      <span>
                        {g.name} <span className="obs-meta-text">（{g.count} 条）</span>
                      </span>
                      <span className="obs-picker-add">+ 加入红线</span>
                    </button>
                  ))}
                  {sensitiveSearch.trim() &&
                    !groupOptions.some((g) => g.key === sensitiveSearch.trim()) && (
                      <button
                        type="button"
                        role="option"
                        aria-selected={false}
                        className="obs-picker-option"
                        onClick={() => addSensitiveGroup(sensitiveSearch)}
                      >
                        <span>
                          自定义分组键 <code className="obs-mono">{sensitiveSearch.trim()}</code>
                        </span>
                        <span className="obs-picker-add">+ 加入红线</span>
                      </button>
                    )}
                  <button
                    type="button"
                    className="obs-picker-close"
                    onClick={() => setPickerOpen(false)}
                  >
                    收起候选列表
                  </button>
                </div>
              )}
            </div>
          </div>

          <div className="stack-sm">
            <div className="row" style={{ gap: 6 }}>
              <Shield size={15} />
              <span className="obs-slider-lbl">敏感来源通道</span>
            </div>
            <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
              {connectorOptions.map((c) => {
                const on = draft.sensitivity.sensitiveConnectors.includes(c.connector)
                return (
                  <Chip key={c.connector} on={on} onToggle={() => toggleSensitiveConnector(c.connector)}>
                    {on ? '🔒 ' : ''}
                    {connectorLabel(c.connector)}
                    {c.count > 0 ? `（${c.count}）` : ''}
                  </Chip>
                )
              })}
            </div>
          </div>

          <div className="obs-switch-box">
            <div className="spread" style={{ gap: 12 }}>
              <div>
                <div className="obs-slider-lbl">允许「云端主力模型」读取敏感记忆</div>
                <div className="obs-meta-text">关闭时，敏感分组与通道仅限本地/私有模型读取</div>
              </div>
              <Switch
                label="允许云端主力读取敏感记忆"
                checked={draft.sensitivity.allowTrustedCloudSensitive}
                onChange={(v) =>
                  setDraft((cur) => ({
                    ...cur,
                    sensitivity: { ...cur.sensitivity, allowTrustedCloudSensitive: v },
                  }))
                }
              />
            </div>
            <div className="spread" style={{ gap: 12, paddingTop: 12, borderTop: '1px solid var(--sep)' }}>
              <div>
                <div className="obs-slider-lbl">外网搜索脱敏红线</div>
                <div className="obs-meta-text">禁止将敏感分组中的个人信息拼入公网搜索词</div>
              </div>
              <Switch
                label="外网搜索脱敏红线"
                checked={draft.sensitivity.blockSensitiveWebSearch}
                onChange={(v) =>
                  setDraft((cur) => ({
                    ...cur,
                    sensitivity: { ...cur.sensitivity, blockSensitiveWebSearch: v },
                  }))
                }
              />
            </div>
          </div>

          <p className="obs-meta-text" style={{ margin: 0 }}>
            局部例外：当前共有 <strong>{excludedThings}</strong> 个事项单独排除了{' '}
            <strong>{excludedMemories}</strong> 条记忆。
          </p>
        </div>

        {/* Right: Unified 3-Tier Model Trust List */}
        <div className="stack-sm">
          <span className="obs-slider-lbl">模型信任分级</span>
          {state.agents.length === 0 ? (
            <Empty>还没有配置模型。前往设置连接模型后，在这里分配信任等级。</Empty>
          ) : (
            <>
              <div className="obs-tier-list">
                {visibleModels.map((agent) => {
                  const tier = resolveModelTrustTier(draft, agent.id, agent.channel)
                  const canSeeSensitive =
                    tier === 'local' ||
                    (tier === 'trusted_cloud' && draft.sensitivity.allowTrustedCloudSensitive)
                  return (
                    <div key={agent.id} className={`obs-tier-row${agent.enabled ? '' : ' disabled'}`}>
                      <div className="grow" style={{ minWidth: 0 }}>
                        <div className="obs-tier-name-line">
                          <span className="obs-tier-name" title={agent.name}>
                            {truncateMiddle(agent.name, 30)}
                          </span>
                          {!agent.enabled && <span className="obs-meta-text">已停用</span>}
                        </div>
                        <div className="obs-meta-text obs-tier-sub">
                          <span className={`obs-dot ${canSeeSensitive ? 'ok' : 'warn'}`} aria-hidden="true" />
                          <span>{canSeeSensitive ? '可看敏感' : '屏蔽敏感'}</span>
                          <span>· {agent.channel}</span>
                        </div>
                      </div>

                      <div className="obs-tier-pills" role="group" aria-label={`${agent.name} 信任圈分级`}>
                        {TRUST_TIERS.map((t) => (
                          <button
                            key={t.key}
                            type="button"
                            aria-pressed={tier === t.key}
                            className={`obs-tier-pill${tier === t.key ? ' active' : ''}`}
                            onClick={() =>
                              setDraft((cur) => ({
                                ...cur,
                                sensitivity: {
                                  ...cur.sensitivity,
                                  modelTrustTiers: {
                                    ...cur.sensitivity.modelTrustTiers,
                                    [agent.id]: t.key,
                                  },
                                },
                              }))
                            }
                          >
                            {t.short}
                          </button>
                        ))}
                      </div>
                    </div>
                  )
                })}
              </div>

              {enabledAgents.length > 0 && disabledAgents.length > 0 && (
                <button
                  type="button"
                  className="obs-text-link"
                  aria-expanded={showDisabledModels}
                  onClick={() => setShowDisabledModels((v) => !v)}
                >
                  <ChevronDown
                    size={14}
                    className={`obs-chevron${showDisabledModels ? ' open' : ''}`}
                    style={{ verticalAlign: '-2px', marginRight: 4 }}
                  />
                  {showDisabledModels
                    ? '收起已停用模型'
                    : `展开 ${disabledAgents.length} 个已停用模型`}
                </button>
              )}
            </>
          )}
        </div>
      </div>
    </Sheet>
  )
}

export function MemoryAccessSettings({ agents, totalMemories }: { agents: Agent[]; totalMemories: number }) {
  return (
    <Sheet>
      <Fold
        title="高级：单模型细粒度覆写 & 单条记忆权重微调"
        summary="按需展开"
      >
        <div className="stack" style={{ paddingTop: 12 }}>
          <div className="stack-sm">
            <span className="obs-slider-lbl">单模型记忆类型与推测开关覆写</span>
            {agents.length === 0 ? (
              <Empty>还没有配置模型。</Empty>
            ) : (
              <div className="list">
                {agents.map((agent) => (
                  <AgentAccessRow key={agent.id} agent={agent} totalMemories={totalMemories} />
                ))}
              </div>
            )}
          </div>

          <div className="stack-sm" style={{ paddingTop: 16, borderTop: '1px solid var(--sep)' }}>
            <span className="obs-slider-lbl">单条记忆半衰期与强化上限微调</span>
            <MemoryActivitySettings />
          </div>
        </div>
      </Fold>
    </Sheet>
  )
}
