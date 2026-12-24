import { expect, test, type Page } from '@playwright/test'
import { completeReplay } from '../src/components/observe/replay/completeReplay'
import { currentContext } from '../src/components/observe/replay/contextTimeline'
import { delivered, inputState } from '../src/components/observe/replay/delivery'
import { redactReplay } from '../src/components/observe/replay/exportReplay'
import { deriveFrame } from '../src/components/observe/replay/replayFrame'
import { parseReplayBundle } from '../src/components/observe/replay/types'
import { replayBundle, roundReplay } from './support/observe-replay'
import { mockTrace, USAGE_ID } from './support/observe-trace'

const privateTitle = '私人日程'
const privatePreview = '私人测试预览 · 茶歇安排'
const privateOriginal = '此处为私人日程的合成原文'
const protectedTitle = '保险箱不可外发文字'
const ownerNote = '通知的签发时间较晚'
const personalKey = 'abd0'.repeat(8)

function receipt() {
  const b = roundReplay()
  const visible = { source: 'reference', status: 'visible', drawer: 'work' }
  const ordinary = { action: 'admit', role: 'main', round: 1 }
  return {
    ...b,
    summary: { ...b.summary, status: 'returned' },
    nodes: [
      ...b.nodes,
      { id: 'M1', kind: 'memory', alias: 'M1', stage: 'sieve', label: '变更通知', atMs: 2400 },
      { id: 'M2', kind: 'memory', alias: 'M2', stage: 'sieve', label: '过期邀请', atMs: 2670 },
      { id: 'personal', kind: 'memory', stage: 'expand', label: privateTitle, atMs: 1100, drawer: 'private' },
      {
        id: 'diary',
        stage: 'rounds',
        kind: 'note',
        lane: 'self',
        label: '本轮日记',
        atMs: 4300,
        attrs: { round: 1, fromTool: 1, hitsKnown: 1, hits: 1 },
      },
    ],
    edges: b.edges.map((e) =>
      e.id === 'x1'
        ? { ...e, basis: 'recorded', via: 'vector' }
        : ['x2', 'x4'].includes(e.id)
          ? { ...e, basis: 'recorded', from: 'e1', via: 'hop' }
          : { ...e, basis: e.id.startsWith('flight-') ? 'recorded' : 'logical' },
    ),
    events: [
      ...b.events,
      { stage: 'sieve', type: 'sieve', nodeId: 'M1', atMs: 2550 },
      { stage: 'sieve', type: 'sieve', nodeId: 'M2', atMs: 2760 },
      { stage: 'assemble', type: 'assemble', nodeId: 'M1', atMs: 3740 },
    ],
    jevDecisions: [
      { nodeId: 'M1', refNodeId: 'e2', segmentId: 't', verdict: 'open' },
      { nodeId: 'M2', refNodeId: 'd1', verdict: 'dropped' },
    ],
    memoryDetails: [
      { ...visible, id: 'memory-1', nodeId: 'e1', via: 'vector', inputSegmentId: 't', inputForm: 'summary' },
      {
        ...visible,
        id: 'memory-2',
        nodeId: 'e2',
        alias: 'M1',
        decision: 'open',
        inputSegmentId: 't',
        inputForm: 'source',
      },
      { ...visible, id: 'memory-3', nodeId: 'd1', alias: 'M2', decision: 'dropped' },
      {
        ...visible,
        id: 'memory-4',
        nodeId: 'personal',
        drawer: 'private',
        kind: 'summary',
        label: privateTitle,
        preview: privatePreview,
        detailKey: personalKey,
        inputSegmentId: 'b2',
      },
      { ...visible, id: 'memory-5', label: '会议附件', kind: 'claim' },
      { ...visible, id: 'memory-6', label: '外部资料', kind: 'source' },
      {
        id: 'memory-7',
        source: 'reference',
        drawer: 'vault',
        status: 'unavailable',
        label: protectedTitle,
        preview: protectedTitle,
      },
      { ...visible, id: 'memory-8', source: 'tool', label: '改期邮件' },
      { id: 'memory-9', source: 'reference', drawer: 'system_self', status: 'unavailable' },
      { ...visible, id: 'memory-10', label: '演示文稿' },
    ],
    rounds: b.rounds.map((r) => ({
      ...r,
      tools: r.tools.map((t) => ({ ...t, memoryIds: r.round === 1 ? ['memory-8'] : [] })),
    })),
    contextEvents: [
      { ...ordinary, seq: 1, memoryId: 'memory-1', source: 'vector_seed', layer: 'L4a' },
      { ...ordinary, seq: 2, memoryId: 'memory-2', source: 'graph_hop', parentId: 'memory-1', layer: 'L4a' },
      { ...ordinary, seq: 3, memoryId: 'memory-3', source: 'graph_hop', parentId: 'memory-1' },
      { ...ordinary, seq: 4, memoryId: 'memory-4', source: 'summary_anchor', layer: 'BP2', drawer: 'private' },
      { ...ordinary, seq: 5, memoryId: 'memory-5', source: 'graph_hop', parentId: 'memory-1', layer: 'L4b' },
      { ...ordinary, seq: 6, memoryId: 'memory-10', source: 'retrieval', layer: 'L4a' },
      { seq: 7, memoryId: 'memory-6', action: 'block', actor: 'privacy_guard', reason: 'mcp_denied' },
      {
        seq: 8,
        memoryId: 'memory-7',
        action: 'block',
        actor: 'privacy_guard',
        drawer: 'vault',
        reason: 'vault_blocked',
        note: protectedTitle,
      },
      {
        seq: 9,
        memoryId: 'memory-2',
        action: 'upgrade',
        source: 'jev_open',
        layer: 'L4b',
        role: 'reader',
        note: ownerNote,
      },
      { seq: 10, memoryId: 'memory-3', action: 'evict', reason: 'outdated', actor: 'jev_sieve' },
      { seq: 11, memoryId: 'memory-5', action: 'evict', reason: 'over_budget', actor: 'budget_trim' },
      {
        seq: 12,
        memoryId: 'memory-9',
        source: 'self_leaf',
        drawer: 'system_self',
        action: 'admit',
        role: 'self',
        round: 1,
        toolIndex: 2,
      },
      {
        seq: 13,
        memoryId: 'memory-8',
        source: 'agent_probe',
        action: 'admit',
        role: 'archivist',
        round: 1,
        toolIndex: 1,
      },
      {
        seq: 14,
        memoryId: 'memory-1',
        action: 'evict',
        actor: 'budget_trim',
        reason: 'duplicate',
        round: 1,
        toolIndex: 1,
        retained: true,
      },
    ],
  }
}

function read(raw: unknown, owner = true) {
  const parsed = parseReplayBundle(raw, owner)
  if (!parsed.ok) throw Error(parsed.error)
  return parsed.bundle
}

test('context transitions respect the cursor, retained copies and real input evidence', () => {
  const b = completeReplay(read(receipt()))
  const node = (id: string) => b.nodes.find((n) => n.memoryId === id)!
  const at = (id: string, t: number) => currentContext(node(id), deriveFrame(b, t))
  expect(at('memory-2', 2549)?.action).toBe('admit')
  expect(at('memory-2', 2550)).toMatchObject({ action: 'upgrade', layer: 'L4b', note: ownerNote })
  expect(at('memory-3', 2760)?.retained).toBeUndefined()
  expect(at('memory-5', 2999)?.action).toBe('admit')
  expect(at('memory-5', 3799)?.action).toBe('evict')
  expect(delivered(b, deriveFrame(b, 3739), node('memory-2'))).toBeUndefined()
  expect(delivered(b, deriveFrame(b, 3740), node('memory-2'))?.layer).toBe('L4b')
  expect(at('memory-1', 4699)?.action).toBe('admit')
  expect(at('memory-1', 4700)?.retained).toBe(true)
  const end = deriveFrame(b, 6800)
  expect(delivered(b, end, node('memory-1'))?.layer).toBe('L4a')
  expect(inputState(b, end, node('memory-5'), 'memory-5')).toBe('dropped')
  expect(inputState(b, end, node('memory-10'), 'memory-10')).toBe('unknown')
  expect(currentContext(b.nodes.find((n) => n.id === 'diary')!, end)?.source).toBe('self_leaf')
  expect(b.nodes.some((n) => n.memoryId === 'memory-9' || n.memoryId === 'memory-7')).toBe(false)
})

test('JEV can remove a candidate while an independent BP2 receipt confirms a surviving copy', () => {
  const source = receipt()
  const contextEvents = source.contextEvents.map((e) => (e.seq === 10 ? { ...e, retained: true } : e))
  for (const anchored of [false, true]) {
    const memoryDetails = source.memoryDetails.map((d) =>
      d.id === 'memory-3' && anchored ? { ...d, inputSegmentId: 'b2' } : d,
    )
    const b = completeReplay(read({ ...source, contextEvents, memoryDetails }))
    const n = b.nodes.find((n) => n.id === 'd1')!
    expect(inputState(b, deriveFrame(b, 2760), n, 'M2')).toBe('pending')
    const end = deriveFrame(b, 6800)
    expect(inputState(b, end, n, 'M2')).toBe(anchored ? 'sent' : 'unknown')
    expect(delivered(b, end, n)?.layer).toBe(anchored ? 'BP2' : undefined)
  }
})

test('portable ledger keeps local links and placement evidence without granting access to owner content', () => {
  const sample = receipt()
  const online = read(sample)
  expect(JSON.stringify(online)).not.toContain(protectedTitle)
  for (const source of [online, completeReplay(online)]) {
    const portable = redactReplay(source)
    for (const secret of [
      privateTitle,
      privatePreview,
      ownerNote,
      personalKey,
      protectedTitle,
      'preview',
      'graphKey',
      'detailKey',
      '"note":',
    ])
      expect(JSON.stringify(portable)).not.toContain(secret)
    expect(portable.contextEvents).toHaveLength(14)
    expect(portable.query).toMatchObject({ text: '', redacted: true })
    expect(JSON.stringify(portable)).not.toContain('下周的安排')
    expect(portable.rounds![0].tools[0].memoryIds).toEqual(['memory-8'])
    const offline = completeReplay(read(portable, false))
    const personal = offline.nodes.find((n) => n.id === 'personal')!
    expect(personal.ownerVisible).not.toBe(true)
    expect(personal.label).toContain('脱敏')
    expect(delivered(offline, deriveFrame(offline, 6800), personal)?.layer).toBe('BP2')
  }
  const malicious = read(sample, false)
  expect(malicious.memoryDetails?.find((m) => m.id === 'memory-4')).not.toHaveProperty('detailKey')
  expect(malicious.contextEvents?.some((e) => e.note)).toBe(false)
  expect(JSON.stringify(malicious)).not.toContain(privatePreview)
})

async function open(page: Page) {
  await mockTrace(page, { replay: 0, xray: [], all: [] })
  const requests: unknown[] = []
  await page.route('**/v1/workspace/usage/calls/*/replay*', (route) => route.fulfill({ json: receipt() }))
  await page.route('**/v1/workspace/usage/calls/*/replay/memory', (route) => {
    requests.push(route.request().postDataJSON())
    return route.fulfill({ json: { kind: 'summary', version: 1, drawer: 'private', text: privateOriginal } })
  })
  await page.goto('/observe/trace/' + USAGE_ID + '?tab=replay&replayView=map')
  const stage = page.getByRole('region', { name: /慢动作回放/ })
  await stage.getByRole('slider', { name: '回放进度' }).press('End')
  await expect(stage.locator('.sn-cell.hub')).toBeVisible()
  return { stage, requests }
}

test('one map shows available details immediately and keeps stations stable when rewound', async ({ page }) => {
  const { stage } = await open(page)
  const cell = (id: string) => stage.locator('.sn-cell[data-spot="' + id + '"]')
  const chapter = stage.getByRole('list', { name: '回放章节' })
  const before = await cell('e2').getAttribute('transform')
  await expect(stage.getByRole('group', { name: '图中信息量' })).toHaveCount(0)
  await expect(stage.getByRole('button', { name: /^(简洁|详细)$/ })).toHaveCount(0)
  await expect(stage.getByRole('button', { name: '放大画布' })).toBeVisible()
  await expect(stage.getByRole('button', { name: '重置视图' })).toBeVisible()
  await expect(cell('e2').locator('.sn-extra')).toBeVisible()
  await expect(cell('e2')).toContainText('L4b')
  await expect(cell('e1')).toContainText('L4a')
  await expect(cell('personal')).toContainText('BP2')
  const summary = cell('personal').locator('.sn-orb')
  const delivery = stage.locator('.sn-axon[data-route=assemble][data-from=personal] .sn-wire')
  const cyan = await summary.evaluate((el) => getComputedStyle(el).fill)
  await expect(delivery).toHaveCSS('stroke', cyan)
  const shades = await stage.locator('.sn-axon[data-route=assemble] .sn-wire').evaluateAll((lines) =>
    new Set(lines.map((line) => getComputedStyle(line).stroke)).size,
  )
  expect(shades).toBe(3)
  for (const [id, reason] of [
    ['d1', '记忆过时'],
    ['memory-5', '超预算'],
    ['memory-6', 'MCP 权限不足'],
  ]) {
    await expect(cell(id)).toContainText(reason)
    await expect(cell(id).locator('rect.sn-orb')).toHaveAttribute('transform', 'rotate(45)')
    await expect(cell(id).locator('.sn-admitted-ring')).toHaveCount(0)
  }
  await expect(cell('memory-10')).toHaveAttribute('data-route', 'reference')
  await expect(cell('memory-10')).toContainText('未确认')
  await expect(stage.locator('.sn-cell.block')).toHaveCount(1)
  await expect(stage.locator('.sn-admitted-ring')).toHaveCount(3)
  await expect(cell('e2').locator('.sn-extra')).toContainText('翻阅原文')
  await expect(cell('memory-8').locator('.sn-extra')).toContainText('档案员')
  await expect(stage.locator('.sn-axon[data-route=append]')).toHaveCount(2)
  await cell('e2').locator('[data-node-id=e2]').click()
  const panel = stage.getByRole('complementary', { name: '节点详情' })
  await expect(panel).toContainText(ownerNote)
  await expect(panel).toContainText('来自「组会」')
  await page.keyboard.press('Escape')
  await chapter.getByRole('button', { name: /^隐私/ }).click()
  await expect(cell('e2')).toHaveAttribute('transform', before!)
  await expect(cell('e2')).toHaveAttribute('data-context-action', 'admit')
  await expect(stage.locator('.sn-admitted-ring, .sn-axon[data-route=assemble]')).toHaveCount(0)
  await expect(stage.locator('.sn-field')).not.toContainText(/记忆过时|超预算|翻阅原文/)
  await chapter.getByRole('button', { name: /^筛选/ }).click()
  await expect(cell('e2')).toHaveAttribute('data-context-action', 'upgrade')
  await expect(cell('d1')).toContainText('记忆过时')
  await expect(cell('memory-5')).not.toContainText('超预算')
})

test('an online private memory opens explicitly and remains distinct from an actual vault block', async ({ page }) => {
  const { stage, requests } = await open(page)
  const personal = stage.locator('.sn-cell.memory[data-spot=personal]')
  await expect(personal).toContainText(privateTitle)
  await expect(personal).toHaveAttribute('data-delivery', 'sent')
  await expect(personal.locator('svg.lucide-lock-keyhole')).toHaveCount(0)
  await personal.locator('[data-node-id=personal]').click()
  const panel = stage.getByRole('complementary', { name: '节点详情' })
  await expect(panel).toContainText(privatePreview)
  expect(requests).toHaveLength(0)
  await panel.getByRole('button', { name: '查看原文' }).click()
  await expect(panel).toContainText(privateOriginal)
  expect(requests).toEqual([{ detailKey: personalKey, reveal: true }])
  const pending = page.waitForEvent('download')
  await stage.getByTitle('导出脱敏 JSON').click()
  const chunks: Buffer[] = []
  for await (const chunk of await (await pending).createReadStream()) chunks.push(chunk)
  const body = Buffer.concat(chunks).toString('utf8')
  expect(JSON.parse(body).contextEvents).toHaveLength(14)
  for (const text of [privateTitle, privatePreview, privateOriginal, protectedTitle, personalKey, ownerNote])
    expect(body).not.toContain(text)
  await page.keyboard.press('Escape')
  await stage.getByTitle('加载离线 JSON').click()
  await page.getByLabel('粘贴回放 JSON').fill(body)
  await page.getByRole('button', { name: '载入', exact: true }).click()
  await expect(personal).toContainText('脱敏')
  await personal.locator('[data-node-id=personal]').click()
  await expect(panel).not.toContainText(privateOriginal)
  await expect(panel.getByRole('button', { name: '查看原文' })).toHaveCount(0)
  expect(requests).toHaveLength(1)
})

test('a dense overview keeps every station and receipt selectable while progressively revealing full labels', async ({
  page,
}) => {
  await page.setViewportSize({ width: 1500, height: 880 })
  const base = replayBundle()
  // Directory entities and dependencies have a role but no placement. Only
  // the last 50 items carry an actual BP2 or Tail receipt.
  const memoryDetails = Array.from({ length: 165 }, (_, i) => ({
    id: 'memory-' + (i + 1),
    label: '合成记录 ' + String(i + 1).padStart(3, '0'),
    source: i < 28 ? 'plan' : 'reference',
    status: 'visible',
    reviewPath: i < 28 ? 'plan' : i < 71 ? 'anchor' : 'direct',
    ...(i >= 115 ? { inputSegmentId: i < 140 ? 't' : 'b2' } : {}),
    ...(i >= 151 ? { drawer: 'private', detailKey: 'a'.repeat(32) } : {}),
  }))
  const contextEvents = memoryDetails.map((m, i) => ({
    seq: i + 1,
    memoryId: m.id,
    action: 'admit',
    layer: i < 140 ? 'L4b' : 'BP2',
    source: i < 28 ? 'plan_entity' : i < 71 ? 'context_dependency' : 'retrieval',
    ...(i >= 28 && i < 71 ? { parentId: 'memory-1' } : {}),
  }))
  const raw = {
    ...base,
    nodes: base.nodes.filter((n) => n.stage === 'origin' || n.stage === 'assemble'),
    edges: [],
    events: [],
    privacyBlocks: [],
    selfNotes: [],
    jevDecisions: [],
    coverage: { partial: true, gaps: ['no_baseline', 'node_limit'] },
    memoryDetails,
    contextEvents,
  }
  await mockTrace(page, { replay: 0, xray: [], all: [] })
  await page.route('**/v1/workspace/usage/calls/*/replay?graph=1', (r) => r.fulfill({ json: raw }))
  await page.goto('/observe/trace/' + USAGE_ID + '?tab=replay&replayView=map')
  const stage = page.getByRole('region', { name: /慢动作回放/ })
  await stage.getByRole('slider', { name: '回放进度' }).press('End')
  const cells = stage.locator('.sn-cell.memory')
  const titles = cells.locator('.sn-title')
  await expect(cells).toHaveCount(165)
  await expect(cells.locator('.sn-admitted-ring')).toHaveCount(50)
  await expect(stage.locator('.sn-axon[data-route=assemble]')).toHaveCount(50)
  await expect(stage.locator('[data-context-source=plan_entity]')).toHaveCount(28)
  await expect(stage.locator('[data-context-source=context_dependency]')).toHaveCount(43)
  await expect(
    stage.locator(
      '[data-context-source=plan_entity] .sn-admitted-ring, [data-context-source=context_dependency] .sn-admitted-ring',
    ),
  ).toHaveCount(0)
  await expect(stage.locator('.sn-axon[data-route=hop]')).toHaveCount(0)
  await expect(stage.locator('.rp-data')).toContainText('无缓存基线')
  expect(await titles.count()).toBeGreaterThan(0)
  expect(await titles.count()).toBeLessThan(40)
  const id = await stage
    .locator('.sn-cell.memory[data-delivery=sent]:not(:has(.sn-title))')
    .first()
    .getAttribute('data-spot')
  const target = stage.locator('.sn-cell.memory[data-spot="' + id + '"]')
  await target.locator('[data-node-id]').first().hover()
  await expect(target.locator('.sn-title')).toBeVisible()
  await expect(target.locator('.sn-extra')).toBeVisible()
  await expect(stage.getByRole('button', { name: /^(简洁|详细)$/ })).toHaveCount(0)
  await stage.getByRole('button', { name: '放大看标签' }).click()
  await expect(titles).toHaveCount(165)
  await stage.getByRole('button', { name: '回到全图' }).click()
  await expect(stage.locator('.sn-field')).toHaveAttribute('data-overview', 'true')
  await stage.getByRole('textbox', { name: '图内定位记忆' }).fill('合成记录 071')
  await expect(stage.locator('[data-found=true] .sn-title')).toBeInViewport()
  await expect(cells).toHaveCount(165)
})
