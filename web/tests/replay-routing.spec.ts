import { expect, test, type Locator, type Page } from '@playwright/test'
import { completeReplay } from '../src/components/observe/replay/completeReplay'
import { redactReplay } from '../src/components/observe/replay/exportReplay'
import { storySteps } from '../src/components/observe/replay/story'
import { parseReplayBundle } from '../src/components/observe/replay/types'
import { roundReplay } from './support/observe-replay'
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
  await page.goto('/observe/trace/' + USAGE_ID + '?tab=replay')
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
