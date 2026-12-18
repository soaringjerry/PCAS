import type { ToolTraceItem, UsageTracePlanGroup } from './observeUsage'

const selfGroupLabels: Record<string, string> = {
  'self:identity': '自我身份',
  'self:taste': '个人偏好',
  'self:rule': '行为规则',
  'self:goal': '长期目标',
}

export function planGroupLabel(group: UsageTracePlanGroup): string {
  if (group.kind === 'entity') {
    return group.name ? `对象：${group.name}` : `对象：${group.key.replace(/^entity:/, '').slice(0, 6)}`
  }
  return selfGroupLabels[group.key] ?? group.key
}

const depthLabels: Record<string, string> = {
  light: '轻度检索',
  medium: '标准检索',
  heavy: '深度检索',
}

export function recallDepthLabel(depth: string | undefined): string {
  if (!depth) return ''
  return depthLabels[depth] ?? depth
}

const traceRoleLabels: Record<string, string> = {
  secretary: '阿序·前台',
  archivist: '司卷·档案',
  scout: '驿使·情报',
  butler: '度支·管家',
  deputy: '执笔·副手',
  auditor: '明察·审校',
  shopkeeper: '工作区助手',
  specialist: '团队专家',
}

export function traceRoleLabel(role: string | undefined): string {
  if (!role) return ''
  const key = role.trim().toLowerCase()
  if (key.startsWith('shop:')) return '工作区助手'
  return traceRoleLabels[key] ?? role
}

const toolActionLabels: Record<string, string> = {
  archivist_deep_research: '档案深度研判',
  archivist_read_evidence: '顺指针翻看原文',
  archivist_search_memories: '检索记忆库',
  archivist_browse_group: '翻阅记忆分组',
  archivist_search_sources: '全文搜原始资料',
  archivist_scan_sources: '全库跨源盘点',
  scout_check_gmail: '核查 Gmail 邮箱',
  scout_web_search: '联网检索公开资料',
  scout_fetch_webpage: '实时读取公开网页',
  web_search: '联网检索',
  butler_check_schedule: '核对日程与冲突',
  butler_check_context: '核查位置与现场信号',
  shopkeeper_inspect: '调取项目全貌',
  consult_specialist: '专家模型会诊',
}

export function toolActionLabel(tool: string): string {
  return toolActionLabels[tool] ?? tool
}

export type ToolExecutionKind = 'local' | 'external' | 'subagent'

export interface ToolKindMeta {
  kind: ToolExecutionKind
  badge: string
  shortBadge: string
  hint: string
}

const subagentTools = new Set(['archivist_deep_research', 'consult_specialist'])
const externalTools = new Set(['scout_check_gmail', 'scout_web_search', 'scout_fetch_webpage', 'web_search'])

export function toolKindInfo(tool: string): ToolKindMeta {
  if (subagentTools.has(tool)) {
    return {
      kind: 'subagent',
      badge: 'AI 子助手 · 独立模型',
      shortBadge: '子AI',
      hint: '会调用独立子模型做深度研判；触发后可在左侧调用链点开查看它自己的完整 Prompt 组装',
    }
  }
  if (externalTools.has(tool)) {
    return {
      kind: 'external',
      badge: '外部查证工具 · 无独立模型',
      shortBadge: '外联',
      hint: '由主模型直接调用的邮箱/网页/搜索接口工具，不经过独立子模型，也没有子 Prompt',
    }
  }
  return {
    kind: 'local',
    badge: '本地查库工具 · 无独立模型',
    shortBadge: '查库',
    hint: '由主模型直接调用的本地数据库查询函数（毫秒级），不经过独立子模型，也没有子 Prompt',
  }
}

const toolErrorLabels: Record<string, string> = {
  read_failed: '读取失败',
  search_failed: '检索失败',
  scan_failed: '盘点失败',
  fetch_failed: '网页抓取失败',
  consult_failed: '专家会诊调用失败',
  project_not_found: '未找到对应项目',
  group_not_found: '未找到对应记忆分组',
  unknown_ref: '未找到对应记忆/来源编号',
  invalid_ref: '编号格式无效',
  missing_ref: '缺少必填编号参数',
  missing_query: '缺少检索关键词',
  missing_url: '缺少网址参数',
  missing_question: '缺少提问内容',
  consult_limit: '达到单轮会诊次数上限',
  invalid_role: '不支持的专家角色',
  no_execution: '当前上下文不支持会诊',
  invalid_policy: '当前策略不支持会诊',
  unavailable: '工具未配置或不可用',
  unsupported_tool: '不支持的工具名称',
  panic: '工具执行发生内部异常',
}

export function toolErrorLabel(code: string | undefined): string {
  if (!code) return ''
  return toolErrorLabels[code] ?? code
}

export function formatToolErrorText(tr: Pick<ToolTraceItem, 'error' | 'errorDetail'>): string {
  if (!tr.error) return ''
  const label = toolErrorLabel(tr.error)
  const head = label === tr.error ? `失败：${tr.error}` : `${label}（${tr.error}）`
  const detail = tr.errorDetail?.trim()
  if (detail) return `${head} — ${detail}`
  return head
}

export function formatProviderModel(provider: string | undefined, model: string | undefined): string {
  const p = (provider ?? '').trim()
  const m = (model ?? '').trim()
  if (!p) return m || '未记录模型'
  if (!m) return p
  if (p.toLowerCase() === m.toLowerCase()) return m
  return `${p} / ${m}`
}
