export interface GroupDecayOverride {
  groupKey: string
  groupName?: string
  halfLifeDays: number
  pinned?: boolean
}

export interface DecayPolicy {
  semanticHalfLifeDays: number
  episodicHalfLifeDays: number
  referenceHalfLifeDays: number
  reinforcementCap: number
  reinforcementStep: number
  groupOverrides: GroupDecayOverride[]
}

export type ChatTrustMode = 'strict' | 'balanced' | 'open'
export type AutoActionTrustMode = 'strict' | 'balanced'
export type NoiseCleanupLevel = 'conservative' | 'standard' | 'aggressive'
export type ModelTrustTier = 'local' | 'trusted_cloud' | 'restricted'

export interface TrustPolicy {
  chatMode: ChatTrustMode
  autoActionMode: AutoActionTrustMode
  noiseCleanupLevel: NoiseCleanupLevel
}

export interface SensitivityPolicy {
  sensitiveGroups: string[]
  sensitiveConnectors: string[]
  allowTrustedCloudSensitive: boolean
  blockSensitiveWebSearch: boolean
  modelTrustTiers: Record<string, ModelTrustTier>
  /** Lowest 0–1 sensitivity score that lands a memory in each drawer; absent on older servers. */
  drawerThresholds?: DrawerThresholds
}

/** The four privacy drawers, from least to most sensitive. */
export type PrivacyDrawer = 'public' | 'work' | 'private' | 'vault'
export const PRIVACY_DRAWERS: PrivacyDrawer[] = ['public', 'work', 'private', 'vault']
export const PRIVACY_DRAWER_LABEL: Record<PrivacyDrawer, string> = { public: '公开', work: '工作', private: '私人', vault: '保险箱' }
export const PRIVACY_DRAWER_NOTE: Record<PrivacyDrawer, string> = {
  public: '可以出现在任何回答和外发内容里',
  work: '工作相关，仍受模型和单条记忆权限限制',
  private: '个人生活细节，默认不外发',
  vault: '严禁发往公网云端 API 或外发邮件，仅限本地/内网模型',
}

export interface DrawerThresholds {
  work: number
  private: number
  vault: number
  workMin?: number
  privateMin?: number
  vaultMin?: number
}

export type DrawerCounts = Record<PrivacyDrawer, number>

/** Display fallback only, used when the server does not report its thresholds. */
export const DEFAULT_DRAWER_THRESHOLDS: DrawerThresholds = { work: 0.2, private: 0.55, vault: 0.85 }

export function drawerThresholds(policy: MemoryPolicy | null | undefined): DrawerThresholds {
  const t = policy?.sensitivity.drawerThresholds
  if (!t) return DEFAULT_DRAWER_THRESHOLDS
  const clamp = (v: unknown, d: number) => (typeof v === 'number' && Number.isFinite(v) ? Math.min(1, Math.max(0, v)) : d)
  return {
    work: clamp(t.workMin ?? t.work, DEFAULT_DRAWER_THRESHOLDS.work),
    private: clamp(t.privateMin ?? t.private, DEFAULT_DRAWER_THRESHOLDS.private),
    vault: clamp(t.vaultMin ?? t.vault, DEFAULT_DRAWER_THRESHOLDS.vault),
  }
}

export function drawerCounts(snapshot: MemoryPolicySnapshot | null | undefined): DrawerCounts | null {
  const c = snapshot?.drawerCounts
  if (!c) return null
  const n = (v: unknown) => (typeof v === 'number' && Number.isFinite(v) && v >= 0 ? v : 0)
  return { public: n(c.public), work: n(c.work), private: n(c.private), vault: n(c.vault) }
}

/** Which drawer a 0–1 score falls into under the given thresholds. */
export function drawerForScore(score: number, t: DrawerThresholds = DEFAULT_DRAWER_THRESHOLDS): PrivacyDrawer {
  if (score >= t.vault) return 'vault'
  if (score >= t.private) return 'private'
  if (score >= t.work) return 'work'
  return 'public'
}

export interface MemoryPolicy {
  decay: DecayPolicy
  trust: TrustPolicy
  sensitivity: SensitivityPolicy
  updatedAt?: string | null
}

export interface MemoryPolicyUpdateInput {
  decay: DecayPolicy
  trust: TrustPolicy
  sensitivity: SensitivityPolicy
  syncAgents?: boolean
}

export interface HeatSample {
  layer: 'semantic' | 'episodic' | 'reference' | string
  ageDays: number
  stability: number
  pinned?: boolean
  customHalfLifeDays?: number
  groupKeys?: string[]
}

export interface HeatBucket {
  total: number
  hot: number
  fading: number
  dormant: number
  pinned: number
}

export interface TrustCounts {
  stated: number
  tentative: number
  reported: number
  inferred: number
}

export interface LayerCounts {
  semantic: number
  episodic: number
  reference: number
}

export interface GroupOption {
  key: string
  kind: string
  name: string
  count: number
}

export interface ConnectorOption {
  connector: string
  count: number
}

export interface MemoryPolicySnapshot {
  policy: MemoryPolicy
  heat: HeatBucket
  layers: LayerCounts
  trust: TrustCounts
  samples: HeatSample[]
  sampleScale: number
  groups: GroupOption[]
  connectors: ConnectorOption[]
  excludedThings: number
  excludedMemories: number
  /** Memories per privacy drawer; absent on older servers. */
  drawerCounts?: DrawerCounts
}

export function defaultMemoryPolicy(): MemoryPolicy {
  return {
    decay: {
      semanticHalfLifeDays: 180,
      episodicHalfLifeDays: 30,
      referenceHalfLifeDays: 7,
      reinforcementCap: 8,
      reinforcementStep: 1.1,
      groupOverrides: [],
    },
    trust: {
      chatMode: 'balanced',
      autoActionMode: 'strict',
      noiseCleanupLevel: 'standard',
    },
    sensitivity: {
      sensitiveGroups: [],
      sensitiveConnectors: [],
      allowTrustedCloudSensitive: false,
      blockSensitiveWebSearch: true,
      modelTrustTiers: {},
    },
    updatedAt: null,
  }
}

export interface DecayPreset {
  id: string
  label: string
  note: string
  semanticHalfLifeDays: number
  episodicHalfLifeDays: number
  referenceHalfLifeDays: number
  reinforcementCap: number
}

export const DECAY_PRESETS: DecayPreset[] = [
  {
    id: 'balanced',
    label: '均衡日常（推荐）',
    note: '保留重要事实，让日常细节和外部资料逐渐淡出',
    semanticHalfLifeDays: 180,
    episodicHalfLifeDays: 30,
    referenceHalfLifeDays: 7,
    reinforcementCap: 8,
  },
  {
    id: 'long_term',
    label: '强记长期事',
    note: '让长期项目和过去的经历更容易被想起',
    semanticHalfLifeDays: 365,
    episodicHalfLifeDays: 90,
    referenceHalfLifeDays: 21,
    reinforcementCap: 12,
  },
  {
    id: 'lean_tokens',
    label: '精简省上下文',
    note: '快速淡出旧杂讯，只让近期活跃和核心长期事实浮在最前',
    semanticHalfLifeDays: 90,
    episodicHalfLifeDays: 14,
    referenceHalfLifeDays: 3,
    reinforcementCap: 5,
  },
]

export function exposureAt(ageDays: number, halfLifeDays: number, stability = 1, pinned = false): number {
  if (pinned) return 1
  if (ageDays <= 0) return 1
  const h = halfLifeDays > 0 ? halfLifeDays : 30
  const s = stability > 0 ? stability : 1
  return Math.pow(2, -ageDays / (h * s))
}

function effectiveHalfLife(
  policy: MemoryPolicy,
  sample: HeatSample,
): { days: number; pinned: boolean } {
  if (sample.pinned) {
    return { days: policy.decay.semanticHalfLifeDays, pinned: true }
  }
  if (sample.customHalfLifeDays && sample.customHalfLifeDays > 0) {
    return { days: sample.customHalfLifeDays, pinned: false }
  }
  const groupKeys = sample.groupKeys ?? []
  if (policy.decay.groupOverrides.length > 0 && groupKeys.length > 0) {
    let bestDays = 0
    for (const ov of policy.decay.groupOverrides) {
      if (groupKeys.includes(ov.groupKey)) {
        if (ov.pinned) return { days: policy.decay.semanticHalfLifeDays, pinned: true }
        if (ov.halfLifeDays > bestDays) bestDays = ov.halfLifeDays
      }
    }
    if (bestDays > 0) return { days: bestDays, pinned: false }
  }
  if (sample.layer === 'episodic') return { days: policy.decay.episodicHalfLifeDays, pinned: false }
  if (sample.layer === 'reference') return { days: policy.decay.referenceHalfLifeDays, pinned: false }
  return { days: policy.decay.semanticHalfLifeDays, pinned: false }
}

/** Real-time client simulation of memory bank temperature distribution when dragging sliders. */
export function simulateHeat(
  policy: MemoryPolicy,
  samples: HeatSample[],
  sampleScale = 1,
  fallbackHeat?: HeatBucket,
): HeatBucket {
  if (samples.length === 0) {
    return fallbackHeat ?? { total: 0, hot: 0, fading: 0, dormant: 0, pinned: 0 }
  }
  let hot = 0
  let fading = 0
  let dormant = 0
  let pinned = 0
  const cap = policy.decay.reinforcementCap > 0 ? policy.decay.reinforcementCap : 8
  for (const s of samples) {
    const eff = effectiveHalfLife(policy, s)
    if (eff.pinned) {
      pinned++
      continue
    }
    const stab = Math.min(s.stability > 0 ? s.stability : 1, cap)
    const exp = exposureAt(s.ageDays, eff.days, stab, false)
    if (exp >= 0.6) hot++
    else if (exp >= 0.2) fading++
    else dormant++
  }
  const scale = sampleScale > 0 ? sampleScale : 1
  const outHot = Math.round(hot * scale)
  const outFading = Math.round(fading * scale)
  const outDormant = Math.round(dormant * scale)
  const outPinned = Math.round(pinned * scale)
  return {
    total: outHot + outFading + outDormant + outPinned,
    hot: outHot,
    fading: outFading,
    dormant: outDormant,
    pinned: outPinned,
  }
}

export function resolveModelTrustTier(
  policy: MemoryPolicy,
  agentId: string,
  channel: string,
): ModelTrustTier {
  const custom = policy.sensitivity.modelTrustTiers[agentId]
  if (custom === 'local' || custom === 'trusted_cloud' || custom === 'restricted') return custom
  if (channel === 'local') return 'local'
  if (channel === 'manual' || channel === 'external') return 'restricted'
  return 'trusted_cloud'
}

export function policyEqual(a: MemoryPolicy, b: MemoryPolicy): boolean {
  return (
    JSON.stringify({ decay: a.decay, trust: a.trust, sensitivity: a.sensitivity }) ===
    JSON.stringify({ decay: b.decay, trust: b.trust, sensitivity: b.sensitivity })
  )
}
