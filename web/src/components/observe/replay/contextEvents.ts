import type { ReplayDrawer, ReplayMemoryDetail, ReplayNode } from './types'

export const contextSources = {
  retrieval: '普通检索',
  context_dependency: '上下文依据',
  plan_entity: '检索目录',
  vector_seed: '向量唤醒',
  graph_hop: '结构联想',
  summary_anchor: '静态摘要',
  self_leaf: '自我记忆',
  agent_probe: '子线程查证',
  jev_open: '翻阅原文',
}
export const contextActors = {
  reader: '阅读器',
  privacy_guard: '隐私检查',
  jev_sieve: 'JEV 筛选',
  budget_trim: '预算裁剪',
}
export const contextReasons = {
  jev_filtered: 'JEV 未选中',
  reader_filtered: '阅读器未选中',
  source_unavailable: '原文不可用',
  parent_denied: '关联路径受限',
  vault_blocked: '保险箱禁止外发',
  mcp_denied: 'MCP 权限不足',
  low_relevance: '相关性低',
  outdated: '记忆过时',
  duplicate: '重复',
  over_budget: '超预算',
}
export const contextActions = { admit: '纳入', upgrade: '升格', evict: '筛除', block: '拦截' }
const contextRoles: Record<string, string> = {
  self: '自我记忆',
  assistant: '助手',
  memory: '记忆',
  librarian: '档案员',
  investigator: '调查员',
  secretary: '主脑',
  archivist: '档案员',
  scout: '侦察员',
  butler: '管家',
  deputy: '副手',
  auditor: '审阅员',
  shopkeeper: '掌柜',
  specialist: '专家',
  agent: '子线程',
  main: '主脑',
  reader: '审阅员',
  jev: 'JEV',
}
export type ContextEvent = {
  seq: number
  action: keyof typeof contextActions
  memoryId: string
  parentId?: string
  source?: keyof typeof contextSources
  role?: string
  round?: number
  layer?: 'BP2' | 'L4a' | 'L4b'
  actor?: keyof typeof contextActors
  reason?: keyof typeof contextReasons
  note?: string
  drawer?: ReplayDrawer | 'system_self'
  retained?: boolean
  toolIndex?: number
  alias?: string
}

function listed<T extends object>(map: T, key: unknown): key is keyof T {
  return typeof key === 'string' && Object.hasOwn(map, key)
}
function index(value: unknown): value is number {
  return typeof value === 'number' && Number.isSafeInteger(value) && value > 0
}

export function contextRole(event: ContextEvent) {
  return event.role && listed(contextRoles, event.role) ? contextRoles[event.role] : event.role
}
export function masked(node: ReplayNode) {
  return node.drawer === 'vault' || (node.drawer === 'private' && !node.ownerVisible && !node.privatePlaceholder)
}

// The portable format cannot confer owner privileges, even for an existing
// local memory ID. Only the online owner inventory supplies those bindings.
export function parseContextEvents(raw: unknown, details: ReplayMemoryDetail[] | undefined, owner: boolean) {
  if (!Array.isArray(raw) || !details?.length) return
  const byId = new Map(details.map((d) => [d.id, d]))
  const events = new Map<number, ContextEvent>()
  const ambiguous = new Set<number>()
  for (const value of raw) {
    if (!value || typeof value !== 'object') continue
    const x = value as Record<string, unknown>
    const { memoryId, seq, action, source, actor, reason, layer, role, round, parentId, note, alias, toolIndex } = x
    if (typeof memoryId !== 'string' || (!index(seq) && seq !== 0) || !listed(contextActions, action)) continue
    const d = byId.get(memoryId)
    if (!d || events.has(seq)) {
      if (events.has(seq)) ambiguous.add(seq)
      continue
    }
    if (
      x.drawer &&
      (typeof x.drawer !== 'string' || !['work', 'public', 'private', 'vault', 'system_self'].includes(x.drawer))
    )
      continue
    if (d.drawer && x.drawer && d.drawer !== x.drawer) continue
    const drawer = d.drawer ?? (x.drawer as ReplayDrawer | undefined)
    if (drawer === 'private' && d.drawer !== 'private') continue
    if (drawer === 'vault' && action !== 'block') continue
    const e: ContextEvent = { memoryId, seq, action }
    if (drawer) e.drawer = drawer
    if (x.retained === true && (action === 'evict' || action === 'block')) e.retained = true
    if (listed(contextSources, source)) e.source = source
    if (listed(contextActors, actor)) e.actor = actor
    if (listed(contextReasons, reason)) e.reason = reason
    if (typeof layer === 'string') {
      const valid = ['BP2', 'L4a', 'L4b'] as const
      e.layer = valid.find((k) => k.toLowerCase() === layer.toLowerCase())
    }
    if (listed(contextRoles, role)) e.role = role
    if (index(round)) e.round = round
    if (index(toolIndex)) e.toolIndex = toolIndex
    if (typeof parentId === 'string' && parentId !== memoryId && byId.get(parentId)?.status === 'visible')
      e.parentId = parentId
    if (d.status === 'visible' && drawer !== 'vault') {
      if (owner && typeof note === 'string' && note.trim()) e.note = Array.from(note.trim()).slice(0, 120).join('')
      if (typeof alias === 'string' && /^[MS]\d+$/.test(alias) && (!d.alias || d.alias === alias)) e.alias = alias
    }
    events.set(seq, e)
  }
  const ordered = [...events.values()].filter((e) => !ambiguous.has(e.seq)).sort((a, b) => a.seq - b.seq)
  return ordered.length ? ordered : undefined
}
