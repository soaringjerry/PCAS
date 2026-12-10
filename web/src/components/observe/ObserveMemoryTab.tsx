import { useEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router'
import {
  ArrowUpRight,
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
import { RingGauge } from './ObserveCharts'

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
          <div className="row" style={{ gap: 6 }}>
            <span className="item-title">{agent.name}</span>
            <Tag tone={agent.enabled ? 'success' : 'neutral'}>{agent.enabled ? '已启用' : '已停用'}</Tag>
            <SaveMark state={mark} />
          </div>
          <span className="tiny muted">按当前范围最多可用 {seen} 条记忆</span>
        </div>
        {totalMemories > 0 && (
          <div className="obs-agent-cov" aria-label={`${agent.name} 记忆覆盖率 ${coveragePct}%`}>
            <div className="obs-prop-track" aria-hidden="true">
              <div
                className="obs-prop-fill"
                style={{ width: `${coveragePct}%`, background: agent.enabled ? 'var(--chart-1)' : 'var(--label-3)' }}
              />
            </div>
            <span className="obs-share-pill">{coveragePct}%</span>
          </div>
        )}
        <div className="row" style={{ gap: 6 }} role="group" aria-label={`${agent.name} 可读取的记忆类型`}>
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
          <span className="small muted">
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

const CURVE_W = 520
const CURVE_H = 220
const CURVE_PAD_L = 42
const CURVE_PAD_R = 16
const CURVE_PAD_T = 16
const CURVE_PAD_B = 30
const CURVE_PLOT_W = CURVE_W - CURVE_PAD_L - CURVE_PAD_R
const CURVE_PLOT_H = CURVE_H - CURVE_PAD_T - CURVE_PAD_B
const CURVE_MAX_DAYS = 365

function curveX(day: number): number {
  return CURVE_PAD_L + (day / CURVE_MAX_DAYS) * CURVE_PLOT_W
}

function curveY(exp: number): number {
  return CURVE_PAD_T + (1 - exp) * CURVE_PLOT_H
}

function buildDecayCurvePath(halfLife: number, stability = 1): string {
  const pts: string[] = []
  for (let i = 0; i <= 60; i++) {
    const d = (i / 60) * CURVE_MAX_DAYS
    const val = exposureAt(d, halfLife, stability, false)
    pts.push(`${i === 0 ? 'M' : 'L'}${curveX(d).toFixed(1)},${curveY(val).toFixed(1)}`)
  }
  return pts.join(' ')
}

/** Interactive SVG Ebbinghaus forgetting curve across 0..365 days for the 3 memory layers + pinned baseline. */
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
  const W = CURVE_W
  const H = CURVE_H
  const padL = CURVE_PAD_L
  const padT = CURVE_PAD_T
  const plotW = CURVE_PLOT_W
  const plotH = CURVE_PLOT_H
  const maxDays = CURVE_MAX_DAYS
  const xOf = curveX
  const yOf = curveY

  const semPath = useMemo(() => buildDecayCurvePath(semanticDays, 1), [semanticDays])
  const semReinforcedPath = useMemo(
    () => buildDecayCurvePath(semanticDays, Math.min(3, Math.max(1.5, reinforcementCap * 0.4))),
    [reinforcementCap, semanticDays],
  )
  const epiPath = useMemo(() => buildDecayCurvePath(episodicDays, 1), [episodicDays])
  const refPath = useMemo(() => buildDecayCurvePath(referenceDays, 1), [referenceDays])

  const inspectDay = hoverDay ?? 30
  const semPct = Math.round(exposureAt(inspectDay, semanticDays, 1, false) * 100)
  const epiPct = Math.round(exposureAt(inspectDay, episodicDays, 1, false) * 100)
  const refPct = Math.round(exposureAt(inspectDay, referenceDays, 1, false) * 100)

  const handleMove = (e: React.MouseEvent<SVGSVGElement>) => {
    const rect = e.currentTarget.getBoundingClientRect()
    const relX = ((e.clientX - rect.left) / rect.width) * W
    const clamped = Math.max(padL, Math.min(padL + plotW, relX))
    const d = Math.round(((clamped - padL) / plotW) * maxDays)
    setHoverDay(d)
  }

  const xTicks = [0, 30, 90, 180, 365]

  return (
    <div className="obs-curve-box">
      <div className="obs-curve-head">
        <span className="small" style={{ fontWeight: 600 }}>
          三层记忆遗忘曲线（0–365 天）
        </span>
        <span className="tiny muted obs-mono">
          第 {inspectDay} 天留存：长期 {semPct}% · 经历 {epiPct}% · 参考 {refPct}%
        </span>
      </div>

      <svg
        viewBox={`0 0 ${W} ${H}`}
        className="obs-curve-svg"
        role="img"
        aria-label={`三层记忆遗忘曲线图：长期事实半衰期 ${semanticDays} 天，日常经历 ${episodicDays} 天，外部参考 ${referenceDays} 天`}
        onMouseMove={handleMove}
        onMouseLeave={() => setHoverDay(null)}
      >
        {/* Background heat bands: Hot (>60%), Fading (20-60%), Dormant (<20%) */}
        <rect x={padL} y={yOf(1)} width={plotW} height={yOf(0.6) - yOf(1)} className="obs-band-hot" />
        <rect x={padL} y={yOf(0.6)} width={plotW} height={yOf(0.2) - yOf(0.6)} className="obs-band-fading" />
        <rect x={padL} y={yOf(0.2)} width={plotW} height={yOf(0) - yOf(0.2)} className="obs-band-dormant" />

        {/* Horizontal grid lines */}
        {[1, 0.6, 0.2, 0].map((v) => (
          <g key={v}>
            <line
              x1={padL}
              x2={padL + plotW}
              y1={yOf(v)}
              y2={yOf(v)}
              stroke="var(--sep)"
              strokeDasharray={v === 0.6 || v === 0.2 ? '3 3' : undefined}
            />
            <text x={padL - 6} y={yOf(v) + 4} textAnchor="end" className="obs-curve-tick">
              {Math.round(v * 100)}%
            </text>
          </g>
        ))}

        {/* X axis ticks */}
        {xTicks.map((d) => (
          <g key={d}>
            <line x1={xOf(d)} x2={xOf(d)} y1={padT} y2={padT + plotH} stroke="var(--sep)" strokeOpacity={0.45} />
            <text x={xOf(d)} y={H - 8} textAnchor="middle" className="obs-curve-tick">
              {d === 0 ? '今天' : `${d}天`}
            </text>
          </g>
        ))}

        {/* Band labels */}
        <text x={padL + plotW - 6} y={yOf(0.84)} textAnchor="end" className="obs-band-lbl">
          热门活跃 (&gt;60%)
        </text>
        <text x={padL + plotW - 6} y={yOf(0.42)} textAnchor="end" className="obs-band-lbl">
          逐渐变淡 (20–60%)
        </text>
        <text x={padL + plotW - 6} y={yOf(0.08)} textAnchor="end" className="obs-band-lbl">
          沉睡抽屉 (&lt;20%)
        </text>

        {/* Pinned 100% baseline */}
        <line
          x1={padL}
          x2={padL + plotW}
          y1={yOf(1)}
          y2={yOf(1)}
          stroke="#10b981"
          strokeWidth={1.7}
          strokeDasharray="6 4"
        />

        {/* Semantic reinforced upper guide */}
        <path d={semReinforcedPath} fill="none" stroke="#f59e0b" strokeWidth={1.4} strokeDasharray="4 4" strokeOpacity={0.6} />

        {/* Three main layer curves */}
        <path d={semPath} fill="none" stroke="#f59e0b" strokeWidth={2.6} strokeLinecap="round" />
        <path d={epiPath} fill="none" stroke="#3b82f6" strokeWidth={2.5} strokeLinecap="round" />
        <path d={refPath} fill="none" stroke="#64748b" strokeWidth={2.2} strokeLinecap="round" />

        {/* Interactive day scrubber */}
        <line
          x1={xOf(inspectDay)}
          x2={xOf(inspectDay)}
          y1={padT}
          y2={padT + plotH}
          stroke="var(--label-3)"
          strokeDasharray="2 2"
        />
        <circle cx={xOf(inspectDay)} cy={yOf(semPct / 100)} r={4} fill="#f59e0b" stroke="var(--elevated)" strokeWidth={1.5} />
        <circle cx={xOf(inspectDay)} cy={yOf(epiPct / 100)} r={4} fill="#3b82f6" stroke="var(--elevated)" strokeWidth={1.5} />
        <circle cx={xOf(inspectDay)} cy={yOf(refPct / 100)} r={3.5} fill="#64748b" stroke="var(--elevated)" strokeWidth={1.5} />
      </svg>

      <div className="obs-curve-legend">
        <span className="obs-leg-item">
          <i style={{ background: '#10b981' }} /> 永久置顶（永不衰减）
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
  { key: 'trusted_cloud', label: '云端主力', short: '云端主力', note: '按左侧「允许云端读取敏感」总开关控制' },
  { key: 'restricted', label: '受限外部', short: '受限', note: '永不发送任何敏感分组与敏感通道原文' },
]

/** Memory Rules Lab ("记忆规则"):
 *  Rule-level Decay Curve Lab + Trust Gate + Sensitivity Firewall & Model Trust Circles,
 *  with legacy per-agent and single-memory tweaks tucked calmly in a collapsed geek fold. */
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
  }, [polState.data?.policy])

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
  const [customSensitiveGroup, setCustomSensitiveGroup] = useState('')
  const [groupQuery, setGroupQuery] = useState('')
  const [showAllSensitiveGroups, setShowAllSensitiveGroups] = useState(false)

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
    typeof polState.data?.heat?.total === 'number'
      ? polState.data.heat.total
      : (state.memoryTotal ?? state.memories.length)
  const excludedThings =
    polState.data?.excludedThings ??
    Object.keys(state.excludedMemories).filter((id) => (state.excludedMemories[id]?.length ?? 0) > 0).length
  const excludedMemories =
    polState.data?.excludedMemories ??
    Object.values(state.excludedMemories).reduce((sum, list) => sum + (list?.length ?? 0), 0)

  const trustCounts = {
    stated: polState.data?.trust?.stated ?? 0,
    tentative: polState.data?.trust?.tentative ?? 0,
    reported: polState.data?.trust?.reported ?? 0,
    inferred: polState.data?.trust?.inferred ?? 0,
  }
  const trustTotal = Math.max(
    trustCounts.stated + trustCounts.tentative + trustCounts.reported + trustCounts.inferred,
    1,
  )
  const layerCounts = {
    semantic: polState.data?.layers?.semantic ?? 0,
    episodic: polState.data?.layers?.episodic ?? 0,
    reference: polState.data?.layers?.reference ?? 0,
  }

  const groupOptions = useMemo(() => (Array.isArray(snapshot?.groups) ? snapshot.groups : []), [snapshot])
  const visibleSensitiveGroups = useMemo(() => {
    const q = groupQuery.trim().toLowerCase()
    const filtered = q
      ? groupOptions.filter((g) => g.name.toLowerCase().includes(q) || g.key.toLowerCase().includes(q))
      : groupOptions
    if (q || showAllSensitiveGroups || filtered.length <= 12) return filtered
    const selectedSet = new Set(draft.sensitivity.sensitiveGroups)
    const selected = filtered.filter((g) => selectedSet.has(g.key))
    const rest = filtered.filter((g) => !selectedSet.has(g.key))
    return [...selected, ...rest].slice(0, Math.max(12, selected.length))
  }, [draft.sensitivity.sensitiveGroups, groupOptions, groupQuery, showAllSensitiveGroups])
  const connectorOptions = useMemo(() => {
    const map = new Map<string, number>()
    for (const c of polState.data?.connectors ?? []) map.set(c.connector, c.count)
    for (const c of DEFAULT_CONNECTOR_CHOICES) {
      if (!map.has(c)) map.set(c, 0)
    }
    return [...map.entries()].map(([connector, count]) => ({ connector, count }))
  }, [polState.data?.connectors])

  const toggleSensitiveGroup = (key: string) => {
    setDraft((cur) => {
      const exists = cur.sensitivity.sensitiveGroups.includes(key)
      return {
        ...cur,
        sensitivity: {
          ...cur.sensitivity,
          sensitiveGroups: exists
            ? cur.sensitivity.sensitiveGroups.filter((k) => k !== key)
            : [...cur.sensitivity.sensitiveGroups, key],
        },
      }
    })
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
        groupOverrides: [
          ...cur.decay.groupOverrides.filter((g) => g.groupKey !== chosen),
          entry,
        ],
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
      toast.show('全局记忆规则已保存，并立即对后续召回与隐私防火墙生效')
    }
  }

  const sensitiveRuleCount =
    draft.sensitivity.sensitiveGroups.length + draft.sensitivity.sensitiveConnectors.length

  return (
    <div className="stack">
      {/* Top 4 KPI Tiles */}
      <div className="obs-overview" role="group" aria-label="记忆与规则概览">
        <div className="obs-tile">
          <span className="k">当前记忆总量</span>
          <span className="v">{totalMemories} 条</span>
          <span className="d">
            长期事实 {layerCounts.semantic} · 经历 {layerCounts.episodic} · 参考 {layerCounts.reference}
          </span>
        </div>
        <div className="obs-tile">
          <span className="k">当前活跃度分布</span>
          <span className="v">热门 {liveHeat.hot}</span>
          <span className="d">
            变淡 {liveHeat.fading} · 沉睡 {liveHeat.dormant} · 置顶 {liveHeat.pinned}
          </span>
        </div>
        <div className={`obs-tile${state.organize ? ' obs-tile-ring' : ''}`}>
          <div className="obs-tile-ring-body">
            <span className="k">整理进度</span>
            <span className="v">{state.organize ? `${state.organize.done}/${state.organize.total}` : '—'}</span>
            <span className="d">{state.organize ? `规则 v${state.organize.version}` : '暂无统计'}</span>
          </div>
          {state.organize && state.organize.total > 0 && (
            <RingGauge value={state.organize.done} max={state.organize.total} size={40} label="整理进度" />
          )}
        </div>
        <div className={`obs-tile${pending > 0 ? ' warn' : ''}`}>
          <span className="k">待确认与隐私红线</span>
          <span className="v">
            {pending > 0 ? `${pending} 条待确认` : `${sensitiveRuleCount} 项红线`}
          </span>
          <span className="d">
            隐私屏蔽 {draft.sensitivity.sensitiveGroups.length} 组 · {draft.sensitivity.sensitiveConnectors.length} 通道
          </span>
        </div>
      </div>

      {polState.phase === 'loading' && !polState.data && (
        <div className="row small muted">
          <Spinner /> 正在加载记忆规则与库内活跃度样本…
        </div>
      )}

      {/* Save Sticky Action Bar when edited */}
      <div className={`obs-policy-bar${dirty ? ' dirty' : ''}`} role="region" aria-label="全局记忆规则保存栏">
        <div className="grow stack-sm" style={{ gap: 2 }}>
          <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
            <strong>{dirty ? '你有未保存的全局规则调整' : '全局记忆规则已生效'}</strong>
            {draft.updatedAt && !dirty && (
              <span className="tiny muted">上次更新：{formatTimestamp(draft.updatedAt, tz)}</span>
            )}
            {polState.saveError && <span className="small warn-text">{polState.saveError}</span>}
          </div>
          <label className="obs-check-inline tiny muted">
            <input
              type="checkbox"
              checked={syncAgents}
              onChange={(e) => setSyncAgents(e.target.checked)}
            />
            保存时同步更新主力模型的「是否参考 AI 推测」开关（不用再去每个模型单独点）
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

      {/* CARD 1: Interactive Ebbinghaus Forgetting Curve Lab */}
      <Sheet
        title={<h3>1. 记忆遗忘曲线实验室（按三层规则全局生效）</h3>}
        aside={<span className="tiny muted">不用改几千条单条记忆，调好三层节奏即可</span>}
        pad
      >
        <div className="stack">
          {/* Quick Presets */}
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
            {/* Left: Interactive SVG Curve */}
            <DecayCurveChart
              semanticDays={draft.decay.semanticHalfLifeDays}
              episodicDays={draft.decay.episodicHalfLifeDays}
              referenceDays={draft.decay.referenceHalfLifeDays}
              reinforcementCap={draft.decay.reinforcementCap}
            />

            {/* Right: 4 Sliders + Live Bank Heat Simulation */}
            <div className="stack">
              <div className="obs-slider-list">
                <label className="obs-slider-row">
                  <div className="spread">
                    <span className="small" style={{ fontWeight: 600 }}>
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
                  <span className="tiny muted">身份、个人偏好、长期习惯与规则</span>
                </label>

                <label className="obs-slider-row">
                  <div className="spread">
                    <span className="small" style={{ fontWeight: 600 }}>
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
                  <span className="tiny muted">近期行程、会议纪要、日常聊过的事情</span>
                </label>

                <label className="obs-slider-row">
                  <div className="spread">
                    <span className="small" style={{ fontWeight: 600 }}>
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
                  <span className="tiny muted">导入的邮件通知、临时单据、外部摘录</span>
                </label>

                <label className="obs-slider-row">
                  <div className="spread">
                    <span className="small" style={{ fontWeight: 600 }}>
                      常用强化倍数上限
                    </span>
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
                  <span className="tiny muted">每次被回答命中都会延长半衰期，最高延长至 {draft.decay.reinforcementCap} 倍</span>
                </label>
              </div>

              {/* Real-Time Bank Impact Simulator */}
              <div className="obs-heat-panel" aria-label="实时记忆库活跃度影响预览">
                <div className="spread" style={{ marginBottom: 8 }}>
                  <span className="small" style={{ fontWeight: 600 }}>
                    拖动滑块实时预览：对当前 {liveHeat.total} 条记忆的影响
                  </span>
                  {dirty && <Tag tone="accent">模拟预览</Tag>}
                </div>
                <div className="obs-heat-grid">
                  <div className="obs-heat-cell hot">
                    <div className="row" style={{ gap: 4 }}>
                      <Flame size={13} /> 热门活跃
                    </div>
                    <div className="obs-heat-val">
                      {liveHeat.hot} {deltaBadge(liveHeat.hot, baseHeat.hot)}
                    </div>
                  </div>
                  <div className="obs-heat-cell fading">
                    <div className="row" style={{ gap: 4 }}>
                      <Sun size={13} /> 逐渐变淡
                    </div>
                    <div className="obs-heat-val">
                      {liveHeat.fading} {deltaBadge(liveHeat.fading, baseHeat.fading)}
                    </div>
                  </div>
                  <div className="obs-heat-cell dormant">
                    <div className="row" style={{ gap: 4 }}>
                      <Snowflake size={13} /> 沉睡抽屉
                    </div>
                    <div className="obs-heat-val">
                      {liveHeat.dormant} {deltaBadge(liveHeat.dormant, baseHeat.dormant)}
                    </div>
                  </div>
                  <div className="obs-heat-cell pinned">
                    <div className="row" style={{ gap: 4 }}>
                      <Pin size={13} /> 永久置顶
                    </div>
                    <div className="obs-heat-val">
                      {liveHeat.pinned} {deltaBadge(liveHeat.pinned, baseHeat.pinned)}
                    </div>
                  </div>
                </div>
              </div>
            </div>
          </div>

          {/* Group-Level Decay Overrides */}
          <div className="obs-override-box">
            <div className="spread" style={{ gap: 8, flexWrap: 'wrap', marginBottom: 8 }}>
              <span className="small" style={{ fontWeight: 600 }}>
                <Sliders size={13} style={{ verticalAlign: '-2px', marginRight: 5 }} />
                按整个记忆分组设例外（例如把「家人」永久置顶，或把核心项目设为 1 年）
              </span>
            </div>

            {draft.decay.groupOverrides.length > 0 && (
              <div className="obs-override-list">
                {draft.decay.groupOverrides.map((ov) => (
                  <span key={ov.groupKey} className="obs-override-pill">
                    <strong>{ov.groupName || ov.groupKey}</strong>
                    <span className="muted">
                      {ov.pinned ? '永久置顶（永不衰减）' : `半衰期 ${ov.halfLifeDays} 天`}
                    </span>
                    <button
                      type="button"
                      className="obs-clear-btn"
                      aria-label={`移除分组例外 ${ov.groupName || ov.groupKey}`}
                      onClick={() => removeGroupOverride(ov.groupKey)}
                    >
                      <Trash2 size={12} />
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
                  placeholder="输入分组名（如 entity:xxx 或 self:rule）"
                  aria-label="输入分组键名"
                  value={newGroupKey}
                  onChange={(e) => setNewGroupKey(e.target.value)}
                />
              )}
              <label className="obs-check-inline small">
                <input
                  type="checkbox"
                  checked={newGroupPinned}
                  onChange={(e) => setNewGroupPinned(e.target.checked)}
                />
                永久置顶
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
              <Button size="sm" icon={<Plus size={13} />} onClick={addGroupOverride} disabled={!newGroupKey.trim()}>
                添加例外
              </Button>
            </div>
          </div>
        </div>
      </Sheet>

      {/* CARD 2: Memory Trust & Confidence Gate */}
      <Sheet
        title={<h3>2. 记忆置信度水闸（什么话算作准、AI 能不能瞎猜）</h3>}
        aside={
          <Link className="obs-link-pill" to={pending > 0 ? '/library?pending=1' : '/library'}>
            {pending > 0 ? `审核 ${pending} 条待确认` : '前往知识库查看记忆'}
            <ArrowUpRight size={12} />
          </Link>
        }
        pad
      >
        <div className="stack">
          {/* Real 4-tier trust distribution bar */}
          <div className="stack-sm">
            <div className="obs-trust-bar" aria-label="当前记忆库置信度分布">
              <span
                style={{ width: `${Math.max(trustCounts.stated > 0 ? 4 : 0, (trustCounts.stated / trustTotal) * 100)}%`, background: '#10b981' }}
                title={`铁板钉钉（亲口说/已确认）：${trustCounts.stated} 条`}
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
                title={`AI 自己猜的：${trustCounts.inferred} 条`}
              />
            </div>
            <div className="obs-curve-legend">
              <span className="obs-leg-item">
                <i style={{ background: '#10b981' }} /> 铁板钉钉 {trustCounts.stated} 条
              </span>
              <span className="obs-leg-item">
                <i style={{ background: '#3b82f6' }} /> 随口一提 {trustCounts.tentative} 条
              </span>
              <span className="obs-leg-item">
                <i style={{ background: '#f59e0b' }} /> 别人转述 {trustCounts.reported} 条
              </span>
              <span className="obs-leg-item">
                <i style={{ background: '#8b5cf6' }} /> AI 自己猜的 {trustCounts.inferred} 条
              </span>
            </div>
          </div>

          <div className="obs-gate-grid">
            {/* Chat Trust Mode */}
            <div className="obs-gate-card">
              <div className="obs-gate-title">日常聊天采信门槛</div>
              <p className="tiny muted" style={{ margin: '2px 0 8px' }}>
                决定你平时问阿序问题时，能不能把未确认的 AI 推测带进 Prompt。
              </p>
              <div className="obs-choice-stack" role="radiogroup" aria-label="日常聊天采信门槛">
                {(
                  [
                    { key: 'strict', title: '保守 · 只信我亲口说/确认的', desc: '彻底屏蔽未确认的 AI 推测与转述' },
                    { key: 'balanced', title: '均衡（推荐）· 亲口为主，可参考转述', desc: '默认不带纯推测，避免把猜测当事实' },
                    { key: 'open', title: '开放 · 允许广泛联想 AI 推测', desc: '带入全部线索，回答更全但需自行核对' },
                  ] as Array<{ key: ChatTrustMode; title: string; desc: string }>
                ).map((opt) => (
                  <button
                    key={opt.key}
                    type="button"
                    role="radio"
                    aria-checked={draft.trust.chatMode === opt.key}
                    className={`obs-choice-btn${draft.trust.chatMode === opt.key ? ' active' : ''}`}
                    onClick={() =>
                      setDraft((cur) => ({ ...cur, trust: { ...cur.trust, chatMode: opt.key } }))
                    }
                  >
                    <strong>{opt.title}</strong>
                    <span>{opt.desc}</span>
                  </button>
                ))}
              </div>
            </div>

            {/* Auto-Action Trust Mode */}
            <div className="obs-gate-card">
              <div className="obs-gate-title">后台自动办事门槛</div>
              <p className="tiny muted" style={{ margin: '2px 0 8px' }}>
                决定系统自动建待办、挪日程时，需要多高把握才敢动手。
              </p>
              <div className="obs-choice-stack" role="radiogroup" aria-label="后台自动办事门槛">
                {(
                  [
                    { key: 'strict', title: '严格（推荐）· 只有铁板钉钉才自动动手', desc: '拿不准的先放「待确认」等你点头' },
                    { key: 'balanced', title: '均衡 · 允许结合长期稳定习惯', desc: '减少打扰，适合高度信任自动整理' },
                  ] as Array<{ key: AutoActionTrustMode; title: string; desc: string }>
                ).map((opt) => (
                  <button
                    key={opt.key}
                    type="button"
                    role="radio"
                    aria-checked={draft.trust.autoActionMode === opt.key}
                    className={`obs-choice-btn${draft.trust.autoActionMode === opt.key ? ' active' : ''}`}
                    onClick={() =>
                      setDraft((cur) => ({ ...cur, trust: { ...cur.trust, autoActionMode: opt.key } }))
                    }
                  >
                    <strong>{opt.title}</strong>
                    <span>{opt.desc}</span>
                  </button>
                ))}
              </div>
            </div>

            {/* Noise Cleanup Level */}
            <div className="obs-gate-card">
              <div className="obs-gate-title">后台去噪清理力度</div>
              <p className="tiny muted" style={{ margin: '2px 0 8px' }}>
                系统每天自动巡检旧日程和冗余摘录时的保守程度。
              </p>
              <div className="obs-choice-stack" role="radiogroup" aria-label="后台去噪清理力度">
                {(
                  [
                    { key: 'conservative', title: '保守 · 尽量保留原样', desc: '只处理明确过期的一次性行程' },
                    { key: 'standard', title: '标准（推荐）· 定期收拾过期杂讯', desc: '过时日程自动移出，随时可一键放回' },
                    { key: 'aggressive', title: '积极 · 精简长期不活跃条目', desc: '保持工作区与 Prompt 上下文极致清爽' },
                  ] as Array<{ key: NoiseCleanupLevel; title: string; desc: string }>
                ).map((opt) => (
                  <button
                    key={opt.key}
                    type="button"
                    role="radio"
                    aria-checked={draft.trust.noiseCleanupLevel === opt.key}
                    className={`obs-choice-btn${draft.trust.noiseCleanupLevel === opt.key ? ' active' : ''}`}
                    onClick={() =>
                      setDraft((cur) => ({ ...cur, trust: { ...cur.trust, noiseCleanupLevel: opt.key } }))
                    }
                  >
                    <strong>{opt.title}</strong>
                    <span>{opt.desc}</span>
                  </button>
                ))}
              </div>
            </div>
          </div>
        </div>
      </Sheet>

      {/* CARD 3: Sensitivity & Privacy Firewall + Model Trust Circles */}
      <Sheet
        title={<h3>3. 敏感度与隐私防火墙（哪些隐私绝不发给云端/外部）</h3>}
        aside={
          <Link className="obs-link-pill" to="/settings?tab=models">
            模型连接与路由
            <ArrowUpRight size={12} />
          </Link>
        }
        pad
      >
        <div className="obs-firewall-grid">
          {/* Left: Sensitive Rules */}
          <div className="stack">
            <div className="stack-sm">
              <div className="row" style={{ gap: 6 }}>
                <Lock size={14} />
                <strong className="small">标记为「敏感隐私」的记忆分组</strong>
              </div>
              <p className="tiny muted" style={{ margin: 0 }}>
                选中的分组在调用受限模型（及未放行的云端模型）时，会被强制挡在 Prompt 之外。
              </p>
              {groupOptions.length > 12 && (
                <label className="search obs-group-filter">
                  <Search size={13} />
                  <input
                    type="search"
                    placeholder={`筛选分组（共 ${groupOptions.length} 个）…`}
                    aria-label="筛选敏感记忆分组"
                    value={groupQuery}
                    onChange={(e) => setGroupQuery(e.target.value)}
                  />
                  {groupQuery && (
                    <button
                      type="button"
                      className="obs-clear-btn"
                      aria-label="清空分组筛选"
                      onClick={() => setGroupQuery('')}
                    >
                      <X size={12} />
                    </button>
                  )}
                </label>
              )}
              <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                {visibleSensitiveGroups.map((g) => {
                  const on = draft.sensitivity.sensitiveGroups.includes(g.key)
                  return (
                    <Chip key={g.key} on={on} onToggle={() => toggleSensitiveGroup(g.key)}>
                      {on ? '🔒 ' : ''}
                      {g.name}（{g.count}）
                    </Chip>
                  )
                })}
                {draft.sensitivity.sensitiveGroups
                  .filter((k) => !groupOptions.some((g) => g.key === k))
                  .map((k) => (
                    <Chip key={k} on onToggle={() => toggleSensitiveGroup(k)}>
                      🔒 {k} ×
                    </Chip>
                  ))}
              </div>
              {!groupQuery.trim() && groupOptions.length > 12 && (
                <div>
                  <button
                    type="button"
                    className="obs-refs-toggle"
                    onClick={() => setShowAllSensitiveGroups((v) => !v)}
                  >
                    {showAllSensitiveGroups
                      ? '收起分组列表（仅显示前 12 个）'
                      : `展开全部 ${groupOptions.length} 个分组`}
                  </button>
                </div>
              )}
              <div className="row" style={{ gap: 6 }}>
                <input
                  type="text"
                  className="input"
                  placeholder="补充敏感分组键（如 self:identity 或 entity:id）"
                  aria-label="添加敏感记忆分组"
                  value={customSensitiveGroup}
                  onChange={(e) => setCustomSensitiveGroup(e.target.value)}
                />
                <Button
                  size="sm"
                  disabled={!customSensitiveGroup.trim()}
                  onClick={() => {
                    const val = customSensitiveGroup.trim()
                    if (val && !draft.sensitivity.sensitiveGroups.includes(val)) {
                      toggleSensitiveGroup(val)
                    }
                    setCustomSensitiveGroup('')
                  }}
                >
                  加入红线
                </Button>
              </div>
            </div>

            <div className="stack-sm">
              <div className="row" style={{ gap: 6 }}>
                <Shield size={14} />
                <strong className="small">标记为「敏感隐私」的来源通道</strong>
              </div>
              <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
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
                  <div className="small" style={{ fontWeight: 600 }}>允许「云端主力模型」读取敏感记忆</div>
                  <div className="tiny muted">关闭时，敏感分组与通道仅限「本地/私有」模型读取</div>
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
              <div className="spread" style={{ gap: 12, paddingTop: 10, borderTop: '1px solid var(--sep)' }}>
                <div>
                  <div className="small" style={{ fontWeight: 600 }}>外网搜索脱敏红线</div>
                  <div className="tiny muted">禁止将敏感分组中的个人信息拼入公网搜索词</div>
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

            <div className="tiny muted">
              局部例外：当前共有 <strong>{excludedThings}</strong> 个事项单独排除了{' '}
              <strong>{excludedMemories}</strong> 条记忆（可在对应事项页随时增删）。
            </div>
          </div>

          {/* Right: Model Trust Circles */}
          <div className="stack-sm">
            <strong className="small">模型信任圈分级（一键按圈子管权限）</strong>
            <p className="tiny muted" style={{ margin: 0 }}>
              不用给每个模型挨个勾选记忆类型，直接把模型分进三个信任圈即可：
            </p>
            {state.agents.length === 0 ? (
              <Empty>还没有配置模型。前往设置连接模型后，在这里一键分配它的信任圈。</Empty>
            ) : (
              <div className="obs-tier-list">
                {state.agents.map((agent) => {
                  const tier = resolveModelTrustTier(draft, agent.id, agent.channel)
                  const canSeeSensitive =
                    tier === 'local' ||
                    (tier === 'trusted_cloud' && draft.sensitivity.allowTrustedCloudSensitive)
                  return (
                    <div key={agent.id} className="obs-tier-row">
                      <div className="grow" style={{ minWidth: 0 }}>
                        <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                          <span className="item-title">{agent.name}</span>
                          <Tag tone={agent.enabled ? 'success' : 'neutral'}>
                            {agent.enabled ? '已启用' : '已停用'}
                          </Tag>
                          <Tag tone={canSeeSensitive ? 'info' : 'warning'}>
                            {canSeeSensitive ? '可看敏感' : '屏蔽敏感'}
                          </Tag>
                        </div>
                        <div className="tiny muted" style={{ marginTop: 2 }}>
                          通道：{agent.channel} · {TRUST_TIERS.find((t) => t.key === tier)?.note}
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
            )}
          </div>
        </div>
      </Sheet>

      {/* Bottom Default-Collapsed Geek Fold: Legacy per-agent & single-memory overrides (0% info lost!) */}
      <Sheet>
        <Fold
          title="高级：按单个模型细粒度覆盖 & 单条记忆权重微调"
          summary="日常使用上方全局规则即可，极客按需展开"
        >
          <div className="stack" style={{ paddingTop: 8 }}>
            <div className="stack-sm">
              <strong className="small">单模型记忆类型与推测开关覆写</strong>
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

            <div className="stack-sm" style={{ paddingTop: 12, borderTop: '1px solid var(--sep)' }}>
              <strong className="small">单条记忆半衰期与强化上限微调</strong>
              <MemoryActivitySettings />
            </div>
          </div>
        </Fold>
      </Sheet>
    </div>
  )
}
