export const SECRET_LABEL = '保险箱条目原文-synthetic'

export function replayBundle(title = '回放：下周安排') {
  return {
    schema: 'coyume.replay/v1', id: 'replay-1', createdAt: '2031-03-04T09:00:00.000Z', query: { text: '下周的安排？' },
    summary: { title, durationMs: 3800, model: 'synthetic-model' },
    stages: [
      { key: 'origin', label: '起点', startMs: 0, endMs: 600, summary: '收到问题' },
      { key: 'expand', label: '扩散', startMs: 600, endMs: 1400, summary: '沿图扩散' },
      { key: 'guard', label: '守门', startMs: 1400, endMs: 2200, summary: '隐私守门' },
      { key: 'sieve', label: '筛选', startMs: 2200, endMs: 3000, summary: 'JEV 筛选' },
      { key: 'assemble', label: '装配', startMs: 3000, endMs: 3800, summary: '装配提示词' },
    ],
    nodes: [
      { id: 'q', kind: 'query', label: '下周的安排', stage: 'origin', atMs: 100 },
      { id: 'e1', kind: 'entity', label: '组会', stage: 'expand', atMs: 700 },
      { id: 'e2', kind: 'memory', label: '周五交报告', stage: 'expand', atMs: 800, drawer: 'work', score: 0.35 },
      { id: 'v1', kind: 'memory', label: SECRET_LABEL, stage: 'expand', atMs: 900, drawer: 'vault', score: 0.95, attrs: { origin: 'synthetic' } },
      { id: 'd1', kind: 'memory', label: '旧的噪声', stage: 'expand', atMs: 1000 },
      { id: 'g1', kind: 'guard', label: '隐私守门', stage: 'guard', atMs: 1500 },
      { id: 's1', kind: 'self', label: '自我笔记', stage: 'guard', lane: 'self', atMs: 1600 },
      { id: 'a1', kind: 'prompt', label: '提示词', stage: 'assemble', atMs: 3200 },
    ],
    edges: [
      { id: 'x1', from: 'q', to: 'e1', stage: 'expand', atMs: 700 },
      { id: 'x2', from: 'q', to: 'e2', stage: 'expand', atMs: 800 },
      { id: 'x3', from: 'q', to: 'v1', stage: 'expand', atMs: 900, blocked: { reason: 'vault', label: '保险箱' } },
      { id: 'x4', from: 'q', to: 'd1', stage: 'expand', atMs: 1000 },
      { id: 'x5', from: 'e1', to: 'g1', stage: 'guard', atMs: 1500 },
      { id: 'x6', from: 's1', to: 'a1', stage: 'assemble', atMs: 3100, blocked: { reason: 'self_terminal', label: '自我笔记不进回答' } },
      { id: 'x7', from: 'e1', to: 'a1', stage: 'assemble', atMs: 3200 },
      { id: 'x8', from: 'e2', to: 'a1', stage: 'assemble', atMs: 3250 },
    ],
    events: [
      { atMs: 100, stage: 'origin', type: 'node', label: '收到问题', nodeId: 'q' },
      { atMs: 700, stage: 'expand', type: 'edge', label: '扩散到「组会」', edgeId: 'x1' },
      { atMs: 900, stage: 'expand', type: 'block', label: '保险箱拦截', edgeId: 'x3' },
      { atMs: 1600, stage: 'guard', type: 'node', label: '自我泳道记下一条笔记', nodeId: 's1' },
      { atMs: 2400, stage: 'sieve', type: 'jev', label: 'JEV 筛选：留 1，待定 1，弃 1' },
      { atMs: 3200, stage: 'assemble', type: 'assemble', label: '装配提示词' },
    ],
    assembly: {
      segments: [
        { id: 'b1', label: 'BP1 (System+Tools)', bp: 'bp1', bytes: 4000 },
        { id: 'b2', label: 'BP2 (Static)', bp: 'bp2', bytes: 3000 },
        { id: 'b3', label: 'BP3 (History)', bp: 'bp3', bytes: 2000 },
        { id: 't', label: 'Tail', bp: 'tail', bytes: 1000 },
      ],
      commonPrefixBytes: 7000,
    },
    privacyBlocks: [{ edgeId: 'x3', nodeId: 'v1', reason: 'vault', label: '保险箱' }],
    selfNotes: [{ id: 'n1', atMs: 1600, text: '自我泳道笔记不进入回答', terminal: true }],
    jevDecisions: [
      { nodeId: 'e1', verdict: 'keep', reason: '和问题直接相关' },
      { nodeId: 'e2', verdict: 'open', reason: '时间待确认' },
      { nodeId: 'd1', verdict: 'dropped', reason: '已过时' },
    ],
    cacheXRay: null,
    coverage: { complete: true },
  }
}

const rounds = [1, 2, 3].map((round) => ({
  round, toolsOffered: round < 3, movingBreakpoint: round > 1, inputTokens: round * 1000,
  cachedInputTokens: round > 1 ? 1600 : 0, cacheWriteTokens: 100, outputTokens: 55, costUsd: 0.004,
}))
const calls = [
  { round: 1, tool: 'archivist_search_memories', role: 'archivist', count: 2, durationMs: 31, reason: '核对安排', summary: '找到两条记录' },
  { round: 2, tool: 'scout_check_gmail', role: 'scout', count: 0, durationMs: 42, error: 'read_failed', errorDetail: '示例读取错误' },
]

export function roundPayload(legacy = false) {
  return {
    modelInput: '身份与角色锚点\n示例\n本对话历史：\n约定时间\n本次请求：\n下周的安排',
    requestMeta: {
      roundUsages: rounds, toolTraces: calls,
      roundTranscripts: legacy ? undefined : rounds.map((r, i) => ({
        ...r, appendedBytes: i * 480, durationMs: 260, synthesisRetry: i === 2,
        assistantText: ['先查已有记录', '再核对邮件', '最终答复示例'][i],
        toolCalls: i === 2 ? [] : [{
          ...calls[i], arguments: '{  "query": "会议" }', output: i ? '读取失败' : '唯一回传标记\n' + 'x'.repeat(380),
          outputBytes: 480, truncated: !i,
        }],
      })),
    },
  }
}

export function roundReplay() {
  const base = replayBundle()
  const turns = rounds.map((r, i) => ({
    ...r, durationMs: 260, appendedBytes: i * 480, toolCount: i === 2 ? 0 : 1,
    tools: i === 2 ? [] : [{ tool: calls[i].tool, role: calls[i].role, count: calls[i].count,
      durationMs: calls[i].durationMs, outputBytes: 480, error: i === 1 }],
  }))
  const edges = [
    ['tail', 'round-1', 'round'], ['round-1', 'tool-1-1', 'tool'], ['tool-1-1', 'round-2', 'append'],
    ['round-2', 'tool-2-1', 'tool'], ['tool-2-1', 'round-3', 'append'],
  ].map(([from, to, via], i) => ({ from, to, via, id: 'flight-' + i }))
  return {
    ...base, rounds: turns,
    stages: [...base.stages, { id: 'rounds', label: '多轮查证', startMs: 3800, endMs: 6800 }],
    nodes: [
      ...base.nodes, { id: 'tail', stage: 'assemble', kind: 'segment', label: 'Tail 本轮动态', atMs: 3550 },
      ...turns.flatMap((r, i) => [
        { id: 'round-' + r.round, stage: 'rounds', kind: 'round', label: `第 ${r.round} 轮 · ${['决策', '追加查证', '收口定稿'][i]}`,
          attrs: { round: r.round, movingBreakpoint: Number(r.movingBreakpoint) } },
        ...r.tools.map((t) => ({ id: `tool-${r.round}-1`, stage: 'rounds', kind: 'tool', label: i ? '查邮件 · 失败' : '查档案 · 2 条',
          attrs: { round: r.round, count: t.count, durationMs: t.durationMs, outputBytes: t.outputBytes, error: Number(t.error) } })),
      ]),
    ],
    edges: [...base.edges, ...edges],
    events: [...base.events, ...edges.flatMap((e, i) => [
      { t: 3800 + 600 * i, kind: 'edge_run', edgeId: e.id },
      { t: 4100 + 600 * i, kind: 'node_on', nodeId: e.to },
    ])],
  }
}
