import { expect, test, type Page } from '@playwright/test'
import { toolContext } from '../src/components/observe/replay/signal'
import { roundReplay, SECRET_LABEL } from './support/observe-replay'
import { mockTrace, USAGE_ID } from './support/observe-trace'
import { parseReplayBundle } from '../src/components/observe/replay/types'
import { redactReplay } from '../src/components/observe/replay/exportReplay'
import { deriveFrame } from '../src/components/observe/replay/replayFrame'

function sample() {
  const b = roundReplay()
  const chosen = { id: 'M1', stage: 'sieve', alias: 'M1', kind: 'memory', label: '本周会议', atMs: 2400, sieve: 'keep' }
  return {
    ...b,
    stages: b.stages.map((s) => ({ ...s, timing: 'logical' })),
    nodes: [
      ...b.nodes.map((n) => {
        if (n.id === 'e1') return { ...n, drawer: 'work', alias: 'M1' }
        if (n.id === 'v1') return { ...n, attrs: { recordedCount: 0, currentCount: 1 } }
        return n
      }),
      chosen,
      {
        id: 'diary',
        stage: 'rounds',
        kind: 'note',
        lane: 'self',
        label: '本次日记',
        attrs: { round: 1, fromTool: 1, hitsKnown: 1, hits: 0 },
      },
    ],
    edges: [
      ...b.edges,
      { id: 'alias', from: 'e1', to: 'M1', stage: 'sieve', basis: 'recorded', atMs: 2440 },
      { id: 'appended', from: 'M1', to: 'tail', stage: 'assemble', basis: 'recorded', atMs: 3550 },
    ],
    events: [...b.events, { kind: 'node_on', t: 4310, nodeId: 'diary', stage: 'rounds' }],
    selfNotes: [
      { id: 's1', source: 'related', atMs: 1600 },
      { id: 'diary', source: 'tool', round: 1, hitsKnown: true, hits: 0 },
    ],
    jevDecisions: [
      { alias: 'M1', refNodeId: 'e1', segmentId: 't', decision: 'keep' },
      { nodeId: 'd1', verdict: 'dropped', reason: '已过时' },
    ],
    rounds: b.rounds.map((r) => ({
      ...r,
      tools: r.tools.map((t) => ({ ...t, countKnown: false, outputKnown: false, source: 'trace' })),
    })),
  }
}
async function open(page: Page, replay: unknown = sample()) {
  await mockTrace(page, { replay: 0, xray: [], all: [] })
  await page.route('**/v1/workspace/usage/calls/*/replay*', (r) => r.fulfill({ json: replay }))
  await page.goto('/observe/trace/' + USAGE_ID + '?tab=replay&replayView=map')
  const stage = page.getByRole('region', { name: /慢动作回放/ })
  await expect(stage).toBeVisible()
  return stage
}
test('replay preserves evidence identity, diary timing and redaction through JSON round trips', () => {
  const parsed = parseReplayBundle(sample())
  if (!parsed.ok) throw Error(parsed.error)
  const sanitized = redactReplay(parsed.bundle)
  expect(JSON.stringify(sanitized)).not.toContain(SECRET_LABEL)
  const again = parseReplayBundle(sanitized)
  if (!again.ok) throw Error(again.error)
  const { bundle } = again
  expect(deriveFrame(bundle, 4210).selfNotes.map((n) => n.id)).toEqual(['s1'])
  expect(deriveFrame(bundle, 4310).selfNotes.map((n) => n.id)).toEqual(['s1', 'diary'])
  expect(toolContext(bundle.nodes.find((n) => n.id === 'tool-1-1')!, bundle).kind?.kind).toBe('local')
  expect(toolContext(bundle.nodes.find((n) => n.id === 'tool-2-1')!, bundle).kind?.kind).toBe('external')
  bundle.rounds![0].tools[0].tool = 'archivist_deep_research'
  expect(toolContext(bundle.nodes.find((n) => n.id === 'tool-1-1')!, bundle).kind?.kind).toBe('subagent')
  expect(bundle.nodes.find((n) => n.id === 'v1')?.attrs?.currentCount).toBe(1)
  expect(bundle.jevDecisions[0]).toMatchObject({ nodeId: 'M1', refNodeId: 'e1', segmentId: 't', verdict: 'keep' })
  expect(bundle.edges.find((e) => e.id === 'appended')?.basis).toBe('recorded')
  expect(bundle.rounds?.[0].tools[0]).toMatchObject({ source: 'trace', countKnown: false, outputKnown: false })
})
test('JEV opens the exact work reference and segment, preserves selected focus and links back to the same usage', async ({
  page,
}) => {
  const stage = await open(page)
  await stage.getByRole('button', { name: /JEV/ }).click()
  const list = stage.getByRole('complementary', { name: 'JEV 筛选' })
  await expect(list).toContainText('保留 1 · 调原文 0 · 筛除 1')
  await list.getByRole('button', { name: /本周会议/ }).click()
  const detail = stage.getByRole('complementary', { name: '节点详情' })
  await expect(detail).toContainText('TAIL · Tail · 1000 B')
  await stage.locator('[data-node-id="round-1"]').hover()
  await expect(stage.locator('[data-node-id="e1"]')).toHaveClass(/is-focused/)
  await detail.getByRole('button', { name: /组会 ↗/ }).click()
  await expect(detail.getByRole('link')).toHaveAttribute(
    'href',
    '/library?tab=repo&view=graph&q=' + encodeURIComponent('组会') + '&replayUsageId=' + USAGE_ID,
  )
  await page.keyboard.press('Escape')
  // A restriction imposed at inspection time was not a block in the original call.
  await expect(stage.locator('.sn-cell.block')).toHaveCount(0)
  await stage.locator('[data-node-id="v1"]').click()
  await expect(detail).toContainText('回看时隐藏')
  await expect(detail).not.toContainText('保险箱拦截')
  await expect(stage).not.toContainText(SECRET_LABEL)
})
test('a recorded vault block persists across later stages and vanishes when rewound before its event', async ({ page }) => {
  const source = sample()
  const stage = await open(page, {
    ...source,
    nodes: source.nodes.map(n => n.id === 'v1' ? { ...n, attrs: { recordedCount: 1, currentCount: 0 } } : n),
    edges: source.edges.map(e => e.id === 'x3' ? { ...e, basis: 'recorded' } : e),
    events: source.events.map(e => 'edgeId' in e && e.edgeId === 'x3' ? { ...e, type: 'edge_block' } : e),
  })
  const slider = stage.getByRole('slider', { name: '回放进度' })
  const next = stage.getByRole('button', { name: '下一步', exact: true })
  const block = stage.locator('.sn-cell.block')
  const stop = stage.locator('.sn-axon[data-route="vault"] .sn-wire')
  await slider.press('Home')
  await next.click() // request
  await next.click() // first recall
  await expect(slider).toHaveAttribute('aria-valuenow', '700')
  await expect(block).toHaveCount(0)
  await expect(stop).toHaveCount(0)
  await next.click()
  await expect(slider).toHaveAttribute('aria-valuenow', '900')
  await expect(block).toBeVisible()
  await expect(block).toContainText('保险箱')
  await expect(stop).toBeVisible()
  const location = await block.getAttribute('transform')
  await stage.getByRole('button', { name: '上一步', exact: true }).click()
  await expect(slider).toHaveAttribute('aria-valuenow', '700')
  await expect(block).toHaveCount(0)
  await expect(stop).toHaveCount(0)
  await next.click()
  for (const name of [/^隐私/, /^筛选/, /^送入主脑/, /^第 1 轮/, /^第 3 轮/]) {
    await stage.getByRole('list', { name: '回放章节' }).getByRole('button', { name }).click()
    await expect(block).toBeVisible()
    await expect(stop).toBeVisible()
    expect(await block.getAttribute('transform')).toEqual(location)
    await expect(stage.locator('.sn-cell.memory[data-spot="v1"], [data-rest-id="v1"]')).toHaveCount(0)
    expect(await stage.innerHTML()).not.toContain(SECRET_LABEL)
  }
  await slider.press('Home')
  await expect(block).toHaveCount(0)
  await expect(stop).toHaveCount(0)
})

test('full-screen stepping, scrubbing and self-memory attribution distinguish a tool read from a later association', async ({
  page,
}) => {
  const stage = await open(page)
  await stage.getByTitle('全屏回放').click()
  await stage.locator('[data-node-id="s1"]').click()
  await expect(stage.getByRole('complementary')).toContainText('回看时的关联')
  await stage.locator('[data-node-id="diary"]').click()
  await expect(stage.getByRole('complementary')).toContainText('第 1 轮工具读取')
  await stage.locator('[data-node-id="tool-1-1"]').click()
  await expect(stage.getByRole('complementary')).toContainText('未记录命中数')
  await expect(stage.getByRole('complementary')).toContainText('本地查库工具 · 无独立模型')
  await page.keyboard.press('Escape')
  const rail = stage.getByRole('slider', { name: '回放进度' })
  await rail.press('Home')
  await expect(rail).toHaveAttribute('aria-valuenow', '0')
  await stage.getByRole('button', { name: '下一步' }).click()
  await expect(rail).toHaveAttribute('aria-valuenow', '100')
  const box = (await rail.boundingBox())!
  await page.mouse.move(box.x + 10, box.y + 8)
  await page.mouse.down()
  await page.mouse.move(box.x + box.width / 2, box.y + 8, { steps: 4 })
  await page.mouse.up()
  expect(Number(await rail.getAttribute('aria-valuenow'))).toBeCloseTo(3400, -1)
  await stage.focus()
  await page.keyboard.press('Space')
  await expect(stage.getByRole('button', { name: '暂停' })).toBeVisible()
  await page.keyboard.press('Space')
  await page.keyboard.press('Escape')
  await expect(stage.getByTitle('全屏回放')).toBeVisible()
})
test('mobile offline replay scrolls vertically and stays detached from the online call', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  const stage = await open(page)
  await stage.getByTitle('加载离线 JSON').click()
  await page.getByLabel('粘贴回放 JSON').fill(JSON.stringify({ ...sample(), id: 'offline' }))
  await page.getByRole('button', { name: '载入', exact: true }).click()
  await expect(stage.getByText('回到在线数据', { exact: false })).toBeVisible()
  await expect(stage.locator('.rp-canvas')).toHaveAttribute('data-orientation', 'vertical')
  const dimensions = await stage
    .locator('.rp-view')
    .evaluate((el) => [el.scrollHeight, el.clientHeight, el.scrollWidth, el.clientWidth])
  expect(dimensions[0]).toBeGreaterThan(dimensions[1])
  expect(dimensions[2]).toBeLessThanOrEqual(dimensions[3] + 1)
  await stage.locator('[data-node-id="e1"]').click()
  await expect(stage.getByRole('complementary').getByRole('link')).toHaveCount(0)
  await expect(stage).not.toContainText(SECRET_LABEL)
})

test('only recorded links light a parent, judgments and prompt placement each wait for their own event', async () => {
  const { storySteps, storyAt, deliveryTime } = await import('../src/components/observe/replay/story')
  const b = sample()
  const parsed = parseReplayBundle({
    ...b,
    edges: [
      ...b.edges.filter((e) => e.id !== 'x2'),
      { id: 'real', from: 'e1', to: 'e2', basis: 'recorded', stage: 'expand', via: 'hop', atMs: 825 },
    ],
    events: [
      ...b.events,
      { t: 2580, nodeId: 'M1', kind: 'sieve', stage: 'sieve' },
      { t: 3600, edgeId: 'appended', kind: 'assemble', stage: 'assemble' },
    ],
  })
  if (!parsed.ok) throw Error(parsed.error)
  const call = parsed.bundle
  expect(storySteps(call).map((s) => s.label)).toEqual([
    '提问',
    '唤醒',
    '联想',
    '隐私',
    '筛选',
    '送入主脑',
    '第 1 轮',
    '第 2 轮',
    '第 3 轮',
  ])
  expect(storyAt(call, deriveFrame(call, 821)).heading).toBe('唤醒')
  expect(storyAt(call, deriveFrame(call, 830)).text).toContain('「组会」 唤起了 「周五交报告」')
  expect(deriveFrame(call, 2579).jev.has('M1')).toBe(false)
  expect(deriveFrame(call, 2580).jev.get('M1')).toBe('keep')
  expect(deliveryTime(call, 'e1')).toBe(3600)
  expect(deliveryTime(call, 'd1')).toBe(Infinity)
  const current = { ...call, edges: call.edges.map((e) => (e.id === 'real' ? { ...e, basis: 'related' as const } : e)) }
  expect(storySteps(current).map((s) => s.label)).not.toContain('联想')
  expect(storyAt(current, deriveFrame(current, 830)).heading).toBe('唤醒')
})

test('each round has a seek target, prior tool signals survive and going back hides later work', async ({ page }) => {
  const stage = await open(page)
  const seek = (round: number) =>
    stage
      .getByRole('list', { name: '回放章节' })
      .getByRole('button', { name: '第 ' + round + ' 轮', exact: true })
      .click()
  const label = stage.locator('.sn-phrase')
  const rounds = stage.locator('.rp-canvas .sn-round[data-round]')
  const expectRounds = async (count: number) => {
    await expect(rounds).toHaveCount(count)
    for (let i = 1; i <= count; i++) await expect(stage.locator(`.sn-round[data-round="${i}"]`)).toBeVisible()
  }
  await seek(1)
  await expectRounds(1)
  await expect(label).toContainText('第 1 轮')
  await expect(stage.locator('[data-spot="tool-1-1"]')).toHaveCount(1)
  await expect(stage.locator('[data-spot="tool-2-1"]')).toHaveCount(0)
  const first = await stage.locator('[data-spot="e1"]').getAttribute('transform')
  await seek(2)
  await expectRounds(2)
  await expect(label).toContainText('第 2 轮')
  await expect(label).toContainText('调用失败')
  await expect(stage.locator('[data-spot="tool-2-1"]')).toHaveCount(1)
  expect(await stage.locator('[data-spot="e1"]').getAttribute('transform')).toEqual(first)
  await seek(3)
  await expectRounds(3)
  await expect(label).toContainText('第 3 轮')
  await expect(stage.locator('[data-spot="tool-1-1"]')).toHaveCount(1)
  await expect(stage.locator('[data-spot="tool-2-1"]')).toHaveCount(1)
  await seek(1)
  await expectRounds(1)
  await expect(stage.locator('[data-spot="tool-2-1"]')).toHaveCount(0)
  await stage.locator('.rp-chapter').first().click()
  await expectRounds(0)
  await expect(stage.locator('[data-spot="e1"]')).toHaveCount(0)
  await expect(stage.locator('[data-spot="tool-1-1"]')).toHaveCount(0)
})

test('an explicitly redacted question cannot be restored from stale text', () => {
  const parsed = parseReplayBundle({ ...sample(), query: { redacted: true, text: 'private query from an obsolete client' } })
  if (!parsed.ok) throw Error(parsed.error)
  expect(parsed.bundle.query.text).toBe('')
  expect(JSON.stringify(redactReplay(parsed.bundle))).not.toContain('private query')
})

test('a selected recollection only reveals the decision and destination after each has happened', async ({ page }) => {
  const stage = await open(page)
  const choose = () => stage.locator('[data-spot="e1"] [data-node-id="e1"]').click()
  const pane = stage.getByRole('complementary', { name: '节点详情' })
  await stage.locator('.rp-chapter').filter({ hasText: '唤醒' }).first().click()
  await choose()
  await expect(pane).not.toContainText('筛选结论')
  await expect(pane).not.toContainText('1000 B')
  await expect(stage.locator('.sn-phrase')).toContainText('本次引用了 「组会」')
  await page.keyboard.press('Escape')
  await stage.locator('.rp-chapter').filter({ hasText: '筛选' }).first().click()
  await choose()
  await expect(pane).toContainText('筛选结论')
  await expect(pane).not.toContainText('1000 B')
  await page.keyboard.press('Escape')
  await stage.locator('.rp-chapter').last().click()
  await choose()
  await expect(pane).toContainText('1000 B')
  await expect(stage.locator('.sn-phrase')).toContainText('送入主脑 · Tail')
})

async function openRetrievalReplay(page: Page, recorded: boolean) {
  const b = sample()
  const edges = b.edges.map((edge) => {
    if (edge.id === 'x1') return { ...edge, via: 'vector', basis: recorded ? 'recorded' : 'logical' }
    if (edge.id === 'x2') return { ...edge, from: 'e1', via: 'hop', basis: recorded ? 'recorded' : 'related' }
    if (edge.id === 'x4') return { ...edge, via: 'hop', basis: 'recorded' }
    if ('via' in edge && (edge.via === 'tool' || edge.via === 'append')) return { ...edge, basis: 'recorded' }
    return edge
  })
  await mockTrace(page, { replay: 0, xray: [], all: [] })
  await page.route('**/v1/workspace/usage/calls/*/replay*', r => r.fulfill({ json: { ...b, edges } }))
  await page.goto('/observe/trace/' + USAGE_ID + '?tab=replay&replayView=map')
  const stage = page.getByRole('region', { name: /慢动作回放/ })
  await stage.getByRole('slider', { name: '回放进度' }).press('End')
  return stage
}

test('the replay draws rounded horizontal, vertical and 45-degree tracks without rerouting on seek', async ({ page }) => {
  const stage = await openRetrievalReplay(page, true)
  const wires = () => stage.locator('.sn-axon[data-route] path.sn-wire').evaluateAll(paths =>
    paths.map(path => ({ route: path.parentElement!.getAttribute('data-route'), d: path.getAttribute('d')! }))
  )
  const end = await wires()
  expect(end.map(p => p.route).sort()).toEqual(['append', 'append', 'assemble', 'hop', 'reference', 'tool', 'tool', 'vector'])
  let corners = 0
  let diagonals = 0
  for (const { d } of end) {
    // M moves to a station, L draws a straight run, Q rounds a junction.
    expect(d).toMatch(/^M[-+,.0-9EeLQ\s]+$/)
    let x = 0, y = 0
    for (const part of d.split(/(?=[MLQ])/)) {
      const args = part.slice(1).trim().split(/[,\s]+/).map(Number)
      const [nextX, nextY] = args.slice(-2)
      if (part[0] === 'Q') corners++
      if (part[0] === 'L') {
        const dx = Math.abs(nextX - x)
        const dy = Math.abs(nextY - y)
        if (Math.min(dx, dy) > 0.01) {
          expect(dx, d).toBeCloseTo(dy, 2)
          diagonals++
        }
      }
      x = nextX
      y = nextY
    }
  }
  expect(corners).toBeGreaterThan(0)
  expect(diagonals).toBeGreaterThan(0)
  await stage.getByRole('list', { name: '回放章节' }).getByRole('button', { name: /^唤醒/ }).click()
  expect(await wires()).toEqual(end.filter(p => p.route === 'vector'))
  await stage.getByRole('slider', { name: '回放进度' }).press('End')
  expect(await wires()).toEqual(end)
})

test('retrieval routes survive JEV and both tool round trips, then rewind to the first vector hit', async ({ page }) => {
  const stage = await openRetrievalReplay(page, true)
  const cell = (id: string) => stage.locator(`.sn-cell[data-spot="${id}"]`)
  const axons = (route: string) => stage.locator(`.sn-axon[data-route="${route}"]`)
  const chapters = stage.getByRole('list', { name: '回放章节' })

  await expect(cell('e1')).toHaveAttribute('data-route', 'vector')
  await expect(cell('e2')).toHaveAttribute('data-route', 'hop')
  // An origin link alone is a call reference, even when the edge says "hop".
  await expect(cell('d1')).toHaveAttribute('data-route', 'reference')
  await expect(cell('e1')).toHaveAttribute('data-verdict', 'keep')
  await expect(cell('d1')).toHaveAttribute('data-verdict', 'dropped')
  for (const route of ['vector', 'hop', 'reference', 'assemble']) await expect(axons(route)).toHaveCount(1)
  await expect(axons('tool')).toHaveCount(2)
  await expect(axons('append')).toHaveCount(2)

  await chapters.getByRole('button', { name: /^唤醒/ }).click()
  await expect(cell('e1')).toHaveAttribute('data-route', 'vector')
  await expect(axons('vector')).toHaveCount(1)
  await expect(cell('e2')).toHaveCount(0)
  for (const route of ['hop', 'reference', 'assemble', 'tool', 'append']) await expect(axons(route)).toHaveCount(0)
  await expect(stage.locator('.sn-cell[data-verdict="keep"], .sn-cell[data-verdict="dropped"]')).toHaveCount(0)

  await chapters.getByRole('button', { name: '联想', exact: true }).click()
  await expect(cell('e2')).toHaveAttribute('data-route', 'hop')
  await expect(cell('d1')).toHaveAttribute('data-route', 'reference')
  await expect(stage.locator('.sn-cell[data-verdict="keep"], .sn-cell[data-verdict="dropped"]')).toHaveCount(0)
  await chapters.getByRole('button', { name: /^筛选/ }).click()
  await expect(cell('e1')).toHaveAttribute('data-verdict', 'keep')
  await expect(cell('d1')).toHaveAttribute('data-verdict', 'dropped')
  await expect(axons('assemble')).toHaveCount(0)
})

test('logical and present-day links do not claim recorded vector or associative retrieval', async ({ page }) => {
  const stage = await openRetrievalReplay(page, false)
  await stage.getByRole('list', { name: '回放章节' }).getByRole('button', { name: /^唤醒/ }).click()
  for (const id of ['e1', 'e2']) {
    const cell = stage.locator(`.sn-cell[data-spot="${id}"]`)
    await expect(cell).toBeVisible()
    await expect(cell).not.toHaveAttribute('data-route', /^(vector|hop)$/)
    await expect(cell).not.toContainText(/向量命中|联想唤醒/)
  }
  await expect(stage.locator('.sn-axon[data-route="vector"], .sn-axon[data-route="hop"]')).toHaveCount(0)
})

test('only an actual diary tool read can open the recorded text for that round', async ({ page }) => {
  const raw = sample()
  const stage = await open(page, {
    ...raw,
    nodes: raw.nodes.map((n) => (n.id === 'diary' ? { ...n, attrs: { fromTool: 1, hitsKnown: 1, hits: 1, round: 1 } } : n)),
    selfNotes: raw.selfNotes.map((n) => (n.id === 'diary' ? { ...n, hits: 1 } : n)),
  })
  const requests: string[] = []
  await page.route('**/replay/diary/*', async (r) => {
    requests.push(new URL(r.request().url()).pathname)
    await r.fulfill({ json: { round: 1, items: [{ title: '核对时间', version: 2, text: '以最后一封变更邮件为准。' }] } })
  })
  await stage.locator('[data-node-id="s1"]').click()
  await expect(stage.getByRole('complementary')).toContainText('回看时的关联')
  expect(requests).toEqual([])
  await stage.locator('[data-node-id="diary"]').click()
  await expect(stage.getByLabel('日记原文')).toContainText('以最后一封变更邮件为准。')
  expect(requests).toEqual(['/v1/workspace/usage/calls/' + USAGE_ID + '/replay/diary/1'])
  await page.keyboard.press('Escape')
  await expect(stage.getByText('以最后一封变更邮件为准。')).toHaveCount(0)
})

function placementReplay() {
  const b = sample()
  const additional = ['kept', 'opened', 'direct', 'history'].map((id, i) => ({
    id,
    stage: 'expand',
    kind: 'memory',
    atMs: 1100 + i * 50,
    label: ['保留但无去向', '调原文但无去向', '直接写入的记忆', '仅历史引用'][i],
  }))
  const reviews = [
    { id: 'S2', ref: 'e2', verdict: 'open' },
    { id: 'M3', ref: 'kept', verdict: 'keep' },
    { id: 'S4', ref: 'opened', verdict: 'open' },
  ]
  return {
    ...b,
    nodes: [
      ...b.nodes,
      ...additional,
      ...reviews.map(({ id, verdict }, i) => ({
        id,
        alias: id,
        stage: 'sieve',
        kind: 'memory',
        label: id,
        atMs: 2500 + i * 100,
        sieve: verdict,
      })),
    ],
    edges: [
      ...b.edges,
      { id: 'open-tail', from: 'S2', to: 'tail', stage: 'assemble', via: 'assemble', basis: 'recorded', atMs: 3650 },
      { id: 'logical', from: 'history', to: 'tail', stage: 'assemble', via: 'assemble', basis: 'logical', atMs: 3650 },
    ],
    events: [
      ...b.events,
      ...['M1', 'S2', 'M3', 'S4', 'd1'].map((nodeId, i) => ({
        nodeId,
        stage: 'sieve',
        type: 'sieve',
        atMs: 2450 + i * 100,
      })),
      { stage: 'assemble', type: 'assemble', edgeId: 'appended', atMs: 3600 },
      { stage: 'assemble', type: 'assemble', edgeId: 'open-tail', atMs: 3700 },
    ],
    jevDecisions: [
      b.jevDecisions[0],
      ...reviews.map(({ id, ref, verdict }) => ({
        nodeId: id,
        refNodeId: ref,
        verdict,
        segmentId: id === 'S2' ? 't' : undefined,
      })),
      // A contradictory older record must not override an explicit rejection.
      { nodeId: 'd1', verdict: 'dropped', segmentId: 't' },
    ],
    memoryDetails: [
      {
        id: 'memory-1',
        nodeId: 'direct',
        source: 'reference',
        status: 'visible',
        inputSegmentId: 't',
        inputForm: 'summary',
      },
      {
        id: 'memory-2',
        nodeId: 'd1',
        source: 'reference',
        status: 'visible',
        inputSegmentId: 't',
        inputForm: 'source',
      },
      { id: 'memory-3', source: 'tool', kind: 'source', status: 'visible', label: '后续工具来源' },
    ],
    rounds: b.rounds.map((r) =>
      r.round === 1 ? { ...r, tools: r.tools.map((t) => ({ ...t, memoryIds: ['memory-3'] })) } : r,
    ),
  }
}

test('only verified prompt placements survive conflicting verdicts, missing segments and offline imports', async () => {
  const { completeReplay } = await import('../src/components/observe/replay/completeReplay')
  const { deliveryTime, inputState } = await import('../src/components/observe/replay/delivery')
  const raw = placementReplay()
  const project = (data: unknown, owner: boolean) => {
    const parsed = parseReplayBundle(data, owner)
    if (!parsed.ok) throw Error(parsed.error)
    return completeReplay(parsed.bundle)
  }
  const owner = project(raw, true)
  expect(deliveryTime(owner, 'e1')).toBe(3600)
  expect(deliveryTime(owner, 'e2')).toBe(3700)
  const e1 = owner.nodes.find((n) => n.id === 'e1')!
  const state = (t: number) => inputState(owner, deriveFrame(owner, t), e1, 'M1')
  expect(state(2449)).toBeUndefined()
  expect(state(2450)).toBe('pending')
  expect(state(3599)).toBe('pending')
  expect(state(3600)).toBe('sent')
  for (const id of ['kept', 'opened', 'history', 'd1', 'memory-3']) expect(deliveryTime(owner, id), id).toBe(Infinity)
  const direct = raw.memoryDetails[0]
  for (const inputForm of ['summary', 'source', 'other']) {
    const b = project({ ...raw, memoryDetails: [{ ...direct, inputForm }] }, true)
    expect(b.memoryDetails?.[0]).toMatchObject({ inputForm, inputSegmentId: 't' })
    expect(deliveryTime(b, 'direct')).toBeGreaterThanOrEqual(3000)
    expect(deliveryTime(b, 'direct')).toBeLessThanOrEqual(3800)
  }
  for (const inputSegmentId of ['', 'missing']) {
    const b = project({ ...raw, memoryDetails: [{ ...direct, inputSegmentId }] }, true)
    expect(deliveryTime(b, 'direct')).toBe(Infinity)
  }
  const imported = project(
    { ...raw, nodes: raw.nodes.map((n) => ({ ...n, inputSegmentId: 't', inputForm: 'summary' })) },
    false,
  )
  expect(JSON.stringify(redactReplay(owner))).not.toMatch(/"inputSegmentId"|"inputForm"/)
  expect(deliveryTime(imported, 'direct')).toBe(Infinity)
  expect(deliveryTime(imported, 'history')).toBe(Infinity)
  expect(deliveryTime(imported, 'e2')).toBe(3700)
})

test('JEV decisions and confirmed inputs have independent counts and visible paths through all rounds', async ({
  page,
}) => {
  const stage = await open(page, placementReplay())
  const index = stage.locator('.rp-index')
  const chapters = stage.getByRole('list', { name: '回放章节' })
  const wires = stage.locator('.sn-axon[data-route="assemble"]')
  const cell = (id: string) => stage.locator('.sn-cell.memory[data-spot="' + id + '"]')
  const expectSent = async () => {
    await expect(index).toContainText(/JEV\s*5\s*·?\s*送入主脑\s*3/)
    await expect(wires).toHaveCount(3)
    for (const id of ['e1', 'e2', 'direct']) {
      await expect(cell(id)).toHaveAttribute('data-delivery', 'sent')
      const line = wires.and(stage.locator('[data-from="' + id + '"]')).locator('.sn-wire')
      await expect(line).toHaveCount(1)
      // A hidden SVG path can still match a locator and have a bounding box.
      await expect
        .poll(() => line.evaluate((el) => el.checkVisibility({ checkOpacity: true, checkVisibilityCSS: true })))
        .toBe(true)
    }
  }
  await chapters.getByRole('button', { name: /^唤醒/ }).click()
  await expect(stage.locator('.sn-cell.memory[data-delivery]')).toHaveCount(0)
  await expect(wires).toHaveCount(0)
  await chapters.getByRole('button', { name: /^筛选/ }).click()
  await expect(index).toContainText(/JEV\s*5\s*·\s*送入主脑\s*—/)
  for (const id of ['e1', 'e2', 'kept', 'opened']) await expect(cell(id)).toHaveAttribute('data-delivery', 'pending')
  await expect(cell('d1')).toHaveAttribute('data-delivery', 'dropped')
  await expect(wires).toHaveCount(0)
  await chapters.getByRole('button', { name: /^送入主脑/ }).click()
  await expectSent()
  for (const round of [1, 2, 3]) {
    await chapters.getByRole('button', { name: '第 ' + round + ' 轮', exact: true }).click()
    await expectSent()
  }
  for (const id of ['kept', 'opened', 'history']) await expect(cell(id)).toHaveAttribute('data-delivery', 'unknown')
  await expect(cell('d1')).toHaveAttribute('data-delivery', 'dropped')
  await expect(cell('memory-3')).toHaveAttribute('data-delivery', 'tool')
  await index.getByRole('button', { name: /JEV/ }).click()
  const list = stage.getByRole('complementary', { name: 'JEV 筛选' })
  await expect(list).toContainText('保留 2 · 调原文 2 · 筛除 1')
  await expect(list).toContainText('另有 1 条没有筛选结论')
  await list.getByRole('button', { name: /M3/ }).click()
  const details = stage.getByRole('complementary', { name: '节点详情' })
  await expect(details).toContainText('未确认送入主脑')
  await expect(details).not.toContainText('1000 B')
  await page.keyboard.press('Escape')
  await cell('direct').locator('[data-node-id="direct"]').click()
  await expect(details).toContainText('送入主脑 · Tail · 摘要')
  await expect(details).not.toContainText('筛选结论')
  await page.keyboard.press('Escape')
  await chapters.getByRole('button', { name: /^筛选/ }).click()
  await expect(wires).toHaveCount(0)
  await expect(cell('e2')).toHaveAttribute('data-delivery', 'pending')
  await expect(cell('memory-3')).toHaveCount(0)
})
