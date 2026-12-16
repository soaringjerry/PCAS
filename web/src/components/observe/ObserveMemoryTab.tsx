import { useMemo, useState } from 'react'
import { Link } from 'react-router'
import { ArrowUpRight, RotateCcw, Save } from 'lucide-react'
import {
  defaultMemoryPolicy,
  policyEqual,
  simulateHeat,
  type AutoActionTrustMode,
  type ChatTrustMode,
  type MemoryPolicy,
  type NoiseCleanupLevel,
} from '../../domain/memoryPolicy'
import { formatTimestamp } from '../../domain/time'
import { useStore } from '../../store/context'
import { useMemoryPolicy } from '../../store/observe'
import { useToast } from '../../store/toast'
import { Button, Sheet, Spinner } from '../ui'
import { MemoryDecaySection } from './MemoryDecaySection'
import { MemoryPrivacySection, MemoryAccessSettings } from './MemoryPrivacySection'

function formatSignedDelta(cur: number, base: number): string {
  const diff = cur - base
  return diff > 0 ? `+${diff}` : `${diff}`
}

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

      <MemoryDecaySection
        draft={draft}
        setDraft={setDraft}
        dirty={dirty}
        baseHeat={baseHeat}
        liveHeat={liveHeat}
        groupOptions={groupOptions}
      />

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

      <MemoryPrivacySection
        draft={draft}
        setDraft={setDraft}
        snapshot={snapshot}
        groupOptions={groupOptions}
      />

      <MemoryAccessSettings agents={state.agents} totalMemories={totalMemories} />
    </div>
  )
}
