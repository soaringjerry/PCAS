import { useEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router'
import {
  ArrowUpRight,
  ChevronDown,
  Flame,
  Lock,
  Pin,
  Plus,
  RotateCcw,
  Save,
  Search,
  Shield,
  Sliders,
  Snowflake,
  Sun,
  Trash2,
  X,
} from 'lucide-react'
import { memoryKindLabel } from '../../domain/labels'
import {
  DECAY_PRESETS,
  defaultMemoryPolicy,
  exposureAt,
  policyEqual,
  resolveModelTrustTier,
  simulateHeat,
  type AutoActionTrustMode,
  type ChatTrustMode,
  type GroupDecayOverride,
  type MemoryPolicy,
  type ModelTrustTier,
  type NoiseCleanupLevel,
} from '../../domain/memoryPolicy'
import { connectorLabel } from '../../domain/observe'
import { formatTimestamp } from '../../domain/time'
import type { Agent, MemoryKind } from '../../domain/types'
import { useStore } from '../../store/context'
import { useMemoryCount } from '../../store/memories'
import { useMemoryPolicy } from '../../store/observe'
import { useToast } from '../../store/toast'
import { Chip } from '../controls'
import { MemoryActivitySettings } from '../MemoryActivitySettings'
import { Button, Empty, Fold, SaveMark, Sheet, Spinner, Switch, Tag, type SaveState } from '../ui'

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

function formatSignedDelta(cur: number, base: number): string {
  const diff = cur - base
  return diff > 0 ? `+${diff}` : `${diff}`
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

// Smooth logarithmic X-axis: x(d) = log(1 + d) / log(1 + 365)
// Spreads 7d (~35%), 30d (~58%), 90d (~76%), 180d (~88%), 365d (100%) evenly without crowding!
const CURVE_W = 540
const CURVE_H = 236
const CURVE_PAD_L = 44
const CURVE_PAD_R = 18
const CURVE_PAD_T = 18
const CURVE_PAD_B = 34
const CURVE_PLOT_W = CURVE_W - CURVE_PAD_L - CURVE_PAD_R
const CURVE_PLOT_H = CURVE_H - CURVE_PAD_T - CURVE_PAD_B
const CURVE_MAX_DAYS = 365
const LOG_MAX = Math.log(1 + CURVE_MAX_DAYS)

function curveX(day: number): number {
  const clamped = Math.max(0, Math.min(CURVE_MAX_DAYS, day))
  return CURVE_PAD_L + (Math.log(1 + clamped) / LOG_MAX) * CURVE_PLOT_W
}

function dayFromCurveX(x: number): number {
  const ratio = Math.max(0, Math.min(1, (x - CURVE_PAD_L) / CURVE_PLOT_W))
  return Math.round(Math.exp(ratio * LOG_MAX) - 1)
}

function curveY(exp: number): number {
  return CURVE_PAD_T + (1 - exp) * CURVE_PLOT_H
}

function buildLogDecayCurvePath(halfLife: number, stability = 1): string {
  const pts: string[] = []
  const steps = 80
  for (let i = 0; i <= steps; i++) {
    const ratio = i / steps
    const d = Math.exp(ratio * LOG_MAX) - 1
    const val = exposureAt(d, halfLife, stability, false)
    pts.push(`${i === 0 ? 'M' : 'L'}${curveX(d).toFixed(1)},${curveY(val).toFixed(1)}`)
  }
  return pts.join(' ')
}

function DecayCurveChart({
  semanticDays,
  episodicDays,
  referenceDays,
  reinforcementCap,
}: {
  semanticDays: number
  episodicDays: number
  referenceDays: number
  reinforcementCap: number
}) {
  const [hoverDay, setHoverDay] = useState<number | null>(null)

  const semPath = useMemo(() => buildLogDecayCurvePath(semanticDays, 1), [semanticDays])
  const semReinforcedPath = useMemo(
    () => buildLogDecayCurvePath(semanticDays, Math.min(3, Math.max(1.5, reinforcementCap * 0.4))),
    [reinforcementCap, semanticDays],
  )
  const epiPath = useMemo(() => buildLogDecayCurvePath(episodicDays, 1), [episodicDays])
  const refPath = useMemo(() => buildLogDecayCurvePath(referenceDays, 1), [referenceDays])

  const inspectDay = hoverDay ?? 30
  const semPct = Math.round(exposureAt(inspectDay, semanticDays, 1, false) * 100)
  const epiPct = Math.round(exposureAt(inspectDay, episodicDays, 1, false) * 100)
  const refPct = Math.round(exposureAt(inspectDay, referenceDays, 1, false) * 100)

  const handleMove = (e: React.MouseEvent<SVGSVGElement>) => {
    const rect = e.currentTarget.getBoundingClientRect()
    const relX = ((e.clientX - rect.left) / rect.width) * CURVE_W
    setHoverDay(dayFromCurveX(relX))
  }

  const xTicks = [0, 7, 30, 90, 180, 365]

  return (
    <div className="obs-curve-box">
      <div className="obs-curve-head">
        <span className="obs-curve-title">三层记忆遗忘曲线（对数时间轴）</span>
        <span className="obs-meta-text obs-mono">
          第 {inspectDay} 天：长期 {semPct}% · 经历 {epiPct}% · 参考 {refPct}%
        </span>
      </div>

      <svg
        viewBox={`0 0 ${CURVE_W} ${CURVE_H}`}
        className="obs-curve-svg"
        role="img"
        aria-label={`三层记忆遗忘曲线图：长期事实半衰期 ${semanticDays} 天，日常经历 ${episodicDays} 天，外部参考 ${referenceDays} 天`}
        onMouseMove={handleMove}
        onMouseLeave={() => setHoverDay(null)}
      >
        <rect x={CURVE_PAD_L} y={curveY(1)} width={CURVE_PLOT_W} height={curveY(0.6) - curveY(1)} className="obs-band-hot" />
        <rect x={CURVE_PAD_L} y={curveY(0.6)} width={CURVE_PLOT_W} height={curveY(0.2) - curveY(0.6)} className="obs-band-fading" />
        <rect x={CURVE_PAD_L} y={curveY(0.2)} width={CURVE_PLOT_W} height={curveY(0) - curveY(0.2)} className="obs-band-dormant" />

        {[1, 0.6, 0.2, 0].map((v) => (
          <g key={v}>
            <line
              x1={CURVE_PAD_L}
              x2={CURVE_PAD_L + CURVE_PLOT_W}
              y1={curveY(v)}
              y2={curveY(v)}
              stroke="var(--sep)"
              strokeDasharray={v === 0.6 || v === 0.2 ? '3 3' : undefined}
            />
            <text x={CURVE_PAD_L - 8} y={curveY(v) + 4} textAnchor="end" className="obs-curve-tick">
              {Math.round(v * 100)}%
            </text>
          </g>
        ))}

        {xTicks.map((d) => (
          <g key={d}>
            <line
              x1={curveX(d)}
              x2={curveX(d)}
              y1={CURVE_PAD_T}
              y2={CURVE_PAD_T + CURVE_PLOT_H}
              stroke="var(--sep)"
              strokeOpacity={0.5}
            />
            <text x={curveX(d)} y={CURVE_H - 10} textAnchor="middle" className="obs-curve-tick">
              {d === 0 ? '今天' : `${d}天`}
            </text>
          </g>
        ))}

        <text x={CURVE_PAD_L + CURVE_PLOT_W - 6} y={curveY(0.84)} textAnchor="end" className="obs-band-lbl">
          热门活跃 (&gt;60%)
        </text>
        <text x={CURVE_PAD_L + CURVE_PLOT_W - 6} y={curveY(0.42)} textAnchor="end" className="obs-band-lbl">
          逐渐变淡 (20–60%)
        </text>
        <text x={CURVE_PAD_L + CURVE_PLOT_W - 6} y={curveY(0.08)} textAnchor="end" className="obs-band-lbl">
          沉睡抽屉 (&lt;20%)
        </text>

        <line
          x1={CURVE_PAD_L}
          x2={CURVE_PAD_L + CURVE_PLOT_W}
          y1={curveY(1)}
          y2={curveY(1)}
          stroke="#10b981"
          strokeWidth={1.7}
          strokeDasharray="6 4"
        />

        <path d={semReinforcedPath} fill="none" stroke="#f59e0b" strokeWidth={1.4} strokeDasharray="4 4" strokeOpacity={0.55} />
        <path d={semPath} fill="none" stroke="#f59e0b" strokeWidth={2.8} strokeLinecap="round" />
        <path d={epiPath} fill="none" stroke="#3b82f6" strokeWidth={2.6} strokeLinecap="round" />
        <path d={refPath} fill="none" stroke="#64748b" strokeWidth={2.4} strokeLinecap="round" />

        <line
          x1={curveX(inspectDay)}
          x2={curveX(inspectDay)}
          y1={CURVE_PAD_T}
          y2={CURVE_PAD_T + CURVE_PLOT_H}
          stroke="var(--label-3)"
          strokeDasharray="2 2"
        />
        <circle cx={curveX(inspectDay)} cy={curveY(semPct / 100)} r={4.5} fill="#f59e0b" stroke="var(--elevated)" strokeWidth={1.5} />
        <circle cx={curveX(inspectDay)} cy={curveY(epiPct / 100)} r={4.5} fill="#3b82f6" stroke="var(--elevated)" strokeWidth={1.5} />
        <circle cx={curveX(inspectDay)} cy={curveY(refPct / 100)} r={4} fill="#64748b" stroke="var(--elevated)" strokeWidth={1.5} />
      </svg>

      <div className="obs-curve-legend">
        <span className="obs-leg-item">
          <i style={{ background: '#10b981' }} /> 永久置顶
        </span>
        <span className="obs-leg-item">
          <i style={{ background: '#f59e0b' }} /> 长期事实（{semanticDays}天）
        </span>
        <span className="obs-leg-item">
          <i style={{ background: '#3b82f6' }} /> 日常经历（{episodicDays}天）
        </span>
        <span className="obs-leg-item">
          <i style={{ background: '#64748b' }} /> 外部参考（{referenceDays}天）
        </span>
      </div>
    </div>
  )
}

function deltaBadge(cur: number, base: number) {
  const diff = cur - base
  if (diff === 0) return null
  return (
    <span className={`obs-delta-pill${diff > 0 ? ' up' : ' down'}`}>
      {diff > 0 ? `+${diff}` : diff}
    </span>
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

const CHAT_MODE_NOTE: Record<ChatTrustMode, string> = {
  strict: '屏蔽未确认的 AI 推测与别人转述，只带入你亲口说或确认过的记忆。',
  balanced: '以亲口确认和随口提及为主，参考明确转述，不带入纯 AI 猜测。',
  open: '允许带入全部线索（含 AI 推测），联想更全，回答细节建议自行核对。',
}

const AUTO_ACTION_NOTE: Record<AutoActionTrustMode, string> = {
  strict: '拿不准的待办或日程变更先放入「待确认」，等你点头再落库。',
  balanced: '允许结合长期稳定习惯自动整理，减少打扰。',
}

const CLEANUP_NOTE: Record<NoiseCleanupLevel, string> = {
  conservative: '尽量保持原样，只处理明确过期的一次性行程。',
  standard: '定期将过期日程移出日历，原始记忆完整保留且随时可放回。',
  aggressive: '更积极精简长期不活跃条目，保持工作区与 Prompt 极简。',
}

/** Memory Rules Lab v3 (P5):
 *  - Smooth log(1+d) forgetting curve + 3 presets + sliders + group overrides
 *  - 3 fill-in-the-blank Chinese sentences replacing dense radio-card walls
 *  - Sensitive groups short removable list + searchable picker (zero 60-chip wall!)
 *  - Unified 3-tier Model Trust List (long names middle-truncated, disabled collapsed)
 *  - Conditional dirty Save Bar with concrete live diff sentence */
export function ObserveMemoryTab() {
  const { state } = useStore()
  const toast = useToast()
  const tz = state.settings.timezone ?? 'UTC'
  const polState = useMemoryPolicy(true)

  const serverPolicy = useMemo<MemoryPolicy>(() => {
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
  }, [polState.data])

  const [draftState, setDraftState] = useState<{ base: MemoryPolicy | null; value: MemoryPolicy }>({
    base: null,
    value: defaultMemoryPolicy(),
  })
  const draft = draftState.base === serverPolicy ? draftState.value : serverPolicy
  const setDraft = (updater: (cur: MemoryPolicy) => MemoryPolicy) => {
    setDraftState((prev) => {
      const cur = prev.base === serverPolicy ? prev.value : serverPolicy
      return { base: serverPolicy, value: updater(cur) }
    })
  }

  const [syncAgents, setSyncAgents] = useState(true)
  const [newGroupKey, setNewGroupKey] = useState('')
  const [newGroupDays, setNewGroupDays] = useState(365)
  const [newGroupPinned, setNewGroupPinned] = useState(false)
  const [sensitiveSearch, setSensitiveSearch] = useState('')
  const [pickerOpen, setPickerOpen] = useState(false)
  const [showDisabledModels, setShowDisabledModels] = useState(false)

  const dirty = !policyEqual(draft, serverPolicy)

  const snapshot = polState.data
  const samples = useMemo(() => (Array.isArray(snapshot?.samples) ? snapshot.samples : []), [snapshot])
  const sampleScale = snapshot?.sampleScale ?? 1
  const baseHeat = useMemo(
    () =>
      snapshot?.heat && typeof snapshot.heat.total === 'number'
        ? snapshot.heat
        : simulateHeat(serverPolicy, samples, sampleScale),
    [sampleScale, samples, serverPolicy, snapshot],
  )
  const liveHeat = useMemo(
    () =>
      dirty && samples.length > 0
        ? simulateHeat(draft, samples, sampleScale, baseHeat)
        : baseHeat,
    [baseHeat, dirty, draft, sampleScale, samples],
  )

  const pending = state.candidates.filter((c) => c.state === 'pending').length
  const totalMemories =
    typeof snapshot?.heat?.total === 'number'
      ? snapshot.heat.total
      : (state.memoryTotal ?? state.memories.length)
  const excludedThings =
    snapshot?.excludedThings ??
    Object.keys(state.excludedMemories).filter((id) => (state.excludedMemories[id]?.length ?? 0) > 0).length
  const excludedMemories =
    snapshot?.excludedMemories ??
    Object.values(state.excludedMemories).reduce((sum, list) => sum + (list?.length ?? 0), 0)

  const trustCounts = {
    stated: snapshot?.trust?.stated ?? 0,
    tentative: snapshot?.trust?.tentative ?? 0,
    reported: snapshot?.trust?.reported ?? 0,
    inferred: snapshot?.trust?.inferred ?? 0,
  }
  const trustTotal = Math.max(
    trustCounts.stated + trustCounts.tentative + trustCounts.reported + trustCounts.inferred,
    1,
  )
  const layerCounts = {
    semantic: snapshot?.layers?.semantic ?? 0,
    episodic: snapshot?.layers?.episodic ?? 0,
    reference: snapshot?.layers?.reference ?? 0,
  }

  const groupOptions = useMemo(() => (Array.isArray(snapshot?.groups) ? snapshot.groups : []), [snapshot])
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

  const addGroupOverride = () => {
    const chosen = newGroupKey.trim() || groupOptions[0]?.key || ''
    if (!chosen) return
    const name = groupOptions.find((g) => g.key === chosen)?.name || chosen
    const entry: GroupDecayOverride = {
      groupKey: chosen,
      groupName: name,
      halfLifeDays: newGroupPinned ? 0 : Math.max(1, Math.min(3650, newGroupDays)),
      pinned: newGroupPinned,
    }
    setDraft((cur) => ({
      ...cur,
      decay: {
        ...cur.decay,
        groupOverrides: [...cur.decay.groupOverrides.filter((g) => g.groupKey !== chosen), entry],
      },
    }))
    setNewGroupKey('')
  }

  const removeGroupOverride = (groupKey: string) => {
    setDraft((cur) => ({
      ...cur,
      decay: {
        ...cur.decay,
        groupOverrides: cur.decay.groupOverrides.filter((g) => g.groupKey !== groupKey),
      },
    }))
  }

  const handleSave = async () => {
    const ok = await polState.save({
      decay: draft.decay,
      trust: draft.trust,
      sensitivity: draft.sensitivity,
      syncAgents,
    })
    if (ok) {
      toast.show('全局记忆规则已保存，并立即生效')
    }
  }

  const sensitiveRuleCount =
    draft.sensitivity.sensitiveGroups.length + draft.sensitivity.sensitiveConnectors.length
  const baseRuleCount =
    serverPolicy.sensitivity.sensitiveGroups.length + serverPolicy.sensitivity.sensitiveConnectors.length

  // Concrete human-readable diff sentence for the sticky Save Bar.
  const impactSummaryParts = useMemo(() => {
    const parts: string[] = []
    if (liveHeat.hot !== baseHeat.hot) {
      parts.push(`热门 ${baseHeat.hot} → ${liveHeat.hot} (${formatSignedDelta(liveHeat.hot, baseHeat.hot)})`)
    }
    if (liveHeat.dormant !== baseHeat.dormant) {
      parts.push(`沉睡 ${baseHeat.dormant} → ${liveHeat.dormant} (${formatSignedDelta(liveHeat.dormant, baseHeat.dormant)})`)
    }
    if (liveHeat.pinned !== baseHeat.pinned) {
      parts.push(`置顶 ${baseHeat.pinned} → ${liveHeat.pinned} (${formatSignedDelta(liveHeat.pinned, baseHeat.pinned)})`)
    }
    if (sensitiveRuleCount !== baseRuleCount) {
      parts.push(`隐私红线 ${baseRuleCount} → ${sensitiveRuleCount} 项`)
    }
    if (
      draft.trust.chatMode !== serverPolicy.trust.chatMode ||
      draft.trust.autoActionMode !== serverPolicy.trust.autoActionMode ||
      draft.trust.noiseCleanupLevel !== serverPolicy.trust.noiseCleanupLevel
    ) {
      parts.push('采信门槛已调整')
    }
    return parts
  }, [baseHeat, baseRuleCount, draft.trust, liveHeat, sensitiveRuleCount, serverPolicy.trust])

  const showSaveBar = dirty || polState.saving || Boolean(polState.saveError)

  return (
    <div className="obs-wide-col stack">
      {/* Top Plain-Language Hero Sentence */}
      <section className="obs-hero-pulse" aria-label="记忆与规则概览">
        <p className="obs-hero-sentence">
          记忆库共 <strong>{totalMemories.toLocaleString('zh-CN')}</strong> 条（热门{' '}
          <strong>{liveHeat.hot}</strong> · 变淡 {liveHeat.fading} · 沉睡 {liveHeat.dormant}
          {liveHeat.pinned > 0 ? ` · 置顶 ${liveHeat.pinned}` : ''}），隐私红线{' '}
          <strong>{sensitiveRuleCount}</strong> 项。
        </p>
        <div className="obs-hero-status-row">
          <span className="obs-meta-text">
            长期事实 {layerCounts.semantic} · 日常经历 {layerCounts.episodic} · 外部参考 {layerCounts.reference}
            {state.organize ? ` · 整理进度 ${state.organize.done}/${state.organize.total}` : ''}
            {draft.updatedAt && !dirty ? ` · 更新于 ${formatTimestamp(draft.updatedAt, tz)}` : ''}
          </span>
          <Link className="obs-action-link" to={pending > 0 ? '/library?pending=1' : '/library'}>
            <span>{pending > 0 ? `审核 ${pending} 条待确认` : '前往知识库'}</span>
            <ArrowUpRight size={13} />
          </Link>
        </div>
      </section>

      {polState.phase === 'loading' && !polState.data && (
        <div className="row obs-meta-text">
          <Spinner /> 正在加载记忆规则与库内样本…
        </div>
      )}

      {/* Conditional Sticky Save Bar — appears ONLY when dirty / saving / error */}
      {showSaveBar && (
        <div className="obs-policy-bar dirty" role="region" aria-label="全局记忆规则保存栏">
          <div className="grow stack-sm" style={{ gap: 4 }}>
            <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
              <strong>保存后影响：</strong>
              <span>
                {impactSummaryParts.length > 0
                  ? impactSummaryParts.join(' · ')
                  : '将更新全局记忆规则并立即对后续召回生效'}
              </span>
              {polState.saveError && <span className="obs-warn-text">{polState.saveError}</span>}
            </div>
            <label className="obs-check-inline obs-meta-text">
              <input
                type="checkbox"
                checked={syncAgents}
                onChange={(e) => setSyncAgents(e.target.checked)}
              />
              <span>同步更新主力模型的「是否参考 AI 推测」开关</span>
            </label>
          </div>
          <div className="obs-policy-actions">
            {dirty && (
              <Button
                size="sm"
                variant="quiet"
                icon={<RotateCcw size={13} />}
                onClick={() => setDraftState({ base: serverPolicy, value: serverPolicy })}
              >
                还原
              </Button>
            )}
            <Button
              size="sm"
              variant="primary"
              disabled={polState.saving || !dirty}
              icon={<Save size={13} />}
              onClick={() => void handleSave()}
            >
              {polState.saving ? '正在保存…' : '保存全库规则并生效'}
            </Button>
          </div>
        </div>
      )}

      {/* SECTION 1: Smooth Log-Scale Forgetting Curve Lab */}
      <Sheet title={<h3>1. 记忆遗忘曲线（对数时间轴）</h3>} pad>
        <div className="stack">
          <div className="obs-preset-row" role="group" aria-label="遗忘曲线快捷预设">
            {DECAY_PRESETS.map((p) => {
              const active =
                draft.decay.semanticHalfLifeDays === p.semanticHalfLifeDays &&
                draft.decay.episodicHalfLifeDays === p.episodicHalfLifeDays &&
                draft.decay.referenceHalfLifeDays === p.referenceHalfLifeDays &&
                draft.decay.reinforcementCap === p.reinforcementCap
              return (
                <button
                  key={p.id}
                  type="button"
                  aria-pressed={active}
                  className={`obs-preset-card${active ? ' active' : ''}`}
                  onClick={() =>
                    setDraft((cur) => ({
                      ...cur,
                      decay: {
                        ...cur.decay,
                        semanticHalfLifeDays: p.semanticHalfLifeDays,
                        episodicHalfLifeDays: p.episodicHalfLifeDays,
                        referenceHalfLifeDays: p.referenceHalfLifeDays,
                        reinforcementCap: p.reinforcementCap,
                      },
                    }))
                  }
                >
                  <div className="obs-preset-title">{p.label}</div>
                  <div className="obs-preset-note">{p.note}</div>
                </button>
              )
            })}
          </div>

          <div className="obs-lab-grid">
            <DecayCurveChart
              semanticDays={draft.decay.semanticHalfLifeDays}
              episodicDays={draft.decay.episodicHalfLifeDays}
              referenceDays={draft.decay.referenceHalfLifeDays}
              reinforcementCap={draft.decay.reinforcementCap}
            />

            <div className="stack">
              <div className="obs-slider-list">
                <label className="obs-slider-row">
                  <div className="spread">
                    <span className="obs-slider-lbl">
                      <i className="obs-dot-inline" style={{ background: '#f59e0b' }} /> 长期事实半衰期
                    </span>
                    <strong className="obs-mono">{draft.decay.semanticHalfLifeDays} 天</strong>
                  </div>
                  <input
                    type="range"
                    aria-label="长期事实半衰期"
                    min={30}
                    max={730}
                    step={15}
                    value={draft.decay.semanticHalfLifeDays}
                    onChange={(e) =>
                      setDraft((cur) => ({
                        ...cur,
                        decay: { ...cur.decay, semanticHalfLifeDays: Number(e.target.value) },
                      }))
                    }
                  />
                  <span className="obs-meta-text">身份、偏好、长期习惯与规则</span>
                </label>

                <label className="obs-slider-row">
                  <div className="spread">
                    <span className="obs-slider-lbl">
                      <i className="obs-dot-inline" style={{ background: '#3b82f6' }} /> 日常经历半衰期
                    </span>
                    <strong className="obs-mono">{draft.decay.episodicHalfLifeDays} 天</strong>
                  </div>
                  <input
                    type="range"
                    aria-label="日常经历半衰期"
                    min={7}
                    max={180}
                    step={1}
                    value={draft.decay.episodicHalfLifeDays}
                    onChange={(e) =>
                      setDraft((cur) => ({
                        ...cur,
                        decay: { ...cur.decay, episodicHalfLifeDays: Number(e.target.value) },
                      }))
                    }
                  />
                  <span className="obs-meta-text">近期行程、会议纪要、日常聊过的事情</span>
                </label>

                <label className="obs-slider-row">
                  <div className="spread">
                    <span className="obs-slider-lbl">
                      <i className="obs-dot-inline" style={{ background: '#64748b' }} /> 外部参考半衰期
                    </span>
                    <strong className="obs-mono">{draft.decay.referenceHalfLifeDays} 天</strong>
                  </div>
                  <input
                    type="range"
                    aria-label="外部参考半衰期"
                    min={1}
                    max={90}
                    step={1}
                    value={draft.decay.referenceHalfLifeDays}
                    onChange={(e) =>
                      setDraft((cur) => ({
                        ...cur,
                        decay: { ...cur.decay, referenceHalfLifeDays: Number(e.target.value) },
                      }))
                    }
                  />
                  <span className="obs-meta-text">导入的邮件通知、临时单据、外部摘录</span>
                </label>

                <label className="obs-slider-row">
                  <div className="spread">
                    <span className="obs-slider-lbl">常用强化倍数上限</span>
                    <strong className="obs-mono">{draft.decay.reinforcementCap}×</strong>
                  </div>
                  <input
                    type="range"
                    aria-label="常用强化倍数上限"
                    min={1}
                    max={20}
                    step={1}
                    value={draft.decay.reinforcementCap}
                    onChange={(e) =>
                      setDraft((cur) => ({
                        ...cur,
                        decay: { ...cur.decay, reinforcementCap: Number(e.target.value) },
                      }))
                    }
                  />
                  <span className="obs-meta-text">
                    每次被回答命中都会延长半衰期，最高 {draft.decay.reinforcementCap} 倍
                  </span>
                </label>
              </div>

              <div className="obs-heat-panel" aria-label="实时记忆库活跃度影响预览">
                <div className="spread" style={{ marginBottom: 8 }}>
                  <span className="obs-slider-lbl">对当前 {liveHeat.total} 条记忆的实时影响</span>
                  {dirty && <Tag tone="accent">模拟预览</Tag>}
                </div>
                <div className="obs-heat-grid">
                  <div className="obs-heat-cell hot">
                    <div className="row" style={{ gap: 5 }}>
                      <Flame size={14} /> 热门
                    </div>
                    <div className="obs-heat-val">
                      {liveHeat.hot} {deltaBadge(liveHeat.hot, baseHeat.hot)}
                    </div>
                  </div>
                  <div className="obs-heat-cell fading">
                    <div className="row" style={{ gap: 5 }}>
                      <Sun size={14} /> 变淡
                    </div>
                    <div className="obs-heat-val">
                      {liveHeat.fading} {deltaBadge(liveHeat.fading, baseHeat.fading)}
                    </div>
                  </div>
                  <div className="obs-heat-cell dormant">
                    <div className="row" style={{ gap: 5 }}>
                      <Snowflake size={14} /> 沉睡
                    </div>
                    <div className="obs-heat-val">
                      {liveHeat.dormant} {deltaBadge(liveHeat.dormant, baseHeat.dormant)}
                    </div>
                  </div>
                  <div className="obs-heat-cell pinned">
                    <div className="row" style={{ gap: 5 }}>
                      <Pin size={14} /> 置顶
                    </div>
                    <div className="obs-heat-val">
                      {liveHeat.pinned} {deltaBadge(liveHeat.pinned, baseHeat.pinned)}
                    </div>
                  </div>
                </div>
              </div>
            </div>
          </div>

          <div className="obs-override-box">
            <div className="obs-slider-lbl" style={{ marginBottom: 10 }}>
              <Sliders size={14} style={{ verticalAlign: '-2px', marginRight: 6 }} />
              按记忆分组设例外（例如将「家人」永久置顶）
            </div>

            {draft.decay.groupOverrides.length > 0 && (
              <div className="obs-override-list">
                {draft.decay.groupOverrides.map((ov) => (
                  <span key={ov.groupKey} className="obs-override-pill">
                    <strong>{ov.groupName || ov.groupKey}</strong>
                    <span className="obs-meta-text">
                      {ov.pinned ? '永久置顶（永不衰减）' : `半衰期 ${ov.halfLifeDays} 天`}
                    </span>
                    <button
                      type="button"
                      className="obs-clear-btn"
                      aria-label={`移除分组例外 ${ov.groupName || ov.groupKey}`}
                      onClick={() => removeGroupOverride(ov.groupKey)}
                    >
                      <Trash2 size={13} />
                    </button>
                  </span>
                ))}
              </div>
            )}

            <div className="obs-override-form">
              {groupOptions.length > 0 ? (
                <select
                  aria-label="选择要设例外的记忆分组"
                  className="input"
                  value={newGroupKey}
                  onChange={(e) => setNewGroupKey(e.target.value)}
                >
                  <option value="">选择记忆分组…</option>
                  {groupOptions.map((g) => (
                    <option key={g.key} value={g.key}>
                      {g.name}（{g.count} 条）
                    </option>
                  ))}
                </select>
              ) : (
                <input
                  type="text"
                  className="input"
                  placeholder="输入分组名（如 entity:xxx）"
                  aria-label="输入分组键名"
                  value={newGroupKey}
                  onChange={(e) => setNewGroupKey(e.target.value)}
                />
              )}
              <label className="obs-check-inline">
                <input
                  type="checkbox"
                  checked={newGroupPinned}
                  onChange={(e) => setNewGroupPinned(e.target.checked)}
                />
                <span>永久置顶</span>
              </label>
              {!newGroupPinned && (
                <input
                  type="number"
                  className="input obs-num-input"
                  min={1}
                  max={3650}
                  aria-label="分组例外半衰期天数"
                  value={newGroupDays}
                  onChange={(e) => setNewGroupDays(Number(e.target.value) || 180)}
                />
              )}
              <Button size="sm" icon={<Plus size={14} />} onClick={addGroupOverride} disabled={!newGroupKey.trim()}>
                添加例外
              </Button>
            </div>
          </div>
        </div>
      </Sheet>

      {/* SECTION 2: 3 Fill-in-the-Blank Chinese Sentences for Memory Trust */}
      <Sheet title={<h3>2. 记忆置信度水闸</h3>} pad>
        <div className="stack">
          <div className="stack-sm">
            <div className="obs-trust-bar" aria-label="当前记忆库置信度分布">
              <span
                style={{ width: `${Math.max(trustCounts.stated > 0 ? 4 : 0, (trustCounts.stated / trustTotal) * 100)}%`, background: '#10b981' }}
                title={`铁板钉钉：${trustCounts.stated} 条`}
              />
              <span
                style={{ width: `${Math.max(trustCounts.tentative > 0 ? 4 : 0, (trustCounts.tentative / trustTotal) * 100)}%`, background: '#3b82f6' }}
                title={`随口一提：${trustCounts.tentative} 条`}
              />
              <span
                style={{ width: `${Math.max(trustCounts.reported > 0 ? 4 : 0, (trustCounts.reported / trustTotal) * 100)}%`, background: '#f59e0b' }}
                title={`别人转述：${trustCounts.reported} 条`}
              />
              <span
                style={{ width: `${Math.max(trustCounts.inferred > 0 ? 4 : 0, (trustCounts.inferred / trustTotal) * 100)}%`, background: '#8b5cf6' }}
                title={`AI 推测：${trustCounts.inferred} 条`}
              />
            </div>
            <div className="obs-curve-legend">
              <span className="obs-leg-item">
                <i style={{ background: '#10b981' }} /> 铁板钉钉 {trustCounts.stated}
              </span>
              <span className="obs-leg-item">
                <i style={{ background: '#3b82f6' }} /> 随口一提 {trustCounts.tentative}
              </span>
              <span className="obs-leg-item">
                <i style={{ background: '#f59e0b' }} /> 别人转述 {trustCounts.reported}
              </span>
              <span className="obs-leg-item">
                <i style={{ background: '#8b5cf6' }} /> AI 推测 {trustCounts.inferred}
              </span>
            </div>
          </div>

          <div className="obs-sentences-list">
            <div className="obs-sentence-row">
              <div className="obs-sentence-line">
                <span>日常聊天时，只采信</span>
                <select
                  aria-label="日常聊天采信门槛"
                  className="input obs-inline-select"
                  value={draft.trust.chatMode}
                  onChange={(e) =>
                    setDraft((cur) => ({
                      ...cur,
                      trust: { ...cur.trust, chatMode: e.target.value as ChatTrustMode },
                    }))
                  }
                >
                  <option value="strict">你亲口说或确认过的（屏蔽推测）</option>
                  <option value="balanced">亲口为主，可参考转述（推荐）</option>
                  <option value="open">全部记忆，允许 AI 推测联想</option>
                </select>
                <span>的记忆。</span>
              </div>
              <p className="obs-meta-text obs-sentence-note">{CHAT_MODE_NOTE[draft.trust.chatMode]}</p>
            </div>

            <div className="obs-sentence-row">
              <div className="obs-sentence-line">
                <span>后台自动办事时，只采信</span>
                <select
                  aria-label="后台自动办事门槛"
                  className="input obs-inline-select"
                  value={draft.trust.autoActionMode}
                  onChange={(e) =>
                    setDraft((cur) => ({
                      ...cur,
                      trust: { ...cur.trust, autoActionMode: e.target.value as AutoActionTrustMode },
                    }))
                  }
                >
                  <option value="strict">只有铁板钉钉才自动动手（推荐）</option>
                  <option value="balanced">铁板钉钉与长期稳定习惯</option>
                </select>
                <span>。</span>
              </div>
              <p className="obs-meta-text obs-sentence-note">{AUTO_ACTION_NOTE[draft.trust.autoActionMode]}</p>
            </div>

            <div className="obs-sentence-row">
              <div className="obs-sentence-line">
                <span>后台去噪清理力度设为</span>
                <select
                  aria-label="后台去噪清理力度"
                  className="input obs-inline-select"
                  value={draft.trust.noiseCleanupLevel}
                  onChange={(e) =>
                    setDraft((cur) => ({
                      ...cur,
                      trust: { ...cur.trust, noiseCleanupLevel: e.target.value as NoiseCleanupLevel },
                    }))
                  }
                >
                  <option value="conservative">保守 · 尽量保留原样</option>
                  <option value="standard">标准 · 定期收拾过期杂讯（推荐）</option>
                  <option value="aggressive">积极 · 精简长期不活跃条目</option>
                </select>
                <span>。</span>
              </div>
              <p className="obs-meta-text obs-sentence-note">{CLEANUP_NOTE[draft.trust.noiseCleanupLevel]}</p>
            </div>
          </div>
        </div>
      </Sheet>

      {/* SECTION 3: Privacy Firewall (Short Redline List + Searchable Picker) & Unified 3-Tier Model Trust List */}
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

      {/* Bottom Default-Collapsed Geek Fold (0% info lost!) */}
      <Sheet>
        <Fold
          title="高级：单模型细粒度覆写 & 单条记忆权重微调"
          summary="按需展开"
        >
          <div className="stack" style={{ paddingTop: 12 }}>
            <div className="stack-sm">
              <span className="obs-slider-lbl">单模型记忆类型与推测开关覆写</span>
              {state.agents.length === 0 ? (
                <Empty>还没有配置模型。</Empty>
              ) : (
                <div className="list">
                  {state.agents.map((agent) => (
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
    </div>
  )
}
