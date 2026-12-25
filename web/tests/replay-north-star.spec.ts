import { expect, test } from '@playwright/test'
import { roundReplay } from './support/observe-replay'
import { CALL_ID, cacheReport, mockApi, payload, USAGE_ID, usageCall } from './support/observe-trace'

test('Observe v4 defaults to North Star flow, toggles cleanly to star map, and fits 390px mobile', async ({ page }) => {
  await mockApi(page, (p, route, url) => {
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}`) return route.fulfill({ json: usageCall })
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}/trace`) {
      return route.fulfill({ json: { call: usageCall, invocation: null, chain: [], planGroups: [], turn: null, run: null, actions: [] } })
    }
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}/replay`) return route.fulfill({ json: roundReplay() })
    if (p === `/v1/workspace/model-calls/${CALL_ID}/payload`) return route.fulfill({ json: payload })
    if (p === `/v1/workspace/model-calls/${CALL_ID}/cache-xray`) {
      return route.fulfill({ json: cacheReport(url.searchParams.get('compareTo')) })
    }
    return undefined
  })
  await page.goto(`/observe/trace/${USAGE_ID}?tab=replay`)

  const stage = page.getByRole('region', { name: /慢动作回放/ })
  await expect(stage).toBeVisible()

  // Default mode is North Star Architecture Flow
  const flowBtn = stage.getByRole('button', { name: '架构流', exact: true })
  const mapBtn = stage.getByRole('button', { name: '星图', exact: true })
  await expect(flowBtn).toHaveAttribute('aria-pressed', 'true')
  await expect(mapBtn).toHaveAttribute('aria-pressed', 'false')

  const flow = stage.getByRole('region', { name: '记忆检索与多轮推理北极星视图' })
  await expect(flow).toBeVisible()
  await expect(flow.getByText('混合检索')).toBeVisible()
  await expect(flow.getByText('图谱联想')).toBeVisible()
  await expect(flow.getByText('JEV 筛选')).toBeVisible()
  await expect(flow.getByText('首轮推理')).toBeVisible()
  await expect(flow.getByText('最终答案')).toBeVisible()
  expect(await flow.locator('.ns-round-card').count()).toBeGreaterThanOrEqual(1)
  expect(await flow.locator('.ns-wire path').count()).toBeGreaterThanOrEqual(10)

  // Every major card on the North Star flow opens a real inspector or detail drawer
  for (const anchor of ['question', 'retrieval', 'graph', 'jev', 'prefix-dir', 'prefix-ctx', 'prefix-prompt', 'self', 'r1-infer', 'final']) {
    const target = flow.locator(`[data-ns-anchor="${anchor}"]`)
    const btn = (await target.evaluate((el) => el.tagName === 'BUTTON'))
      ? target
      : target.locator('button').first()
    await expect(btn).toBeVisible()
    await btn.click()
    await expect(stage.locator('.rp-inspector')).toBeVisible()
    if (anchor === 'prefix-dir') {
      await expect(stage.locator('.rp-inspector')).toContainText('目录与摘要 · BP2')
    } else if (anchor === 'prefix-ctx') {
      await expect(stage.locator('.rp-inspector')).toContainText('对话历史 · BP3')
    } else if (anchor === 'prefix-prompt') {
      await expect(stage.locator('.rp-inspector')).toContainText('系统提示词 · BP1')
    }
    await page.keyboard.press('Escape')
  }

  // Tool cards and final answer card use clean 1px hairline borders (no thick colored left stripes)
  const toolBorderLeft = await flow.locator('.ns-tool-card').first().evaluate((el) => getComputedStyle(el).borderLeftWidth)
  const finalBorderLeft = await flow.locator('.ns-final-pill').evaluate((el) => getComputedStyle(el).borderLeftWidth)
  expect(toolBorderLeft).toBe('1px')
  expect(finalBorderLeft).toBe('1px')

  // Round 1 tools are clearly distinguished from Round 2+ inference
  await expect(flow.locator('.ns-round-card').first()).toContainText('R1 工具')
  await expect(flow.locator('.ns-round-card').first()).toContainText('首轮派出的查证工具')

  // Round card header (including synthesis-only last round) opens details
  const roundHeaders = flow.locator('.ns-round-head-btn')
  expect(await roundHeaders.count()).toBeGreaterThanOrEqual(2)
  await roundHeaders.last().click()
  await expect(stage.locator('.rp-inspector')).toBeVisible()
  await page.keyboard.press('Escape')

  // Clicking a retrieval chip opens ReplayInspector
  const chip = flow.locator('.ns-num-chip').first()
  await expect(chip).toBeVisible()
  await chip.click()
  await expect(stage.locator('.rp-inspector')).toBeVisible()
  await page.keyboard.press('Escape')

  // Switching to legacy star map works and switches back cleanly
  await mapBtn.click()
  await expect(mapBtn).toHaveAttribute('aria-pressed', 'true')
  await expect(stage.getByRole('group', { name: '记忆星图' })).toBeVisible()

  await flowBtn.click()
  await expect(flow).toBeVisible()

  // Mobile 390px zero horizontal overflow check
  await page.setViewportSize({ width: 390, height: 844 })
  await expect(flow).toBeVisible()
  const overflow = await flow.evaluate((el) => {
    const scroll = el.querySelector('.ns-scroll')
    return scroll ? scroll.scrollWidth - scroll.clientWidth : 0
  })
  expect(overflow).toBeLessThanOrEqual(1)
})

test('Observe v4 North Star counts alias-keyed JEV decisions, excludes static BP2 refs from recall, and shows online tool sources', async ({
  page,
}) => {
  const base = roundReplay()
  // Mirror real production replay bundles: alias-keyed JEV decisions (no refNodeId), static L1/L2a references, and 0 graph_hop
  const liveLike = {
    ...base,
    rounds: base.rounds?.map((r, idx) =>
      idx === 0
        ? {
            ...r,
            tools: r.tools.map((t, ti) => (ti === 0 ? { ...t, tool: 'scout_web_search' } : t)),
          }
        : r,
    ),
    nodes: [
      ...base.nodes,
      { id: 'ref-l1', kind: 'claim', label: '长期规则 L1', stage: 'expand', lane: 'main', atMs: 120, memorySource: 'reference', reviewPath: 'stable' },
      { id: 'ref-l2', kind: 'claim', label: '交接规则 L2a', stage: 'expand', lane: 'main', atMs: 130, memorySource: 'reference', reviewPath: 'handover' },
      { id: 'S28652', kind: 'source', label: '原文候选 S28652', alias: 'S28652', stage: 'sieve', lane: 'main', atMs: 420, memorySource: 'candidate' },
      { id: 'M10240', kind: 'claim', label: '记忆候选 M10240', alias: 'M10240', stage: 'sieve', lane: 'main', atMs: 430, memorySource: 'candidate' },
      { id: 'M10241', kind: 'claim', label: '筛除候选 M10241', alias: 'M10241', stage: 'sieve', lane: 'main', atMs: 440, memorySource: 'candidate' },
    ],
    jevDecisions: [
      { nodeId: 'S28652', verdict: 'open', reason: '需要查看原文' },
      { nodeId: 'M10240', verdict: 'keep', reason: '直接相关' },
      { nodeId: 'M10241', verdict: 'dropped', reason: '无关' },
    ],
    contextEvents: [
      { seq: 1, stage: 'recall', source: 'vector_seed', memoryId: 'S28652', target: 'l4' },
    ],
  }
  const livePayload = {
    ...payload,
    requestMeta: {
      ...(payload.requestMeta ?? {}),
      roundTranscripts: [
        {
          round: 1,
          toolCalls: [
            {
              tool: 'scout_web_search',
              role: 'scout',
              query: 'multimodal benchmark 2026',
              arguments: '{"query":"multimodal benchmark 2026"}',
              output: '{"results":[{"title":"Benchmarks 2026","url":"https://example.org/benchmarks-2026"}]}',
            },
          ],
        },
      ],
    },
  }
  await mockApi(page, (p, route, url) => {
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}`) return route.fulfill({ json: usageCall })
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}/trace`) {
      return route.fulfill({
        json: {
          call: { ...usageCall, purpose: 'secretary' },
          invocation: null,
          chain: [],
          planGroups: [],
          turn: { id: usageCall.turnId, question: base.query.text, answer: '这是来自真实在线对话的完整回答内容。' },
          run: null,
          actions: [],
        },
      })
    }
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}/replay`) return route.fulfill({ json: liveLike })
    if (p === `/v1/workspace/model-calls/${CALL_ID}/payload`) return route.fulfill({ json: livePayload })
    if (p === `/v1/workspace/model-calls/${CALL_ID}/cache-xray`) {
      return route.fulfill({ json: cacheReport(url.searchParams.get('compareTo')) })
    }
    return undefined
  })

  await page.goto(`/observe/trace/${USAGE_ID}?tab=replay`)
  const flow = page.getByRole('region', { name: '记忆检索与多轮推理北极星视图' })
  await expect(flow).toBeVisible()

  // JEV card must reflect real alias-keyed counts (1 keep, 1 open, 1 dropped) and 6-char permanent pointer IDs
  const jevCard = flow.locator('[data-ns-anchor="jev"]')
  await expect(jevCard).toContainText('审阅 3 条')
  await expect(jevCard).toContainText('保留 1')
  await expect(jevCard).toContainText('调原文 1')
  await expect(jevCard).toContainText('筛除 1')
  await expect(jevCard).toContainText('S28652')
  await expect(jevCard).toContainText('M10240')

  // Graph card must honestly say 0 hops when contextEvents has no graph_hop
  await expect(flow.locator('[data-ns-anchor="graph"]')).toContainText('本轮无多跳扩展')

  // Final answer preview must appear for purpose === 'secretary'
  await expect(flow.locator('[data-ns-anchor="final"]')).toContainText('这是来自真实在线对话的完整回答内容')

  // Clicking first tool card must show online query & clickable URL source from roundTranscripts
  await flow.locator('.ns-tool-card').first().click()
  const inspector = page.locator('.rp-inspector')
  await expect(inspector).toBeVisible()
  await expect(inspector).toContainText('multimodal benchmark 2026')
  const sourceLink = inspector.locator('a[href="https://example.org/benchmarks-2026"]')
  await expect(sourceLink).toBeVisible()
})

test('Observe v4 separates pre-JEV budget_trim exclusions from unconfirmed alarms and clarifies retrieval subsets', async ({
  page,
}) => {
  const base = roundReplay()
  const baseNodes = base.nodes.filter((n) => n.stage !== 'expand' && n.stage !== 'sieve' && n.stage !== 'guard')
  const extraNodes = [
    { id: 'n-vec', kind: 'claim', label: '向量命中记忆', alias: 'M100', stage: 'expand', lane: 'main', atMs: 110 },
    { id: 'n-hop', kind: 'claim', label: '图谱关联记忆', alias: 'M101', stage: 'expand', lane: 'main', atMs: 130 },
    { id: 'n-trim-budget', kind: 'source', label: '超预算原文', stage: 'expand', lane: 'main', atMs: 140 },
    { id: 'n-trim-dup', kind: 'source', label: '重复原文', stage: 'expand', lane: 'main', atMs: 150 },
  ]
  const allNodes = [...baseNodes, ...extraNodes]
  const nodeIds = new Set(allNodes.map((n) => n.id))
  const trimmedBundle = {
    ...base,
    nodes: allNodes,
    edges: base.edges.filter((e) => nodeIds.has(e.from) && nodeIds.has(e.to)),
    events: base.events.filter((e) => !e.nodeId || nodeIds.has(e.nodeId)),
    privacyBlocks: [],
    memoryDetails: [
      { id: 'memory-1', nodeId: 'n-vec', source: 'candidate', status: 'visible', kind: 'claim', drawer: 'work', alias: 'M100', decision: 'keep' },
      { id: 'memory-2', nodeId: 'n-hop', source: 'candidate', status: 'visible', kind: 'claim', drawer: 'work', alias: 'M101', decision: 'dropped' },
      { id: 'memory-3', nodeId: 'n-trim-budget', source: 'reference', status: 'visible', kind: 'source', drawer: 'work' },
      { id: 'memory-4', nodeId: 'n-trim-dup', source: 'reference', status: 'visible', kind: 'source', drawer: 'work' },
    ],
    jevDecisions: [
      { nodeId: 'M100', refNodeId: 'n-vec', verdict: 'keep', reason: '核心相关' },
      { nodeId: 'M101', refNodeId: 'n-hop', verdict: 'dropped', reason: '相关性低' },
    ],
    contextEvents: [
      { seq: 1, action: 'admit', memoryId: 'memory-1', source: 'vector_seed', layer: 'L4a', alias: 'M100' },
      { seq: 2, action: 'admit', memoryId: 'memory-2', parentId: 'memory-1', source: 'graph_hop', layer: 'L4a', alias: 'M101' },
      { seq: 3, action: 'admit', memoryId: 'memory-3', source: 'vector_seed', layer: 'L4b' },
      { seq: 4, action: 'evict', memoryId: 'memory-3', actor: 'budget_trim', reason: 'over_budget', layer: 'L4b' },
      { seq: 5, action: 'admit', memoryId: 'memory-4', source: 'retrieval', layer: 'L4b' },
      { seq: 6, action: 'evict', memoryId: 'memory-4', actor: 'budget_trim', reason: 'duplicate', layer: 'L4b' },
    ],
  }
  await mockApi(page, (p, route, url) => {
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}`) return route.fulfill({ json: usageCall })
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}/trace`) {
      return route.fulfill({ json: { call: usageCall, invocation: null, chain: [], planGroups: [], turn: null, run: null, actions: [] } })
    }
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}/replay`) return route.fulfill({ json: trimmedBundle })
    if (p === `/v1/workspace/model-calls/${CALL_ID}/payload`) return route.fulfill({ json: payload })
    if (p === `/v1/workspace/model-calls/${CALL_ID}/cache-xray`) {
      return route.fulfill({ json: cacheReport(url.searchParams.get('compareTo')) })
    }
    return undefined
  })

  await page.goto(`/observe/trace/${USAGE_ID}?tab=replay`)
  const flow = page.getByRole('region', { name: '记忆检索与多轮推理北极星视图' })
  await expect(flow).toBeVisible()

  // Retrieval card explicitly frames vector and graph hops as subsets of total recall
  await expect(flow.locator('[data-ns-anchor="retrieval"]')).toContainText('共召回 4 条（含向量 2 · 图谱跳 1）')
  // JEV card reports pre-JEV trimmed count alongside reviewed count
  await expect(flow.locator('[data-ns-anchor="jev"]')).toContainText('审阅 2 条 · 前置裁剪 2 条')

  // Opening JEV drawer shows exact pre-JEV trim breakdown and NO false unconfirmed alarm
  await flow.locator('[data-ns-anchor="jev"] button').first().click()
  const jevDrawer = page.getByRole('complementary', { name: 'JEV 筛选' })
  await expect(jevDrawer).toBeVisible()
  await expect(jevDrawer).toContainText('前置裁剪 2 条，未进入 JEV 审阅（超预算 1 · 重复 1）')
  await expect(jevDrawer).not.toContainText('没有筛选结论')
  await page.keyboard.press('Escape')

  // Opening retrieval drawer tags each trimmed item with its trim reason
  await flow.locator('[data-ns-anchor="retrieval"]').click()
  const retDrawer = page.getByRole('complementary', { name: '混合检索命中' })
  await expect(retDrawer).toBeVisible()
  await expect(retDrawer).toContainText('其中 2 条在送审前因预算或重复被裁剪')
  await expect(retDrawer).toContainText('前置裁剪 · 超预算')
  await expect(retDrawer).toContainText('前置裁剪 · 重复')
})
