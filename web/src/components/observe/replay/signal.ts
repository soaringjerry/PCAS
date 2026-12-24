import { toolKindInfo } from '../../../domain/observeTraceLabels'
import type { ObserveReplayBundle, ReplayNode } from './types'

const names: Record<string, string> = {
  archivist: '档案员',
  scout: '侦察员',
  butler: '管家',
  secretary: '秘书',
  auditor: '审查员',
  deputy: '副手',
  specialist: '专家',
  shopkeeper: '项目负责人',
}

export function toolContext(node: ReplayNode, bundle: ObserveReplayBundle) {
  const round = Number(node.attrs?.round)
  const turn = bundle.rounds?.find((t) => t.round === round)
  const index = Number(node.attrs?.toolIndex ?? node.id.match(/^tool-\d+-(\d+)$/)?.[1] ?? (turn?.tools.length === 1 ? 1 : 0))
  const tool = node.kind === 'tool' ? turn?.tools[index - 1] : undefined
  const role = tool?.role || tool?.tool.split('_')[0] || ''
  const kind = tool && tool.tool !== 'unknown' ? toolKindInfo(tool.tool) : null
  const name = names[role] || ''
  const category = kind?.kind === 'subagent' ? '子模型' : kind?.shortBadge
  const caption = [name, category].filter(Boolean).join('·')
  return { turn, tool, role: name, kind, caption }
}

export function activeRoundAt(bundle: ObserveReplayBundle, t: number, picked?: ReplayNode | null) {
  if (picked?.attrs?.round) return Number(picked.attrs.round)
  const hubs = bundle.nodes.filter((n) => n.kind === 'round' && n.atMs <= t)
  return Number(hubs.sort((a, b) => b.atMs - a.atMs)[0]?.attrs?.round) || undefined
}

export function verdictText(value?: string) {
  return value === 'open' ? '调原文' : value === 'keep' ? '保留' : value === 'dropped' ? '筛除' : ''
}

export const gapLabel: Record<string, string> = {
  incomplete_trace: '执行轨迹不完整',
  invalid_review: '筛选记录无法解析',
  invalid_metadata: '调用元数据无法解析',
  invalid_timing: '时间记录无法解析',
  missing_timing: '缺少阶段计时',
  missing_call: '缺少模型调用记录',
  unknown_privacy: '未识别的隐私级别，已隐藏相关记录',
  review_fallback: 'JEV 使用了回退结果',
  unknown_alias: '候选编号无法识别',
  unlinked_review: 'JEV 无法与本次引用配对',
  node_limit: '部分节点已折叠',
  missing_payload: '缺少调用快照',
  missing_trace: '缺少执行轨迹',
  payload_unavailable: '缺少请求快照',
  partial: '仅有部分缓存记录',
  no_baseline: '缺少缓存对照',
}
