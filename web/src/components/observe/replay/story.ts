import { contextPath } from './contextTimeline'
import { pathSummary, reviewStart, reviewPath, paths } from './review'
import { delivered, inputStatus } from './delivery'
export { deliveryTime } from './delivery'
import { memoryTools, toolMemories, toolReturns } from './evidence'
import { retrievals } from './retrieval'
import type { ReplayFrame } from './replayFrame'
import { canvasLabel, type ObserveReplayBundle as Bundle, type ReplayNode, type ReplayStageKey } from './types'
import { toolContext, verdictText } from './signal'
import { isMemory, truncateName } from './memoryMap'

type Step = { key: string; label: string; start: number; end: number }
const stages: Record<ReplayStageKey, string> = {
  origin: '提问',
  expand: '唤醒',
  guard: '隐私',
  sieve: '筛选',
  assemble: '送入主脑',
  rounds: '查证',
}

export function storySteps(b: Bundle): Step[] {
  const steps: Step[] = []
  const turns = b.nodes.filter((n) => n.kind === 'round').sort((a, c) => a.atMs - c.atMs)
  const links = retrievals(b)
  for (const s of b.stages) {
    const add = (label: string, start = s.startMs, end = s.endMs) =>
      steps.push({ key: s.key + '-' + steps.length, label, start, end })
    if (s.key === 'rounds' && turns.length) {
      turns.forEach((n, i) =>
        add('第 ' + n.attrs?.round + ' 轮', i ? n.atMs : s.startMs, turns[i + 1]?.atMs ?? s.endMs),
      )
    } else if (s.key === 'sieve') {
      const split = reviewStart(b)
      if (split !== undefined) add('分流', s.startMs, split)
      add('筛选', split ?? s.startMs)
    } else if (s.key === 'expand') {
      const firstHop = b.edges
        .filter((e) => links.get(e.to)?.edge === e && links.get(e.to)?.route === 'hop')
        .map((e) => b.nodes.find((n) => n.id === e.to)!.atMs)
        .sort((a, c) => a - c)[0]
      if (firstHop > s.startMs && firstHop < s.endMs) {
        add('唤醒', s.startMs, firstHop)
        add('联想', firstHop)
      } else add('唤醒')
    } else add(stages[s.key])
  }
  return steps
}

const name = (n: ReplayNode) => '「' + truncateName(canvasLabel(n), 196, 14) + '」'
export function storyAt(b: Bundle, f: ReplayFrame, turnText?: { answer?: string; selectedId?: string | null }) {
  const seen = b.nodes.filter((n) => f.visibleNodes.has(n.id))
  const memories = seen.filter(isMemory).sort((a, c) => a.atMs - c.atMs)
  const recent = memories.at(-1)
  const result = (heading: string, text: string, n?: ReplayNode) => ({ heading, text, nodeId: n?.id })
  const picked = turnText?.selectedId
  if (picked) {
    const target = seen.find((n) => n.id === picked)
    if (target?.drawer === 'vault' && Number(target.attrs?.recordedCount) > 0)
      return result('保险箱拦截', '本次拦截 ' + target.attrs?.recordedCount + ' 次，受保护的内容未发送给模型')
    if (target?.kind === 'round' || target?.kind === 'tool') {
      const isTool = target.kind === 'tool'
      const turn = target.attrs?.round
      const outgoing = seen.filter((n) => n.kind === 'tool' && n.attrs?.round === turn)
      const incoming = seen.filter((n) => n.kind === 'tool' && toolReturns(b, n, f).includes(target))
      const tools = isTool ? [target] : outgoing.length ? outgoing : incoming
      if (tools.length) {
        const sources = [...new Set(tools.flatMap((t) => toolMemories(b, t, f)))]
        const roles = [...new Set(tools.map((n) => toolContext(n, b).role || '工具'))].join('、')
        const destination = isTool ? toolReturns(b, target, f)[0] : undefined
        const text = sources.length
          ? sources.slice(0, 2).map(name).join('、') + (sources.length > 2 ? ' 等 ' + sources.length + ' 条' : '')
          : ''
        const summary = isTool
          ? canvasLabel(target).split(' · ')[0]
          : !outgoing.length
            ? '收到' + roles + '返回的结果'
            : roles + '查证'
        return result(
          '第 ' + turn + ' 轮' + (isTool ? ' · ' + roles : ''),
          [summary, text, destination ? '回到第 ' + destination.attrs?.round + ' 轮' : ''].filter(Boolean).join(' · '),
        )
      }
    }
    const d = b.jevDecisions.find((d) => d.nodeId === picked || d.refNodeId === picked)
    const memory = memories.find((n) => n.id === (d?.refNodeId ?? picked))
    if (memory) {
      const relation = retrievals(b).get(memory.id)
      const edge = relation && f.visibleEdges.has(relation.edge.id) ? relation.edge : undefined
      const source = edge && memories.find((n) => n.id === edge.from)
      const dispatch = memoryTools(b, memory, f)[0]
      const how =
        dispatch && memory.memorySource === 'tool'
          ? '第 ' + dispatch.attrs?.round + ' 轮，' + (toolContext(dispatch, b).role || '工具') + '查到 ' + name(memory)
          : source
            ? name(source) + ' 唤起了 ' + name(memory)
            : edge?.via === 'vector'
              ? '向量检索命中 ' + name(memory)
              : '本次引用了 ' + name(memory)
      const verdict = f.jev.get(d?.nodeId ?? memory.id)
      const state = inputStatus(b, f, memory, d?.nodeId ?? memory.id)
      const path = reviewPath(memory, f)
      const kept = verdict === 'dropped' && contextPath(memory, f).some((e) => e.actor === 'jev_sieve' && e.retained)
      const outcome = kept
        ? 'JEV 筛除了候选，另有副本保留'
        : verdict === 'dropped'
          ? 'JEV 已筛除'
          : verdict
            ? 'JEV ' + verdictText(verdict)
            : path
              ? paths[path][0]
              : ''
      return result(
        '记忆来源',
        [how, outcome, (kept || verdict !== 'dropped') && memory.memorySource !== 'tool' && state]
          .filter(Boolean)
          .join('，'),
      )
    }
  }
  if (f.stage === 'origin') return result('提问', b.query.text || '收到请求，开始查找相关记忆')
  if (f.stage === 'expand') {
    if (!recent) return result('唤醒', '正在匹配记忆')
    const via = retrievals(b).get(recent.id)?.edge
    if (via && !f.visibleEdges.has(via.id)) return result('唤醒', '找到 ' + name(recent), recent)
    const source = via && memories.find((m) => m.id === via.from)
    return source
      ? result('联想', name(source) + ' 唤起了 ' + name(recent), recent)
      : result('唤醒', via?.via === 'vector' ? '向量检索命中 ' + name(recent) : '本次引用了 ' + name(recent), recent)
  }
  if (f.stage === 'guard') {
    const vault = seen.find((n) => n.drawer === 'vault' && Number(n.attrs?.recordedCount) > 0)
    const self = seen.find((n) => n.lane === 'self' && n.attrs?.fromTool === 1)
    if (vault)
      return result('隐私检查', '保险箱阻止了 ' + Number(vault.attrs?.recordedCount) + ' 次外发，点红锁查看条目', vault)
    if (self) return result('自我记忆', '此处只读一次，不再向外联想', self)
    return result(
      '隐私检查',
      b.stages[f.stageIndex]?.status === 'skipped' ? '本次跳过隐私检查' : '检查哪些记忆可以继续使用',
    )
  }
  if (f.stage === 'sieve') {
    const split = reviewStart(b)
    if (split !== undefined && f.cursorMs < split) {
      const groups = pathSummary(memories, f)
      const planned = memories.filter((n) => reviewPath(n, f) === 'plan').length
      if (planned && groups.candidates && planned + groups.candidates === memories.length)
        return result('候选分流', planned + ' 个实体用于定位，' + groups.candidates + ' 条材料交给 JEV 筛选')
      return result('候选分流', groups.text || '整理动态记忆和原文片段')
    }
    const decisions = [...f.jev.values()]
    const count = (v: string) => decisions.filter((x) => x === v).length
    return result(
      'JEV 筛选',
      decisions.length
        ? '已审 ' +
            decisions.length +
            ' 条，保留 ' +
            count('keep') +
            ' 条，调原文 ' +
            count('open') +
            ' 条，筛除 ' +
            count('dropped') +
            ' 条'
        : '决定哪些候选保留摘要，哪些需要调取原文',
    )
  }
  if (f.stage === 'assemble') {
    const sent = memories.filter((n) => delivered(b, f, n))
    const detail = sent.slice(0, 2).map(name).join(' 和 ') + (sent.length > 2 ? ' 等 ' + sent.length + ' 条' : '')
    return result('送入主脑', sent.length ? detail + ' 已加入首轮提示词' : '正在组装首轮提示词，等待核对记忆来源')
  }
  const round = seen
    .filter((n) => n.kind === 'round')
    .sort((a, c) => a.atMs - c.atMs)
    .at(-1)
  if (!round) return result('多轮查证', '把组装好的上下文交给模型')
  const turn = Number(round.attrs?.round)
  const heading = '第 ' + turn + ' 轮'
  const tool = seen.filter((n) => n.kind === 'tool' && n.attrs?.round === turn).at(-1)
  const previous = seen.find(
    (n) =>
      n.kind === 'tool' &&
      b.edges.some(
        (e) =>
          e.from === n.id &&
          e.to === round.id &&
          e.via === 'append' &&
          e.basis === 'recorded' &&
          !e.blocked &&
          f.visibleEdges.has(e.id),
      ),
  )
  const last = f.cursorMs >= f.durationMs
  if (last && b.summary.status === 'failed') return result(heading, '调用失败，查看本轮记录', round)
  if (tool) {
    const { role, tool: source } = toolContext(tool, b)
    const back = b.edges.find(
      (e) =>
        e.basis === 'recorded' && e.via === 'append' && !e.blocked && e.from === tool.id && f.visibleEdges.has(e.id),
    )
    const next = back && b.nodes.find((n) => n.id === back.to && n.kind === 'round')
    const action = source?.error ? '调用失败' : source?.countKnown ? '查到 ' + source.count + ' 条' : '已调用'
    const extra = next ? '，' + (source?.error ? '错误信息' : '结果') + '带入第 ' + next.attrs?.round + ' 轮' : ''
    return result(heading + ' · ' + (role || '工具'), canvasLabel(tool).split(' · ')[0] + '，' + action + extra, tool)
  }
  const note = seen.find((n) => n.lane === 'self' && n.attrs?.round === turn && n.attrs?.fromTool === 1)
  if (note) return result(heading + ' · 自我记忆', '读取日记后停止联想，不再向外展开', note)
  const final = b.nodes.filter((n) => n.kind === 'round').every((n) => n.atMs <= round.atMs)
  const done =
    final &&
    b.summary.status === 'returned' &&
    !b.coverage.missing.includes('incomplete_trace') &&
    !b.nodes.some((n) => n.kind === 'tool' && n.attrs?.round === turn)
  const prior = previous ? toolContext(previous, b) : undefined
  const actor = prior?.role || '上一轮工具'
  const received = previous ? '收到' + actor + (prior?.tool?.error ? '的错误信息' : '的结果') : ''
  return result(
    heading + (done && last ? ' · 回答' : ''),
    done && last
      ? turnText?.answer?.trim() || (received ? received + '，' : '') + '已返回回答'
      : received
        ? received + '，继续处理'
        : last
          ? '本轮记录结束'
          : '模型正在处理本轮输入',
    round,
  )
}
