import type { ContextEvent } from '../src/components/observe/replay/contextEvents'
import { recordedRelations } from '../src/components/observe/replay/recordedRelations'
import { deriveFrame } from '../src/components/observe/replay/replayFrame'
import { routePlanner, type Point } from '../src/components/observe/replay/routes'
import { metroTree } from '../src/components/observe/replay/metro'
import { expect, test, type Locator, type Page } from '@playwright/test'
import { completeReplay } from '../src/components/observe/replay/completeReplay'
import { redactReplay } from '../src/components/observe/replay/exportReplay'
import { storySteps } from '../src/components/observe/replay/story'
import { parseReplayBundle, type ReplayMemoryDetail } from '../src/components/observe/replay/types'
import { replayBundle, roundReplay } from './support/observe-replay'
import { mockTrace, USAGE_ID } from './support/observe-trace'

const paths = { plan: '定位实体', stable: '常驻上下文', proof: '权限凭据', budget: '超出候选上限', direct: '直接引用' }

function fixture() {
  const b = roundReplay()
  return {
    ...b,
    nodes: [...b.nodes, { id: 'M1', alias: 'M1', stage: 'sieve', kind: 'memory', atMs: 2400, label: '本周会议' }],
    edges: b.edges.map((e) => ({ ...e, basis: ['flight-1', 'flight-2'].includes(e.id) ? 'recorded' : 'logical' })),
    // The exact input segment is known, but this older call did not timestamp its placement.
    events: [...b.events, { stage: 'sieve', type: 'sieve', atMs: 2650, nodeId: 'M1' }],
    jevDecisions: [{ nodeId: 'M1', refNodeId: 'e2', verdict: 'keep', segmentId: 't' }],
    memoryDetails: [
      ...Object.keys(paths).map((reviewPath, i) => ({
        id: 'memory-' + (i + 1),
        source: i ? 'reference' : 'plan',
        status: 'visible',
        reviewPath,
        nodeId: i ? undefined : 'e1',
        label: ['组会', '个人习惯', '分享记录', '上周会议', '日历邀请'][i],
      })),
      { id: 'memory-6', source: 'reference', status: 'visible', nodeId: 'd1', reviewPath: 'unexpected' },
      { id: 'memory-7', source: 'candidate', status: 'visible', nodeId: 'e2', alias: 'M1', decision: 'keep' },
      { id: 'memory-8', source: 'tool', status: 'visible', label: '会议纪要' },
    ],
    rounds: b.rounds.map((r) => ({
      ...r,
      tools: r.tools.map((t) => ({ ...t, memoryIds: r.round === 1 ? ['memory-1', 'memory-8'] : [] })),
    })),
  }
}

function read(raw: unknown, owner: boolean) {
  const parsed = parseReplayBundle(raw, owner)
  if (!parsed.ok) throw Error(parsed.error)
  return parsed.bundle
}

async function open(page: Page, replay: unknown = fixture()) {
  await mockTrace(page, { replay: 0, xray: [], all: [] })
  await page.route('**/v1/workspace/usage/calls/*/replay*', (route) => route.fulfill({ json: replay }))
  await page.goto('/observe/trace/' + USAGE_ID + '?tab=replay&replayView=map')
  const stage = page.getByRole('region', { name: /慢动作回放/ })
  await expect(stage).toBeVisible()
  return stage
}

test('only online, recognized review paths can introduce a pre-verdict routing chapter', () => {
  const raw = fixture()
  const online = read(raw, true)
  for (const [i, reviewPath] of Object.keys(paths).entries()) {
    expect(online.memoryDetails?.find((m) => m.id === 'memory-' + (i + 1))).toMatchObject({ reviewPath })
  }
  const unknown = online.memoryDetails?.find((m) => m.id === 'memory-6')
  expect(unknown).toMatchObject({ nodeId: 'd1' })
  expect(unknown).not.toHaveProperty('reviewPath')
  const projected = completeReplay(online)
  const steps = storySteps(projected)
  const index = steps.findIndex((s) => s.label === '分流')
  expect(index).toBeGreaterThan(0)
  expect(steps[index - 1].label).toBe('隐私')
  expect(steps[index].start).toBe(2200)
  expect(steps[index].end).toBeGreaterThan(2200)
  expect(steps[index].end).toBeLessThanOrEqual(2650)
  expect(steps[index + 1]).toMatchObject({ label: '筛选', start: steps[index].end })
  const offline = read({ ...raw, nodes: raw.nodes.map((n) => ({ ...n, reviewPath: 'plan' })) }, false)
  for (const b of [offline, redactReplay(online), redactReplay(projected)]) {
    expect(JSON.stringify(b)).not.toMatch(/"reviewPath"|"memoryDetails"/)
    expect(storySteps(completeReplay(b)).some((s) => s.label === '分流')).toBe(false)
  }
})

test('owner routing never upgrades protected, unavailable or unbound references into candidates', () => {
  const raw = fixture()
  const memoryDetails = [
    { id: 'memory-1', source: 'reference', status: 'visible', nodeId: 'e1', reviewPath: 'candidate' },
    { id: 'memory-2', source: 'reference', status: 'visible', nodeId: 'v1', reviewPath: 'stable' },
    { id: 'memory-3', source: 'reference', status: 'unavailable', reviewPath: 'direct' },
    { id: 'memory-4', source: 'reference', status: 'unlinked', reviewPath: 'budget' },
    { id: 'memory-5', source: 'reference', status: 'visible', nodeId: 'd1', reviewPath: 'constructor' },
    { ...raw.memoryDetails[6], reviewPath: 'budget' },
    { ...raw.memoryDetails[7], reviewPath: 'stable' },
  ]
  const parsed = read({ ...raw, memoryDetails }, true)
  expect(JSON.stringify(parsed.memoryDetails)).not.toContain('"reviewPath"')
  const b = completeReplay(parsed)
  expect(b.nodes.filter((n) => n.reviewPath === 'candidate').map((n) => n.id)).toEqual(['e2'])
  expect(storySteps(b).some((s) => s.label === '分流')).toBe(false)
})

test('routing shows why each memory takes its path after privacy but before the JEV verdict', async ({ page }) => {
  const stage = await open(page)
  const chapters = stage.getByRole('list', { name: '回放章节' })
  const cell = (id: string) => stage.locator('.sn-cell.memory[data-spot="' + id + '"]')
  const routing = chapters.getByRole('button', { name: /^分流/ })
  const outcomes = stage.locator(
    '.sn-cell.memory[data-verdict], .sn-cell.memory[data-delivery], .sn-axon[data-route=assemble]',
  )
  await routing.click()
  await expect(routing).toHaveAttribute('aria-current', 'step')
  await expect(outcomes).toHaveCount(0)
  await stage.locator('.rp-index').getByRole('button', { name: /JEV/ }).click()
  const panel = stage.getByRole('complementary', { name: 'JEV 筛选' })
  await expect(panel).toContainText('尚未给出筛选结论')
  await expect(panel.locator('.rp-item')).toHaveCount(0)
  await page.keyboard.press('Escape')
  for (const [i, [path, label]] of Object.entries(paths).entries()) {
    const node = cell(i ? 'memory-' + (i + 1) : 'e1')
    if (path === 'proof') {
      // Permission checks done while reading sources cannot be reported before review.
      await expect(node).not.toHaveAttribute('data-review-path', 'proof')
      await expect(node).not.toContainText(label)
      continue
    }
    await expect(node).toHaveAttribute('data-review-path', path)
    await expect(node.locator('.sn-decision')).toContainText(label)
  }
  await expect(cell('e2')).toHaveAttribute('data-review-path', 'candidate')
  await expect(cell('d1')).not.toHaveAttribute('data-review-path', 'unexpected')
  await expect(stage.locator('.rp-index')).toContainText(/JEV\s*—\s*·\s*送入主脑\s*—/)
  await chapters.getByRole('button', { name: /^筛选/ }).click()
  await expect(cell('e2')).toHaveAttribute('data-verdict', 'keep')
  await expect(cell('e2')).toHaveAttribute('data-delivery', 'pending')
  await chapters.getByRole('button', { name: /^送入主脑/ }).click()
  await expect(cell('memory-3')).toHaveAttribute('data-review-path', 'proof')
  await expect(cell('memory-3').locator('.sn-decision')).toContainText(paths.proof)
  await expect(cell('e2')).toHaveAttribute('data-delivery', 'sent')
  await chapters.getByRole('button', { name: /^隐私/ }).click()
  await expect(stage.locator('.sn-cell.memory[data-review-path]')).toHaveCount(0)
  await expect(outcomes).toHaveCount(0)
  for (const label of Object.values(paths)) await expect(stage.locator('.sn-field')).not.toContainText(label)
})

// A path can match a locator while hidden, disconnected, or only partially drawn.
// Compare screen points so both layout and camera transforms are accounted for.
async function expectConnected(line: Locator, destination: string, origin = '.sn-cell.agent[data-spot="tool-1-1"]') {
  await expect(line).toHaveCount(1)
  const connected = await line.evaluate(
    (path, { origin, destination }) => {
      const el = path as SVGPathElement
      const joins = (at: number, selector: string) => {
        const target = document.querySelector<SVGGElement>(selector)!.getScreenCTM()!
        const point = el.getPointAtLength(at).matrixTransform(el.getScreenCTM()!)
        return Math.hypot(point.x - target.e, point.y - target.f) < 1
      }
      const style = getComputedStyle(el)
      return (
        el.checkVisibility({ checkOpacity: true, checkVisibilityCSS: true }) &&
        style.stroke !== 'none' &&
        // The archivist's local hop is a dashed relation. Its return to the hub stays solid.
        (el.closest('[data-via=hop]') ? parseFloat(style.strokeDashoffset) === 0 : style.strokeDasharray === 'none') &&
        joins(0, origin) &&
        joins(el.getTotalLength(), destination)
      )
    },
    { origin, destination },
  )
  expect(connected, 'Visible track from ' + origin + ' to ' + destination).toBe(true)
}

test('an Agent return keeps a continuous track to the hub while the pulse travels and names each source', async ({
  page,
}) => {
  const start = new Date('2031-03-04T09:00:00Z')
  await page.clock.install({ time: start })
  const stage = await open(page)
  const chapters = stage.getByRole('list', { name: '回放章节' })
  const slider = stage.getByRole('slider', { name: '回放进度' })
  const append = stage.locator('.sn-axon[data-route=append]')
  const sources = stage.locator('.sn-axon[data-route=source]')
  await chapters.getByRole('button', { name: '第 1 轮', exact: true }).click()
  await stage.getByRole('button', { name: '上一步', exact: true }).click()
  await expect(slider).toHaveAttribute('aria-valuenow', '5000')
  await expect(append).toHaveCount(1)
  await expect(sources).toHaveCount(2)
  await stage.getByRole('button', { name: '上一步', exact: true }).click()
  await expect(slider).toHaveAttribute('aria-valuenow', '4850')
  await expect(append).toHaveCount(0)
  await page.clock.pauseAt(new Date(start.getTime() + 60_000))
  await stage.getByRole('button', { name: '下一步', exact: true }).click()
  await stage.getByRole('button', { name: '播放', exact: true }).click()
  for (const elapsed of [64, 256]) {
    await page.clock.runFor(elapsed)
    const cursor = Number(await slider.getAttribute('aria-valuenow'))
    expect(cursor).toBeGreaterThan(5000)
    expect(cursor).toBeLessThan(5300)
    await expectConnected(append.locator('.sn-return-track'), '.sn-cell.hub')
  }
  await page.clock.resume()
  await slider.press('End')
  await expect(append).toHaveCount(1)
  await expectConnected(append.locator('.sn-wire'), '.sn-cell.hub')
  await expect(sources).toHaveCount(2)
  for (const id of ['e1', 'memory-8']) {
    const source = sources.and(stage.locator('[data-from="tool-1-1"][data-to="' + id + '"]'))
    await expectConnected(source.locator('.sn-wire'), '.sn-cell.memory[data-spot="' + id + '"]')
  }
  await chapters.getByRole('button', { name: /^送入主脑/ }).click()
  await expect(append).toHaveCount(0)
  await expect(sources).toHaveCount(0)
})

// A newly read parent can have a higher local ID. The branch also arrives
// child-first on the wire, unlike the independent first-discovery graph.
const vector = { via: 'vector', to: 'memory-9' }
const hop = { via: 'hop', from: 'memory-9', to: 'memory-8' }
function branchFixture(memoryLinks: unknown[] = [hop, vector]) {
  const b = fixture()
  return {
    ...b,
    edges: b.edges.map((e) =>
      e.id === 'x1'
        ? { ...e, basis: 'recorded', via: 'vector' }
        : e.id === 'x2'
          ? { ...e, from: 'e1', basis: 'recorded', via: 'hop' }
          : e,
    ),
    memoryDetails: [
      ...b.memoryDetails,
      { id: 'memory-9', source: 'tool', status: 'visible', label: '归档邀请' },
      { id: 'memory-10', source: 'reference', status: 'visible', nodeId: 'v1' },
    ],
    rounds: b.rounds.map((r) => ({
      ...r,
      tools: r.tools.map((t) => ({
        ...t,
        tool: r.round === 1 ? 'archivist_deep_research' : 'scout_check_gmail',
        memoryIds: ['memory-8', 'memory-9', 'memory-10'],
        memoryLinks,
      })),
    })),
  }
}

test('tool links accept only visible, acyclic reads from the same archivist dispatch and never leave the owner view', () => {
  for (const links of [
    [vector, hop],
    [hop, vector],
  ]) {
    const raw = branchFixture(links)
    const online = read(raw, true)
    const [archivist, scout] = online.rounds!
    expect(archivist.tools[0].memoryIds).toEqual(['memory-8', 'memory-9'])
    expect(archivist.tools[0].memoryLinks).toEqual([vector, hop])
    expect(scout.tools[0].memoryLinks).toBeUndefined()
    const b = completeReplay(online)
    const time = (id: string) => b.nodes.find((n) => n.id === id)!.atMs
    expect(time('memory-9')).toBeGreaterThan(time('tool-1-1'))
    expect(time('memory-9')).toBeLessThan(time('memory-8'))
    expect(time('memory-8')).toBeLessThan(5000)
    for (const portable of [read(raw, false), redactReplay(online), redactReplay(b)]) {
      expect(JSON.stringify(portable)).not.toMatch(/"memoryLinks"|"memoryIds"/)
    }
  }
  for (const links of [
    [{ ...hop, from: 'memory-10' }],
    [{ ...hop, to: 'memory-10' }],
    [{ ...hop, from: 'memory-1' }], // Visible in recall, absent from this dispatch.
    [hop, { via: 'hop', from: hop.to, to: hop.from }],
    [{ ...hop, to: hop.from }],
  ]) {
    expect(read(branchFixture(links), true).rounds![0].tools[0].memoryLinks).toBeUndefined()
  }
})

test('archivist local vector and hop connect their real endpoints while the original request keeps its own routes', async ({
  page,
}) => {
  const stage = await open(page, branchFixture())
  const chapters = stage.getByRole('list', { name: '回放章节' })
  const source = stage.locator('.sn-axon[data-route=source]')
  const child = source.and(stage.locator('[data-via=hop]'))
  const parent = source.and(stage.locator('[data-via=vector]'))
  const main = () =>
    stage
      .locator('.sn-axon:is([data-route=vector],[data-route=hop]) .sn-wire')
      .evaluateAll((lines) => lines.map((line) => line.getAttribute('d')))
  await chapters.getByRole('button', { name: /^送入主脑/ }).click()
  const prior = await main()
  expect(prior).toHaveLength(2)
  await expect(source).toHaveCount(0)
  await chapters.getByRole('button', { name: '第 1 轮', exact: true }).click()
  await expect(parent).toHaveAttribute('data-from', 'tool-1-1')
  await expect(parent).toHaveAttribute('data-to', vector.to)
  await expectConnected(parent.locator('.sn-wire'), '[data-spot="memory-9"]')
  await expect(child).toHaveAttribute('data-from', hop.from)
  await expect(child).toHaveAttribute('data-to', hop.to)
  await expectConnected(child.locator('.sn-wire'), '[data-spot="memory-8"]', '[data-spot="memory-9"]')
  expect(await main()).toEqual(prior)
  const back = stage.getByRole('button', { name: '上一步', exact: true })
  await back.click() // 5000, return edge
  await back.click() // 4900, child
  await expect(child).toHaveCount(1)
  await back.click() // 4800, parent
  await expect(parent).toHaveCount(1)
  await expect(child).toHaveCount(0)
  await expect(stage.locator('[data-spot="memory-8"]')).toHaveCount(0)
  await back.click() // 4700, dispatch
  await expect(source).toHaveCount(0)
  await stage.getByRole('slider', { name: '回放进度' }).press('End')
  await expect(child).toHaveCount(1)
  await expect(parent).toHaveCount(1)
  expect(await main()).toEqual(prior)
})

// A discovery route only describes how a node was found. Four children of
// the same blue hit have four different outcomes in this call.
function mixedDiscovery() {
  const b = fixture()
  const child = { status: 'visible', via: 'hop', parentId: 'memory-1' }
  return {
    ...b,
    edges: b.edges.map((e) =>
      e.id === 'x1'
        ? { ...e, basis: 'recorded', via: 'vector' }
        : e.id === 'x2' || e.id === 'x4'
          ? { ...e, from: 'e1', basis: 'recorded', via: 'hop' }
          : e,
    ),
    events: [...b.events, { stage: 'sieve', type: 'sieve', atMs: 2800, nodeId: 'M2' }],
    jevDecisions: [...b.jevDecisions, { nodeId: 'M2', refNodeId: 'd1', verdict: 'dropped' }],
    memoryDetails: [
      {
        id: 'memory-1',
        nodeId: 'e1',
        source: 'reference',
        status: 'visible',
        via: 'vector',
        inputSegmentId: 't',
        inputForm: 'summary',
      },
      { ...child, id: 'memory-2', nodeId: 'e2', source: 'candidate', alias: 'M1', decision: 'keep' },
      { ...child, id: 'memory-3', nodeId: 'd1', source: 'candidate', alias: 'M2', decision: 'dropped' },
      { ...child, id: 'memory-4', source: 'plan', kind: 'entity', reviewPath: 'plan', label: '项目组' },
      { ...child, id: 'memory-5', source: 'reference', kind: 'claim', label: '会议主题' },
    ],
    rounds: roundReplay().rounds,
  }
}

test('blue vector and green hop describe discovery, only confirmed first inputs carry a ring and arrow', async ({
  page,
}) => {
  const stage = await open(page, mixedDiscovery())
  const chapters = stage.getByRole('list', { name: '回放章节' })
  const cell = (id: string) => stage.locator('.sn-cell.memory[data-spot="' + id + '"]')
  const rings = stage.locator('.sn-cell.memory .sn-admitted-ring')
  const arrows = stage.locator('.sn-axon[data-route=assemble]')
  const inputLegend = stage.locator('.sn-key [data-key=input]')
  const inputCount = stage.locator('.rp-input-focus')
  const keepMark = cell('e2').locator('.sn-decision svg')
  const expectNoInputs = async () => {
    await expect(rings).toHaveCount(0)
    await expect(arrows).toHaveCount(0)
    await expect(stage.locator('.sn-cell[data-delivery=sent]')).toHaveCount(0)
  }
  await chapters.getByRole('button', { name: /^分流/ }).click()
  await expectNoInputs()
  await expect(cell('memory-4').locator('.sn-decision')).toContainText('定位实体')
  await expect(stage.locator('.sn-cell.memory[data-verdict]')).toHaveCount(0)
  await expect(keepMark).toHaveCount(0)
  await chapters.getByRole('button', { name: /^筛选/ }).click()
  await expectNoInputs()
  await expect(cell('e2')).toHaveAttribute('data-delivery', 'pending')
  await expect(cell('d1')).toHaveAttribute('data-delivery', 'dropped')
  await expect(cell('e2')).toHaveAttribute('data-verdict', 'keep')
  await expect(cell('e2').locator('.sn-decision')).toContainText('待组装')
  await expect(keepMark).toBeVisible()
  await chapters.getByRole('button', { name: /^送入主脑/ }).click()
  await expect(rings).toHaveCount(2)
  await expect(arrows).toHaveCount(2)
  await expect(keepMark).toBeVisible()
  await stage.getByRole('slider', { name: '回放进度' }).press('End')

  await expect(cell('e1')).toHaveAttribute('data-route', 'vector')
  await expect(cell('e1')).not.toHaveAttribute('data-verdict', /.+/)
  await expect(cell('e2')).toHaveAttribute('data-verdict', 'keep')
  for (const id of ['e2', 'd1', 'memory-4', 'memory-5']) await expect(cell(id)).toHaveAttribute('data-route', 'hop')
  await expect(cell('memory-4')).toHaveAttribute('data-review-path', 'plan')
  await expect(cell('memory-4').locator('.sn-decision')).toContainText('定位实体')
  await expect(cell('d1').locator('.sn-decision')).toContainText('筛除')
  await expect(cell('memory-5')).toHaveAttribute('data-delivery', 'unknown')
  await expect(cell('memory-5').locator('.sn-decision')).toContainText('未确认')
  await expect(inputCount).toContainText('2')
  await expect(rings).toHaveCount(2)
  await expect(arrows).toHaveCount(2)
  for (const id of ['e1', 'e2']) {
    await expect(cell(id)).toHaveAttribute('data-delivery', 'sent')
    await expect(cell(id).locator('.sn-decision')).toContainText('已送入')
    const ring = cell(id).locator('.sn-admitted-ring')
    await expect(ring).toBeVisible()
    const arrow = arrows.and(stage.locator('[data-from="' + id + '"]'))
    await expectConnected(arrow.locator('.sn-wire'), '.sn-cell.hub', '.sn-cell.memory[data-spot="' + id + '"]')
    const tip = arrow.locator('path[transform]')
    await expect(tip).toBeVisible()
    // The coloured arrow and ring confirm delivery. The line retains its own provenance.
    const ink = await tip.evaluate((el) => getComputedStyle(el).stroke)
    await expect(ring).toHaveCSS('stroke', ink)
    const channels =
      ink
        .match(/[0-9]+/g)
        ?.slice(0, 3)
        .map(Number) ?? []
    expect(channels, ink).toHaveLength(3)
    expect(Math.max(...channels) - Math.min(...channels), ink).toBeGreaterThan(70)
    await expect(inputLegend.locator('svg')).toHaveCSS('color', ink)
    const origin = id === 'e1' ? '.sn-key [data-key=vector] i' : '.sn-key [data-key=hop] i'
    const signal = await stage.locator(origin).evaluate((el) => getComputedStyle(el).backgroundColor)
    await expect(cell(id).locator('.sn-orb')).toHaveCSS('fill', signal)
    const line =
      id === 'e1'
        ? signal
        : await stage.locator('.sn-key [data-key=jev] svg').evaluate((el) => getComputedStyle(el).color)
    await expect(arrow.locator('.sn-wire')).toHaveCSS('stroke', line)
    expect(line).not.toBe(ink)
  }

  for (const [trigger, pressed] of [
    [inputLegend, true],
    [inputCount, false],
    [inputCount, true],
    [inputLegend, false],
  ] as const) {
    await trigger.click()
    await expect(inputLegend).toHaveAttribute('aria-pressed', String(pressed))
    await expect(inputCount).toHaveAttribute('aria-pressed', String(pressed))
    await expect(stage.locator('.rp-canvas[data-lens=input]')).toHaveCount(pressed ? 1 : 0)
  }
  await chapters.getByRole('button', { name: /^筛选/ }).click()
  await expectNoInputs()
  await expect(cell('e2')).toHaveAttribute('data-delivery', 'pending')
  await expect(keepMark).toBeVisible()
  await chapters.getByRole('button', { name: /^分流/ }).click()
  await expect(keepMark).toHaveCount(0)
  await expectNoInputs()
})

function memory(id: number, props: Partial<ReplayMemoryDetail> = {}): ReplayMemoryDetail {
  return { id: 'memory-' + id, status: 'visible', source: 'reference', ...props }
}

function entry(seq: number, id: number, source: ContextEvent['source'], parent?: number): ContextEvent {
  return { seq, memoryId: 'memory-' + id, source, action: 'admit', parentId: parent ? 'memory-' + parent : undefined }
}

function receipt(memoryDetails: ReplayMemoryDetail[], contextEvents: ContextEvent[]) {
  return { ...replayBundle(), memoryDetails, contextEvents, jevDecisions: [] }
}

function project(raw: unknown, owner = true) {
  return completeReplay(read(raw, owner))
}

test('additional graph parents use canvas IDs and omit the existing recorded hop and repeated arrivals', () => {
  const b = project(
    receipt(
      [memory(1, { nodeId: 'e1' }), memory(2, { nodeId: 'e2' }), memory(3), memory(4)],
      [
        entry(1, 1, 'vector_seed'),
        entry(2, 2, 'vector_seed'),
        entry(3, 3, 'graph_hop', 1),
        entry(4, 3, 'graph_hop', 2),
        entry(5, 3, 'graph_hop', 2),
        entry(6, 4, 'retrieval', 3),
      ],
    ),
  )
  expect(b.edges).toContainEqual(expect.objectContaining({ from: 'e1', to: 'memory-3', via: 'hop' }))
  const original = JSON.stringify(b)
  const links = recordedRelations(b)
  expect(links).toMatchObject([
    { from: 'e2', to: 'memory-3', seq: 4, source: 'graph_hop' },
    { from: 'memory-3', to: 'memory-4', seq: 6, source: 'retrieval' },
  ])
  expect(new Set(links.map((l) => l.id)).size).toBe(2)
  expect(JSON.stringify(b)).toBe(original)
})

test('directory evidence follows each contributing memory, even when its station is numbered later', () => {
  const raw = receipt(
    [memory(1, { source: 'plan', kind: 'entity' }), memory(2), memory(3), memory(4, { source: 'plan' })],
    [
      entry(1, 2, 'retrieval'),
      entry(2, 3, 'vector_seed'),
      entry(3, 1, 'plan_entity', 2),
      entry(4, 1, 'plan_entity', 3),
      entry(5, 4, 'plan_entity'),
      entry(6, 1, 'plan_entity', 2),
    ],
  )
  const b = project(raw)
  const [first, second] = recordedRelations(b)
  expect(recordedRelations(b)).toMatchObject([
    { from: 'memory-2', to: 'memory-1', source: 'plan_entity', seq: 3 },
    { from: 'memory-3', to: 'memory-1', source: 'plan_entity', seq: 4 },
  ])
  expect(first.atMs).toBeGreaterThan(b.nodes.find((n) => n.id === 'memory-1')!.atMs)
  expect(first.atMs).toBeLessThan(second.atMs)
  const at = (ms: number) => recordedRelations(b, deriveFrame(b, ms))
  expect(at(first.atMs - 1)).toEqual([])
  expect(at(first.atMs)).toEqual([first])
  expect(at(second.atMs)).toEqual([first, second])
  expect(at(first.atMs)).toEqual([first])
  expect(recordedRelations(project(raw, false))).toEqual([first, second])
})

test('a verified source opens at its review step, even when both stations were already visible', () => {
  const b = project(
    receipt(
      [memory(1), memory(2, { kind: 'source' })],
      [
        entry(1, 1, 'vector_seed'),
        entry(2, 2, 'retrieval'),
        { ...entry(3, 2, 'jev_open', 1), action: 'upgrade', role: 'reader' },
        { ...entry(4, 1, 'jev_open', 1), action: 'upgrade', role: 'reader' },
      ],
    ),
  )
  const [link] = recordedRelations(b)
  expect(link).toMatchObject({ from: 'memory-1', to: 'memory-2', source: 'jev_open', seq: 3 })
  expect(link.atMs).toBeGreaterThanOrEqual(b.stages.find((s) => s.key === 'sieve')!.startMs)
  const before = deriveFrame(b, link.atMs - 1)
  expect(before.visibleNodes.has(link.from) && before.visibleNodes.has(link.to)).toBe(true)
  expect(recordedRelations(b, before)).toEqual([])
  const after = deriveFrame(b, link.atMs)
  expect(recordedRelations(b, after)).toEqual([link])
  after.visibleNodes.delete(link.to)
  expect(recordedRelations(b, after)).toEqual([])
})

test('probe evidence adds only the missing parent, once the matching tool has run', () => {
  const r = roundReplay()
  const b = project({
    ...r,
    memoryDetails: [memory(1), memory(2), memory(3, { source: 'tool' })],
    rounds: r.rounds.map((round) => ({
      ...round,
      tools: round.tools.map((tool) =>
        round.round === 1
          ? {
              ...tool,
              memoryIds: ['memory-1', 'memory-2', 'memory-3'],
              memoryLinks: [{ via: 'hop', from: 'memory-1', to: 'memory-3' }],
            }
          : tool,
      ),
    })),
    contextEvents: [
      entry(1, 1, 'retrieval'),
      entry(2, 2, 'retrieval'),
      { ...entry(3, 3, 'agent_probe', 1), round: 1, toolIndex: 1 },
      { ...entry(4, 3, 'agent_probe', 2), round: 1, toolIndex: 1 },
      { ...entry(5, 2, 'agent_probe', 1), round: 5, toolIndex: 3 },
    ],
  })
  const links = recordedRelations(b)
  expect(links).toMatchObject([{ from: 'memory-2', to: 'memory-3', source: 'agent_probe', seq: 4 }])
  const tool = b.nodes.find((n) => n.id === 'tool-1-1')!
  expect(links[0].atMs).toBeGreaterThanOrEqual(tool.atMs)
  expect(recordedRelations(b, deriveFrame(b, tool.atMs - 1))).toEqual([])
})

test('prior evictions and blocked paths do not authorize new links, retained copies remain valid', () => {
  const b = project(
    receipt(
      [memory(1), memory(2), memory(3), memory(4), memory(5)],
      [
        entry(1, 1, 'retrieval'),
        entry(2, 2, 'retrieval'),
        entry(3, 3, 'retrieval', 1),
        { ...entry(4, 1, undefined), action: 'evict', actor: 'jev_sieve', reason: 'outdated' },
        { ...entry(5, 2, undefined), action: 'evict', actor: 'jev_sieve', reason: 'duplicate', retained: true },
        { ...entry(6, 4, 'jev_open', 1), action: 'upgrade' },
        { ...entry(7, 4, 'jev_open', 2), action: 'upgrade' },
        { ...entry(8, 5, 'graph_hop', 2), action: 'block', reason: 'parent_denied' },
        { ...entry(9, 5, 'graph_hop', 3), action: 'evict', reason: 'over_budget' },
        entry(10, 1, 'context_dependency'),
        entry(11, 1, 'plan_entity'),
        { ...entry(12, 5, 'jev_open', 1), action: 'upgrade' },
      ],
    ),
  )
  expect(recordedRelations(b).map((l) => l.seq)).toEqual([3, 7])
})

test('no derived paths from self, vault, masked, missing or unverified memories', () => {
  const raw = receipt(
    [
      memory(1, { drawer: 'private', detailKey: 'b'.repeat(32), preview: 'private' }),
      memory(2, { drawer: 'vault', status: 'hidden' }),
      memory(3, { drawer: 'system_self', status: 'unavailable' }),
      memory(4),
      memory(5, { status: 'unavailable' }),
      memory(6, { drawer: 'private' }),
      memory(7, { source: 'plan' }),
    ],
    [
      { ...entry(1, 1, 'retrieval'), drawer: 'private', note: 'owner note' },
      { ...entry(2, 2, undefined), action: 'block', drawer: 'vault', reason: 'vault_blocked' },
      entry(3, 3, 'self_leaf'),
      entry(4, 4, 'self_leaf'),
      ...[1, 2, 3, 4, 5, 6, 7, 99].map((id) => entry(10 + id, 7, 'plan_entity', id)),
      entry(110, 7, 'plan_entity'),
      entry(111, 1, 'vector_seed', 7),
      entry(112, 1, 'summary_anchor', 7),
      entry(113, 1, undefined, 7),
    ],
  )
  const authorized = recordedRelations(project(raw))
  expect(authorized).toMatchObject([{ from: 'memory-1', to: 'memory-7', source: 'plan_entity', seq: 11 }])
  expect(JSON.stringify(authorized)).not.toMatch(/private|owner note|bbbbbbbb/)
  expect(recordedRelations(project(raw, false))).toEqual([])
  expect(recordedRelations(project(replayBundle()))).toEqual([])
})

function assertMetro(points: Point[]) {
  for (const [i, p] of points.entries()) {
    if (!i) continue
    const dx = Math.abs(points[i - 1].x - p.x),
      dy = Math.abs(points[i - 1].y - p.y)
    expect(Math.min(dx, dy, Math.abs(dx - dy))).toBeLessThan(0.001)
    expect(dx + dy).toBeGreaterThan(0.001)
  }
}

test('hundreds of background records cannot turn verified inputs into independent spokes', () => {
  const hub = { x: 500, y: 320 }
  const receipts = Array.from({ length: 24 }, (_, i) => ({
    key: 'input-' + i,
    tip: { x: hub.x + (i % 2 ? -1 : 1) * (120 + Math.floor(i / 2) * 30), y: hub.y + (i % 4 > 1 ? 1 : -1) * (65 + i) },
  }))
  const obstacles = [
    hub,
    ...receipts.map((r) => r.tip),
    ...Array.from({ length: 275 }, (_, i) => ({ x: i * 3, y: 750 })),
  ]
  const paths = metroTree(hub, receipts, obstacles)
  expect(paths.size).toBe(receipts.length)
  const planner = routePlanner(obstacles)
  for (const { key, tip } of receipts) {
    const path = paths.get(key)!
    expect(path[0]).toBe(hub)
    expect(path.at(-1)).toBe(tip)
    expect(path[1].y).toBe(hub.y)
    expect(Math.abs(path[1].x - hub.x)).toBeGreaterThanOrEqual(30)
    assertMetro(path)
    for (const p of path.slice(1, -1)) expect(obstacles).not.toContain(p)
    planner.add(tip, hub, key, 'assembly')
  }
  planner.finish()
  expect(new Set([...planner.tracks.values()].map((t) => t.trunk)).size).toBe(2)
  for (const { key, tip } of receipts) {
    const track = planner.tracks.get(key)!
    expect(track.line.startsWith('M' + tip.x + ',' + tip.y + ' ')).toBeTruthy()
    expect(track.line.endsWith(' L500,320')).toBeTruthy()
    expect(track.arrow).toBeTruthy()
  }
})

test('dispatches and their returns share the same geometry without adding a tool-to-tool hop', () => {
  const hub = { x: 500, y: 540 }
  const tools = [
    { x: 120, y: 180 },
    { x: 280, y: 154 },
    { x: 680, y: 170 },
    { x: 860, y: 182 },
  ]
  const planner = routePlanner([hub, ...tools])
  tools.forEach((tool, i) => planner.add(hub, tool, 'out' + i, 'dispatch', 'return' + i))
  planner.finish()
  expect(planner.tracks.size).toBe(8)
  for (const [i, p] of tools.entries()) {
    const out = planner.tracks.get('out' + i)!
    const back = planner.tracks.get('return' + i)!
    const stops = (line: string) => line.match(/[-.\d]+,[-.\d]+/g)
    expect(stops(out.line)).toEqual(stops(back.line)?.reverse())
    expect(out.line.endsWith(' L' + p.x + ',' + p.y)).toBeTruthy()
    expect(back.line.endsWith(' L500,540')).toBeTruthy()
  }
})

test('directory evidence is independently selectable and cannot count as a graph discovery or input', async ({
  page,
}) => {
  const raw = {
    ...replayBundle(),
    jevDecisions: [],
    edges: [],
    events: [],
    memoryDetails: [
      { id: 'memory-1', source: 'plan', kind: 'entity', status: 'visible', label: '目录实体' },
      ...[2, 3, 4].map((i) => ({
        id: 'memory-' + i,
        source: 'reference',
        kind: 'claim',
        status: 'visible',
        label: '工作记录 ' + i,
      })),
    ],
    contextEvents: [
      ...[2, 3, 4].map((i) => ({ seq: i, action: 'admit', memoryId: 'memory-' + i, source: 'retrieval' })),
      ...[2, 3].map((i) => ({
        seq: i + 3,
        action: 'admit',
        memoryId: 'memory-1',
        parentId: 'memory-' + i,
        source: 'plan_entity',
      })),
    ],
  }
  await mockTrace(page, { replay: 0, xray: [], all: [] })
  await page.route('**/v1/workspace/usage/calls/*/replay*', (r) => r.fulfill({ json: raw }))
  await page.goto('/observe/trace/' + USAGE_ID + '?tab=replay&replayView=map')
  const region = page.getByRole('region', { name: /慢动作回放/ })
  const slider = region.getByRole('slider', { name: '回放进度' })
  await slider.press('End')
  const edges = region.locator('.sn-axon[data-route=relation][data-to=memory-1]')
  await expect(edges).toHaveCount(2)
  await expect(region.locator('.sn-axon[data-route=hop], .sn-admitted-ring')).toHaveCount(0)
  const wires = () => edges.locator('.sn-wire').evaluateAll((lines) => lines.map((l) => l.getAttribute('d')))
  const end = await wires()
  await region.getByRole('button', { name: '突出显示目录依据' }).click()
  await expect(region.locator('.sn-phrase')).toContainText('目录依据 · 2 条')
  await slider.press('Home')
  await expect(edges).toHaveCount(0)
  await slider.press('End')
  await expect(edges).toHaveCount(2)
  expect(await wires()).toEqual(end)
})

test('the JEV lens separates direct inputs from reviewed placements and clears them on rewind', async ({ page }) => {
  const stage = await open(page, mixedDiscovery())
  await stage.getByRole('slider', { name: '回放进度' }).press('End')
  await stage.getByRole('button', { name: '突出显示筛选决定' }).click()
  const phrase = stage.locator('.sn-phrase')
  await expect(phrase).toContainText('JEV 2 条 · 保留 1 · 请求原文 0 · 筛除 1')
  await expect(phrase).toContainText('首轮确认送入 2 条 · JEV 保留或请求原文 1 条 · 其他路径 1 条')
  await stage.getByRole('slider', { name: '回放进度' }).press('Home')
  await expect(phrase).not.toContainText('首轮确认送入')
})

test('a later probe cannot erase directory evidence or use its global index as a round-local index', () => {
  const r = roundReplay()
  const b = project({
    ...r,
    memoryDetails: [memory(1), memory(2), memory(3), memory(4, { source: 'plan' })],
    rounds: r.rounds.map((round) => ({
      ...round,
      tools: round.tools.map((tool) =>
        round.round === 2
          ? {
              ...tool,
              tool: 'archivist_search_memories',
              role: 'archivist',
              error: false,
              memoryIds: ['memory-1', 'memory-2', 'memory-3', 'memory-4'],
              memoryLinks: [{ from: 'memory-1', to: 'memory-4', via: 'hop' }],
            }
          : tool,
      ),
    })),
    contextEvents: [
      entry(1, 1, 'retrieval'),
      entry(2, 2, 'retrieval'),
      entry(3, 3, 'retrieval'),
      entry(4, 4, 'plan_entity', 1),
      { ...entry(5, 4, 'agent_probe', 1), round: 2, toolIndex: 2 },
      { ...entry(6, 3, 'agent_probe', 2), round: 2, toolIndex: 2 },
    ],
  })
  const time = b.nodes.find((n) => n.id === 'tool-2-1')!.atMs
  expect(b.rounds?.[1].tools[0].memoryLinks).toHaveLength(1)
  const links = (at: number) => recordedRelations(b, deriveFrame(b, at)).map((e) => e.seq)
  expect(links(time - 1)).toEqual([4])
  expect(links(time)).toEqual([4, 6])
})

test('an already visible source cannot show its neighbours before the reader opens it', () => {
  const b = project(
    receipt(
      [memory(1), memory(2), memory(3)],
      [
        entry(1, 1, 'retrieval'),
        entry(2, 2, 'retrieval'),
        entry(3, 3, 'retrieval'),
        { ...entry(4, 2, 'jev_open', 1), action: 'upgrade', layer: 'L4b', role: 'reader' },
        { ...entry(5, 3, 'retrieval', 2), layer: 'L4b' },
      ],
    ),
  )
  const [anchor, neighbor] = recordedRelations(b)
  expect(neighbor.atMs).toBeGreaterThanOrEqual(anchor.atMs)
  expect(recordedRelations(b, deriveFrame(b, anchor.atMs - 1))).toHaveLength(0)
})
