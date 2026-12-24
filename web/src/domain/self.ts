export interface WorldlinePreset {
  key: string
  label: string
  title: string
  accentColor: string
  avatar?: string
  personaNote: string
}

export interface SkinPack {
  id: string
  version: number
  name: string
  description: string
  builtIn: boolean
  companionName: string
  companionTitle: string
  accentColor: string
  avatar?: string
  worldview: {
    chipMetaphor: boolean
    hallWorldlineLabel: string
    hallPersonaNote: string
    defaultProjectWorldlineLabel: string
    defaultProjectPersonaNote: string
  }
  voice: { toneGuidelines: string[] | null; forbiddenCliches: string[] | null }
  worldlinePresets: WorldlinePreset[] | null
  worldlines?: Record<string, WorldlinePreset>
}

export interface SkinSelection {
  skinId: string
  worldlineSkins: Record<string, string>
}

export const selfKindLabels = {
  shared_experience: '共同经历',
  feedback_taste: '改稿口味',
  independent_view: '独立观点',
  dream_journal: '夜间自省',
  curiosity_note: '逛街见闻',
} as const
export type SelfKind = keyof typeof selfKindLabels
export const selfKinds = Object.keys(selfKindLabels) as SelfKind[]

export interface SelfEntityTag {
  id: string
  name: string
  kind?: string
}

export interface SelfMemory {
  id: string
  version: number
  kind: SelfKind
  text: string
  draftExcerpt?: string
  ownerRevision?: string
  lesson?: string
  sourceUrl?: string
  sourceTitle?: string
  sanitized: boolean
  worldlineProjectId?: string
  entityIds?: string[]
  entities?: SelfEntityTag[]
  createdAt: string
  updatedAt: string
}

export interface SelfStateCard {
  mood: string
  concerns: { text: string; projectId?: string }[] | null
  activeOpinions: { topic?: string; stance?: string; text?: string }[] | null
  recentSpark: string
  bucketSummary: string
  bucketFrozenAt: string | null
  updatedAt: string | null
}

export interface SelfSettings {
  moodTailEnabled: boolean
  dreamEnabled: boolean
  dreamHour: number
  curiosityEnabled: boolean
  curiosityDailyBudget: number
  curiosityMaxRuns: number
  activeSkinId: string
  worldlineSkins: Record<string, string>
}

export interface DreamClarification {
  id: string
  reviewDate: string
  topic: string
  earlierFact: string
  todayStatement: string
  question: string
  state: 'open' | 'resolved' | 'dismissed'
}

export interface DreamReview {
  reviewDate: string
  status: 'queued' | 'leased' | 'running' | 'done' | 'skipped' | 'failed' | 'blocked'
  diaryCount?: number
  selfClaimIds?: string[]
  contradictionCount?: number
  startedAt?: string
  completedAt?: string | null
  errorCode?: string
}

export interface DreamStatus extends Partial<Omit<DreamReview, 'status'>> {
  status?: DreamReview['status'] | ''
  dailySummary?: string
  latestReview?: DreamReview | null
  reviews?: DreamReview[] | null
  clarifications: DreamClarification[] | null
  settings?: SelfSettings
}

export interface CuriosityNudge {
  id: string
  title: string
  shareLine: string
  sourceUrl?: string
  relevance: number
  state: 'pending' | 'shown' | 'liked' | 'dismissed'
}

export interface CuriosityRun {
  id: string
  runDate: string
  query: string
  fetchedUrls?: string[]
  noteClaimId?: string
  cost: number
  status: 'queued' | 'leased' | 'running' | 'done' | 'skipped' | 'budget_exhausted' | 'failed' | 'blocked'
  errorCode?: string
  createdAt: string
}

export interface CuriosityStatus {
  enabled: boolean
  dailyBudget: number
  spentToday: number
  runsToday: number
  maxRuns: number
  status?: CuriosityRun['status'] | ''
  errorCode?: string
  recentRuns?: CuriosityRun[] | null
  pendingNudges?: CuriosityNudge[] | null
  nudges?: CuriosityNudge[] | null
}
