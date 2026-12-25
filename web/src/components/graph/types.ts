import type { KnowledgeTreeEntry } from '../KnowledgeRepoView'

export interface KnowledgeGraphNode {
  shortId?: number
  shortCode?: string
  key: string
  kind: 'project' | 'area' | 'organization' | 'person' | 'place' | 'topic'
  name: string
  count: number
  degree: number
  entityId?: string
  projectId?: string
  openTasks?: number
  latestAt?: string
  parentKey?: string
  parentName?: string
  childrenCount?: number
  hidden?: boolean
  communityId?: number
  communityName?: string
  betweenness?: number
  hasAlert?: boolean
  woven?: boolean
}

export interface KnowledgeGraphEdge {
  id?: string
  source: string
  target: string
  weight: number
  score?: number
  pmi?: number
  channelCount?: number
  kind?: 'hierarchy' | 'relation' | 'selector' | 'hypothesis' | 'claim' | 'conversation'
  relationType?: string
  epistemicTier?: 'fact' | 'inferred' | 'selector' | 'hypothesis' | string
  origin?: string
  label?: string
  evidenceQuote?: string
  confidence?: number
  validFrom?: string
  validTo?: string
  evidenceCount?: number
  evidenceClaimIds?: string[]
  evidenceSourceIds?: string[]
  metrics?: Record<string, unknown>
}

export interface KnowledgeCommunity {
  id: number
  name: string
  count: number
  colorIndex?: number
  nodeCount?: number
}

export interface KnowledgeSearchHit {
  key: string
  entityId: string
  kind: 'project' | 'area' | 'organization' | 'person' | 'place' | 'topic' | string
  name: string
  count: number
  latestAt?: string
  onCanvas?: boolean
}

export interface EdgeEvidenceItem {
  claimId?: string
  sourceId?: string
  text: string
  sourceTitle?: string
  connector?: string
  expressedAt?: string
}

export interface KnowledgeGraphData {
  stats: {
    totalMemories: number
    semanticCount: number
    episodicCount: number
    referenceCount: number
    entityCount: number
    projectCount: number
    organizationCount?: number
    peopleCount: number
    placeCount: number
    areaCount: number
    topicCount: number
    sourceCount: number
  }
  nodes: KnowledgeGraphNode[]
  edges: KnowledgeGraphEdge[]
  communities?: KnowledgeCommunity[]
  months?: string[]
  totalNodes: number
  totalEdges: number
  maxWeight: number
  truncated: boolean
  hiddenCount?: number
  orphanCount?: number
  hierarchyEdgeCount?: number
  typedEdgeCount?: number
  selectorEdgeCount?: number
  hypothesisEdgeCount?: number
  pendingProposalCount?: number
  activeInsightCount?: number
  wovenEntityCount?: number
  selfNodeHidden?: boolean
  selfNodeName?: string
  unknownEntityCount?: number
}

export interface KnowledgeSubgraphData {
  centerKey: string
  centerName: string
  hops: number
  nodes: KnowledgeGraphNode[]
  edges: KnowledgeGraphEdge[]
  communities?: KnowledgeCommunity[]
}

export interface KnowledgePathData {
  fromKey: string
  toKey: string
  found: boolean
  hops: number
  nodes: KnowledgeGraphNode[]
  edges: KnowledgeGraphEdge[]
  semanticSimilarity?: number
  semanticBridge?: boolean
}

export interface TypedRelationItem {
  key: string
  kind: string
  name: string
  sharedCount: number
  relationType?: string
  epistemicTier?: string
  label?: string
  direction?: 'out' | 'in' | 'co' | string
  validFrom?: string
  validTo?: string
  evidenceCount?: number
}

export interface SelectorBadge {
  kind: string
  value: string
}

export interface NodeDossier {
  node: KnowledgeTreeEntry
  parent?: { key: string; kind: string; name: string; sharedCount: number }
  children?: { key: string; kind: string; name: string; sharedCount: number }[]
  hidden?: boolean
  earliestAt?: string
  latestAt?: string
  layerBreakdown: { semantic: number; episodic: number; reference: number }
  monthlyActivity: { month: string; count: number }[]
  relatedNodes: { key: string; kind: string; name: string; sharedCount: number }[]
  typedRelations?: TypedRelationItem[]
  selectors?: SelectorBadge[]
  selfNotes?: {
    id: string
    kind: string
    text: string
    createdAt?: string
  }[]
  memories: {
    id: string
    text: string
    kind: string
    category: string
    memoryLayer: string
    expressedAt?: string
    sourceCount: number
    pinned?: boolean
  }[]
  totalMemories: number
}

export interface PositionedNode extends KnowledgeGraphNode {
  x: number
  y: number
  r: number
}

export interface CommunityBadge {
  id: number
  name: string
  x: number
  y: number
  color: string
}

export interface LabelSpec {
  x: number
  y: number
  text: string
  fontSize: number
}

export interface GlobalKnowledgeGraphProps {
  selectedKey: string
  onSelectKey: (key: string) => void
  onOpenRepoNode: (key: string) => void
  onFilterInList: (entry: KnowledgeTreeEntry) => void
  onOpenMemory: (id: string) => void
}
