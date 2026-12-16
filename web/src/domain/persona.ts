export interface PersonaView {
  ready: boolean
  stale: boolean
  builtAt?: string
  model?: string
  mirror?: PersonaMirror
  stats: PersonaStatsSummary
  evidence: PersonaEvidencePreview[]
}

export interface PersonaStatsSummary {
  totalCount: number
  byConnector: Record<string, number>
  claims: number
  sources: number
  workItems: number
  undoCount: number
  locationStays: number
  omittedRows?: number
}

export interface PersonaEvidencePreview {
  ref: { id: string; version: number; kind: string }
  alias: string
  kind: string
  connector: string
  title: string
  excerpt: string
  at?: string
  current: boolean
}

export interface PersonaMirror {
  headline: string
  coreMotifs: { title: string; insight: string; evidence: string[] }[]
  personaVsCore: { publicMask: string; innerCore: string; protectiveLogic: string; evidence: string[] }
  statedVsRevealed: {
    kind: 'implicit_love' | 'resistance_gap'
    title: string
    statedSide: string
    revealedSide: string
    psychologicalRead: string
    evidence: string[]
  }[]
  relationalGravity: {
    statedIdeal: string
    actualAttraction: string
    boundaryRules: string
    keyPeoplePatterns: string
    evidence: string[]
  }
  recentArc: { rising: string[]; cooling: string[]; currentMoodAndMomentum: string; evidence: string[] }
  workingAdviceForTeam: string[]
}

type Fields = Record<string, unknown>
const isRecord = (v: unknown): v is Fields => typeof v === 'object' && v !== null && !Array.isArray(v)
const record = (v: unknown): Fields => isRecord(v) ? v : {}
const records = (v: unknown): Fields[] => Array.isArray(v) ? v.filter(isRecord) : []
const text = (v: unknown) => typeof v === 'string' ? v : ''
const strings = (v: unknown): string[] => Array.isArray(v) ? v.filter((s) => typeof s === 'string' && s.trim()) : []
const count = (v: unknown) => typeof v === 'number' && Number.isSafeInteger(v) && v >= 0 ? v : 0
const timestamp = (v: unknown) => typeof v === 'string' && Number.isFinite(Date.parse(v)) ? v : undefined

function normalizeMirror(m: Fields): PersonaMirror {
  const facets = record(m.personaVsCore)
  const relations = record(m.relationalGravity)
  const arc = record(m.recentArc)
  return {
    headline: text(m.headline),
    coreMotifs: records(m.coreMotifs).map((item) => ({
      title: text(item.title), insight: text(item.insight), evidence: strings(item.evidence),
    })).filter((item) => item.title || item.insight),
    personaVsCore: {
      publicMask: text(facets.publicMask), innerCore: text(facets.innerCore),
      protectiveLogic: text(facets.protectiveLogic), evidence: strings(facets.evidence),
    },
    statedVsRevealed: records(m.statedVsRevealed).flatMap((item) => {
      if (item.kind !== 'implicit_love' && item.kind !== 'resistance_gap') return []
      return [{
        kind: item.kind, title: text(item.title), statedSide: text(item.statedSide),
        revealedSide: text(item.revealedSide), psychologicalRead: text(item.psychologicalRead),
        evidence: strings(item.evidence),
      }]
    }),
    relationalGravity: {
      statedIdeal: text(relations.statedIdeal), actualAttraction: text(relations.actualAttraction),
      boundaryRules: text(relations.boundaryRules), keyPeoplePatterns: text(relations.keyPeoplePatterns),
      evidence: strings(relations.evidence),
    },
    recentArc: {
      rising: strings(arc.rising), cooling: strings(arc.cooling),
      currentMoodAndMomentum: text(arc.currentMoodAndMomentum), evidence: strings(arc.evidence),
    },
    workingAdviceForTeam: strings(m.workingAdviceForTeam),
  }
}

export function normalizePersonaView(v: unknown): PersonaView {
  const view = record(v)
  const stats = record(view.stats)
  return {
    ready: view.ready === true,
    stale: view.stale === true,
    builtAt: timestamp(view.builtAt),
    model: text(view.model),
    mirror: isRecord(view.mirror) ? normalizeMirror(view.mirror) : undefined,
    stats: {
      totalCount: count(stats.totalCount), claims: count(stats.claims), sources: count(stats.sources),
      workItems: count(stats.workItems), undoCount: count(stats.undoCount), locationStays: count(stats.locationStays),
      omittedRows: count(stats.omittedRows),
      byConnector: Object.fromEntries(Object.entries(record(stats.byConnector)).map(([key, n]) => [key, count(n)])),
    },
    evidence: records(view.evidence).map((item) => {
      const ref = record(item.ref)
      const kind = text(ref.kind) || text(item.kind)
      return {
        ref: { id: text(ref.id), version: count(ref.version), kind },
        alias: text(item.alias), kind, connector: text(item.connector), title: text(item.title),
        excerpt: text(item.excerpt), at: timestamp(item.at), current: item.current === true,
      }
    }).filter((item) => item.alias),
  }
}
