import type { SkinPack } from './self'

export interface PromptRef {
  name: string
  hash: string
  text: string
}

export interface RoleUsageMetrics {
  calls: number
  inputTokens: number
  cachedInputTokens: number
  cacheHitRatePct: number
  outputTokens: number
  cost: number
  cacheSavings: number
}

export interface RoleProfile {
  executionMode?: 'worldline' | 'silent_subthread'
  worldlineLabel?: string
  avatarUrl?: string
  personaNote?: string
  skinPackId?: string
  key: string
  category: 'core' | 'shopkeeper' | 'area_manager'
  isFrontDoor?: boolean
  defaultName: string
  defaultTitle: string
  name: string
  title: string
  icon: string
  badgeColor: string
  workspaceRoute: string
  workspaceLabel: string
  targetId?: string
  authority: 'read_only' | 'propose_only' | 'reversible_write' | 'confirm_required'
  authorityLabel: string
  routingRole: string
  preferredProvider?: string
  preferredTier?: string
  charter: string
  responsibilities: string[]
  guardrails: string[]
  contextRecipe: string[]
  standingRules: string[]
  prompts: PromptRef[]
  stats7d: RoleUsageMetrics
  updatedAt?: string
}

export interface RosterResponse {
  activeSkin?: SkinPack
  frontDoor: RoleProfile
  core: RoleProfile[]
  shopkeepers: RoleProfile[]
  areas: RoleProfile[]
}

export interface RoleBadgeData {
  worldlineLabel?: string
  avatarUrl?: string
  key: string
  name: string
  title: string
  color: string
}

/** Keep the hall name even if a project has a local playbook alias. */
export function companionBadge(roster: RosterResponse | null, projectId?: string, fallback?: RoleBadgeData | null): RoleBadgeData | undefined {
  const hall = roster?.frontDoor
  const project = projectId && roster?.shopkeepers?.find((r) => r.targetId === projectId || r.key === `shop:${projectId}`)
  if (!project && fallback) {
    return { ...fallback, name: hall?.name || workspaceLabel(fallback.name), avatarUrl: fallback.avatarUrl || hall?.avatarUrl }
  }
  const role = project || hall
  if (!role) return
  return {
    key: role.key, name: hall?.name || workspaceLabel(role.name), title: role.title, color: role.badgeColor,
    avatarUrl: role.avatarUrl || hall?.avatarUrl, worldlineLabel: role.worldlineLabel,
  }
}

export interface OrderStageStep {
  key: string
  label: string
  state: 'done' | 'active' | 'pending' | 'failed' | 'undone'
}

export interface OrderLogisticsHop {
  errorDetail?: string
  recoveryReason?: string
  recoveryState?: string
  at: string
  role: RoleBadgeData
  label: string
  detail?: string
  stage: string
  provider?: string
  model?: string
  outcome: string
  errorCode?: string
  durationMs?: number | null
  inputTokens?: number
  cachedInputTokens?: number
  outputTokens?: number
  cost?: number
  cacheSavings?: number
  callId?: string
  usageId?: string
  hasPayload?: boolean
  routingTier?: string
  routingReason?: string
  routingSticky?: boolean
  toolCalls?: number
  toolRounds?: number
}

export interface OrderCostReceipt {
  calls: number
  totalInputTokens: number
  cachedInputTokens: number
  cacheHitRatePct: number
  outputTokens: number
  grossCost: number
  cacheSavings: number
  netCost: number
}

export interface OrderAction {
  id: string
  summary: string
  undone: boolean
  undoable: boolean
  itemIds: string[]
}

export interface DeliveryOrder {
  errorDetail?: string
  recoveryReason?: string
  errorCode?: string
  id: string
  orderCode: string
  kind: 'turn' | 'deputy_run'
  status: 'queued' | 'dispatching' | 'working' | 'reviewing' | 'delivered' | 'failed' | 'undone'
  statusLabel: string
  title: string
  summary: string
  createdAt: string
  updatedAt: string
  shopId?: string
  shopName?: string
  areaName?: string
  frontDoor: RoleBadgeData
  shopkeeper?: RoleBadgeData | null
  roles: RoleBadgeData[]
  stepper: OrderStageStep[]
  hops: OrderLogisticsHop[]
  receipt: OrderCostReceipt
  actions: OrderAction[]
  itemIds: string[]
  runId?: string
  rootExecutionId?: string
}

export interface OrdersResponse {
  orders: DeliveryOrder[]
  summary: {
    totalOrders: number
    activeOrders: number
    deliveredOrders: number
    failedOrders: number
    undoneOrders: number
    totalNetCost: number
    totalCacheSavings: number
    overallCacheHitRatePct: number
  }
}

export interface ShopCardData {
  id: string
  name: string
  status: string
  areaId?: string
  areaName?: string
  shopkeeper: RoleBadgeData
  headline: string
  nextAction?: string
  openTasks: number
  overdueTasks: number
  dueIn7Days: number
  estimatedHours: number
  activeRuns: number
  health: 'calm' | 'busy' | 'critical'
  healthLabel: string
  updatedAt: string
  handoverAt?: string
}

export interface AreaGroupData {
  id: string
  name: string
  manager: RoleBadgeData
  briefing: string
  health: 'calm' | 'busy' | 'critical'
  healthLabel: string
  shopCount: number
  openTasks: number
  overdueTasks: number
  dueIn7Days: number
  estimatedHours: number
  shops: ShopCardData[]
}

export interface ShopsResponse {
  areas: AreaGroupData[]
  totalShops: number
}

export interface DossierJourneyStep {
  at: string
  kind: 'action' | 'run' | 'call' | 'document'
  title: string
  detail?: string
  status: string
  role?: RoleBadgeData | null
  durationMs?: number | null
  inputTokens?: number
  cachedInputTokens?: number
  cost?: number
  cacheSavings?: number
  callId?: string
  usageId?: string
  hasPayload?: boolean
  actionId?: string
  undoable?: boolean
  undone?: boolean
}

export interface TaskDossier {
  itemId: string
  kind: string
  title: string
  shopkeeper?: RoleBadgeData | null
  when: {
    createdAt: string
    expressedAt?: string
    dueAt?: string
    scheduledAt?: string
    startDate?: string
    estimatedHours?: number | null
    completedAt?: string
    urgent: boolean
    overdue: boolean
    summary: string
  }
  where: {
    shopId?: string
    shopName?: string
    areaName?: string
    places: string[]
    activeGeofence?: string
    summary: string
  }
  who: {
    realPeople: { name: string; relation: string }[]
    aiTeam: RoleBadgeData[]
    summary: string
  }
  origin: {
    sourceId?: string
    sourceTitle?: string
    channel?: string
    excerpt?: string
    turnQuestion?: string
    expressedAt?: string
    summary: string
  }
  journey: DossierJourneyStep[]
  outcome: {
    status: string
    statusLabel: string
    summary: string
    handoverConclusion?: string
    handoverBlockers?: string
    handoverNext?: string
    checklistDone: number
    checklistTotal: number
    documents: { id: string; title: string; version: number }[]
    undoableActionId?: string
  }
}

export function formatUSD(v: number): string {
  if (!Number.isFinite(v) || v <= 0) return '$0.00'
  if (v < 0.01) return `$${v.toFixed(4)}`
  return `$${v.toFixed(2)}`
}

export function formatHitPct(pct: number): string {
  if (!Number.isFinite(pct) || pct <= 0) return '0%'
  return `${Math.round(pct)}%`
}

// Translate server-generated labels only. Document contents, user requests,
// project names and recorded model payloads stay verbatim.
export function workspaceLabel(label = '') {
  return label
    .replaceAll('排队接单中', '排队中').replaceAll('总台派单中', '正在分配')
    .replaceAll('门店制作中', '进行中').replaceAll('品控核验中', '核对中')
    .replaceAll('已送达签收', '已完成').replaceAll('已退单撤销', '已撤销')
    .replaceAll('门店委托单', '后台任务').replaceAll('前台总管接单与拆解', '分析任务')
    .replaceAll('门店/文书副手深度产出', '生成工作区成果').replaceAll('落库签收', '已保存')
    .replaceAll('更新门店交接单', '更新工作区进展').replaceAll('家门店', '个工作区')
    .replaceAll('暂无阻塞，可随时向掌门人下单推进', '进展顺利，可以继续安排下一步')
    .replaceAll('观察与物流中心', '观察与后台任务').replace(/掌门人?|掌柜/g, '助手')
    .replaceAll('门店', '工作区').replaceAll('派单', '分配任务')
    .replace(/快递委托单|委托单/g, '任务').replaceAll('此刻现场锚点', '当前上下文')
}
