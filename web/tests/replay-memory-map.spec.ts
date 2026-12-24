import { expect, test, type Locator, type Page } from '@playwright/test'
import { fitMap } from '../src/components/graph/graphFocus'
import { computeLayout } from '../src/components/graph/layout'
import { skyLayout } from '../src/components/observe/replay/skyLayout'
import { completeReplay } from '../src/components/observe/replay/completeReplay'
import { redactReplay } from '../src/components/observe/replay/exportReplay'
import { memoryScene, type ReplayGraph } from '../src/components/observe/replay/memoryMap'
import { deriveFrame } from '../src/components/observe/replay/replayFrame'
import { deliveryTime } from '../src/components/observe/replay/story'
import { parseReplayBundle } from '../src/components/observe/replay/types'
import { roundReplay, SECRET_LABEL } from './support/observe-replay'
import { mockTrace, USAGE_ID } from './support/observe-trace'

const graph: ReplayGraph = {
  nodes: [
    { key: 'entity:weekly', kind: 'topic', name: '组会', count: 4, degree: 1 },
    { key: 'entity:twin', kind: 'topic', name: '组会', count: 8, degree: 1 },
    { key: 'entity:minutes', kind: 'topic', name: '纪要', count: 3, degree: 2 },
    { key: 'entity:report', kind: 'topic', name: '周报', count: 5, degree: 2 },
    { key: 'entity:hidden', kind: 'topic', name: '隐藏主题', count: 2, degree: 1, hidden: true },
  ],
  edges: [
    { source: 'entity:weekly', target: 'entity:minutes', weight: 2, evidenceSourceIds: ['shared'] },
    { source: 'entity:minutes', target: 'entity:report', weight: 3, evidenceClaimIds: ['deadline', 'deadline'] },
    { source: 'entity:report', target: 'entity:twin', weight: 4, evidenceSourceIds: ['shared'] },
    { source: 'entity:twin', target: 'entity:hidden', weight: 1 },
  ],
}

function recording() {
  const raw = roundReplay()
  return {
    ...raw,
    nodes: [
      ...raw.nodes.map(n => {
        if (n.id === 'e1') return { ...n, drawer: 'work', graphKey: 'entity:weekly' }
        if (n.id === 'e2') return { ...n, drawer: 'public', graphKey: 'claim:deadline' }
        if (n.id === 'd1') return { ...n, drawer: 'work', graphKey: 'source:shared' }
        if (n.id === 'v1') return { ...n, graphKey: 'entity:twin' }
        return n
      }),
      { id: 'private', kind: 'memory', stage: 'expand', atMs: 900, drawer: 'private', graphKey: 'entity:twin', label: SECRET_LABEL },
    ],
  }
}

function parse(raw: unknown) {
  const result = parseReplayBundle(raw)
  if (!result.ok) throw new Error(result.error)
  return result.bundle
}

test('only exact entity identities and unambiguous edge evidence anchor replay memories', () => {
  const bundle = parse(recording())
  for (const size of [{ width: 1180, height: 600 }, { width: 360, height: 525 }]) {
    const { points, lines, idleCount, unmatched } = memoryScene(bundle, graph, size)
    expect(points.filter(p => !p.node).map(p => p.id).sort()).toEqual(['entity:minutes', 'entity:report', 'entity:twin'])
    expect(idleCount).toBe(3)
    expect(points.find(p => p.node?.id === 'e1')).toMatchObject({ id: 'entity:weekly', match: 'entity' })
    expect(points.find(p => p.node?.id === 'e2')?.match).toBe('evidence')
    // The single matching edge is split at the citation. Neither endpoint was recalled.
    expect(lines.filter(l => l.proof === 'e2').map(l => [l.from.id, l.to.id])).toEqual([
      ['entity:minutes', 'e2'], ['e2', 'entity:report'],
    ])
    expect(lines.filter(l => !l.proof).map(l => [l.from.id, l.to.id])).toEqual([
      ['entity:weekly', 'entity:minutes'], ['entity:report', 'entity:twin'],
    ])
    // A source shared by two different edges stays a standalone citation.
    expect(unmatched).toBe(1)
    expect(points.find(p => p.node?.id === 'd1')?.match).toBeUndefined()
    expect(lines.some(l => l.from.node?.id === 'd1' || l.to.node?.id === 'd1')).toBe(false)
  }
})

test('the replay map reuses the library overview coordinates and keeps separate citations on their actual edge', () => {
  const raw = recording()
  const bundle = parse({
    ...raw,
    nodes: [...raw.nodes, {
      id: 'e3', kind: 'memory', stage: 'expand', atMs: 1050, drawer: 'public', graphKey: 'claim:agenda', label: '议程',
    }],
  })
  const nodes = graph.nodes.filter(n => !n.hidden)
  const edges = graph.edges.filter(e => e.target !== 'entity:hidden')
    .map(e => e.evidenceClaimIds ? { ...e, evidenceClaimIds: ['deadline', 'agenda'] } : e)
  for (const [width, height] of [[1180, 600], [360, 525]]) {
    const { layout, scene } = skyLayout(bundle, { ...graph, edges }, width, height)
    const overview = fitMap(computeLayout(nodes, edges), layout)
    const where = (id: string) => layout.sites.find(p => p.n.id === id)!
    expect(scene.omitted).toBe(0)
    for (const { key, x, y } of overview) {
      expect(scene.points.find(p => p.id === key)).toMatchObject({ x, y })
      if (key === 'entity:weekly') expect(where('e1')).toMatchObject({ x, y })
    }
    const a = overview.find(n => n.key === 'entity:minutes')!
    const b = overview.find(n => n.key === 'entity:report')!
    const distance = (p: { x: number; y: number }, q: { x: number; y: number }) => Math.hypot(p.x - q.x, p.y - q.y)
    expect(distance(where('e2'), where('e3'))).toBeGreaterThan(0)
    for (const id of ['e2', 'e3']) {
      const p = where(id)
      expect(distance(a, p)).toBeGreaterThan(0)
      expect(distance(b, p)).toBeGreaterThan(0)
      expect(distance(a, p) + distance(p, b)).toBeCloseTo(distance(a, b), 5)
      expect(scene.lines.filter(l => l.proof === id).map(l => [l.from.id, l.to.id])).toEqual([
        [a.key, id], [id, b.key],
      ])
    }
  }
})

test('empty or unavailable maps preserve only recorded public and work references', () => {
  const bundle = parse(recording())
  for (const data of [null, { nodes: [], edges: [] }]) {
    const scene = memoryScene(bundle, data, { width: 900, height: 540 })
    expect(scene.points.map(p => p.node?.id).sort()).toEqual(['d1', 'e1', 'e2'])
    expect(scene).toMatchObject({ idleCount: 0, unmatched: 3, lines: [] })
  }
})

test('private anchors are ignored and a redacted export drops every graph identity', () => {
  const bundle = parse(recording())
  expect(bundle.nodes.filter(n => n.graphKey).map(n => n.id)).toEqual(['e1', 'e2', 'd1'])
  const exported = JSON.stringify(redactReplay(bundle))
  for (const token of ['graphKey', 'entity:weekly', 'claim:deadline', 'source:shared', SECRET_LABEL]) {
    expect(exported).not.toContain(token)
  }
  const scene = memoryScene(parse(JSON.parse(exported)), graph, { width: 900, height: 540 })
  expect(scene.idleCount).toBe(4)
  expect(scene.unmatched).toBe(3)
  expect(scene.points.some(p => p.match)).toBe(false)
})

async function expectSingleMap(stage: Locator) {
  await expect(stage.locator('.rp-canvas')).toHaveCount(1)
  await expect(stage.getByRole('group', { name: '记忆星图' })).toBeVisible()
  await expect(stage.locator('button').filter({ hasText: /^线路$/ })).toHaveCount(0)
  await expect(stage.getByRole('group', { name: '图中信息量' })).toHaveCount(0)
  await expect(stage.getByRole('button', { name: /^(简洁|详细)$/ })).toHaveCount(0)
}

// The label grows around the dot, so a bounding box would move even if the
// anchor stayed put. Compare SVG centres for both the resting and lit states.
function memoryPositions(map: Locator) {
  return map.locator('[data-rest-id], .sn-cell.memory[data-spot]').evaluateAll(elements =>
    elements.map(el => {
      const id = el.getAttribute('data-rest-id') ?? el.getAttribute('data-spot')
      const dot = el.matches('[data-rest-id]') ? el.querySelector('circle') ?? el : el
      const matrix = (dot as SVGGraphicsElement).getCTM()!
      const point = dot instanceof SVGCircleElement ? new DOMPoint(dot.cx.baseVal.value, dot.cy.baseVal.value) : new DOMPoint()
      const { x, y } = point.matrixTransform(matrix)
      return { id, x: Math.round(x * 10), y: Math.round(y * 10) }
    }).sort((a, b) => a.id!.localeCompare(b.id!))
  )
}

async function open(page: Page) {
  const replayQueries: string[] = []
  const graphReads: string[] = []
  await mockTrace(page, { replay: 0, xray: [], all: [] })
  await page.route('**/v1/workspace/usage/calls/*/replay*', r => {
    replayQueries.push(new URL(r.request().url()).searchParams.get('graph') ?? '')
    return r.fulfill({ json: recording() })
  })
  await page.route('**/v1/workspace/knowledge/graph*', r => {
    graphReads.push(r.request().url())
    return r.fulfill({ json: graph })
  })
  await page.goto('/observe/trace/' + USAGE_ID + '?tab=replay&replayView=map')
  const stage = page.getByRole('region', { name: /慢动作回放/ })
  await expect(stage).toBeVisible()
  await expectSingleMap(stage)
  await expect(stage.locator('.rp-idle')).toHaveCount(3)
  return { stage, replayQueries, graphReads }
}

test('online replay requests graph identities and keeps a namesake in the unlit background', async ({ page }) => {
  const { stage, replayQueries } = await open(page)
  expect(new Set(replayQueries)).toEqual(new Set(['1']))
  await expect(stage.locator('[data-match="entity"] [data-node-id="e1"]')).toBeVisible()
  await expect(stage.locator('[data-match="evidence"] [data-node-id="e2"]')).toBeVisible()
  await expect(stage.locator('[data-match="call"] [data-node-id="d1"]')).toBeVisible()
  const twin = stage.locator('.rp-idle[data-map-key="entity:twin"]')
  await expect(twin).toHaveAccessibleName('星图背景：组会')
  await twin.press('Enter')
  const preview = stage.getByRole('group', { name: '星图背景详情' })
  await expect(preview).toContainText('未在本次回放中点亮')
  await expect(preview.getByRole('link')).toHaveAttribute('href', /replayUsageId=usage-replay-1/)
  await expect(stage).not.toContainText(SECRET_LABEL)
})

test('each memory grows in place at its own recorded time and rewinds to the same dot', async ({ page }) => {
  const { stage } = await open(page)
  const map = stage.getByRole('group', { name: '记忆星图' })
  const slider = stage.getByRole('slider', { name: '回放进度' })
  const next = stage.getByRole('button', { name: '下一步', exact: true })
  const rest = (id: string) => map.locator(`[data-rest-id="${id}"]`)
  const cell = (id: string) => map.locator(`.sn-cell[data-spot="${id}"]`)
  await slider.press('Home')
  await expect(map.locator('.sn-cell.memory')).toHaveCount(0)
  await expect(map.locator('[data-rest-id]')).toHaveCount(3)
  const start = await memoryPositions(map)
  expect(start.map(p => p.id)).toEqual(['d1', 'e1', 'e2'])
  expect(new Set(start.map(p => p.x + ',' + p.y)).size).toBe(3)
  await next.click() // 100ms, request only
  await next.click() // 700ms, e1
  await expect(slider).toHaveAttribute('aria-valuenow', '700')
  await expect(cell('e1')).toBeVisible()
  await expect(rest('e1')).toHaveCount(0)
  await expect(rest('e2')).toBeVisible()
  await expect(rest('d1')).toBeVisible()
  expect(await memoryPositions(map)).toEqual(start)

  await expect(cell('e2')).toHaveCount(0)
  await expect(cell('d1')).toHaveCount(0)
  await expect(map.locator('.sn-cell[data-verdict]')).toHaveCount(0)

  await next.click() // 900ms, e2 is on but d1 is still asleep
  await expect(cell('e2')).toBeVisible()
  await expect(rest('e2')).toHaveCount(0)
  await expect(rest('d1')).toBeVisible()
  await expect(rest('v1')).toHaveCount(0)
  await expect(rest('private')).toHaveCount(0)
  expect(await memoryPositions(map)).toEqual(start)
  await stage.getByRole('button', { name: '上一步', exact: true }).click()
  await expect(slider).toHaveAttribute('aria-valuenow', '700')
  await expect(cell('e1')).toBeVisible()
  await expect(cell('e2')).toHaveCount(0)
  await expect(rest('e2')).toBeVisible()
  expect(await memoryPositions(map)).toEqual(start)
  await slider.press('End')
  await expect(map.locator('[data-rest-id]')).toHaveCount(0)
  await expect(cell('d1')).toBeVisible()
  expect(await memoryPositions(map)).toEqual(start)
  await slider.press('Home')
  await expect(map.locator('.sn-cell.memory')).toHaveCount(0)
  await expect(map.locator('[data-rest-id]')).toHaveCount(3)
  expect(await memoryPositions(map)).toEqual(start)
  expect(await map.innerHTML()).not.toContain(SECRET_LABEL)
})

test('opening an offline replay clears the current map and never fetches it again', async ({ page }) => {
  const { stage, graphReads, replayQueries } = await open(page)
  const readsBeforeImport = [...graphReads, ...replayQueries]
  await stage.getByTitle('加载离线 JSON').click()
  await page.getByLabel('粘贴回放 JSON').fill(JSON.stringify({ ...recording(), id: 'detached' }))
  await page.getByRole('button', { name: '载入', exact: true }).click()
  await expect(stage.getByText('回到在线数据', { exact: false })).toBeVisible()
  await expectSingleMap(stage)
  await expect(stage.locator('.rp-idle')).toHaveCount(0)
  await stage.locator('[data-match="call"] [data-node-id="e1"]').click()
  await expect(stage.getByRole('complementary', { name: '节点详情' })).toBeVisible()
  await expect(stage.getByRole('complementary').getByRole('link')).toHaveCount(0)
  expect([...graphReads, ...replayQueries]).toEqual(readsBeforeImport)
})

function parseOwner(raw: unknown) {
  const result = parseReplayBundle(raw, true)
  if (!result.ok) throw new Error(result.error)
  return result.bundle
}

test('complete replay restores clipped references in order without changing the source or tool rounds', () => {
  const count = 30
  const source = parseOwner({
    ...roundReplay(),
    memoryDetails: [
      { id: 'memory-1', source: 'reference', status: 'visible', nodeId: 'e1', preview: '原有记忆' },
      ...Array.from({ length: count }, (_, i) => ({
        id: 'memory-' + (i + 2), source: i === 1 ? 'candidate' : 'plan', status: 'visible', kind: 'claim',
        label: '补全记忆 ' + i, via: i ? 'hop' : 'vector', parentId: i ? 'memory-' + (i + 1) : undefined,
        ...(i === 1 ? { alias: 'M7', decision: 'keep', segmentId: 't' } : {}),
      })),
      { id: 'memory-100', source: 'reference', status: 'visible', label: '独立引用' },
    ],
  })
  const before = JSON.stringify(source)
  const b = completeReplay(source)
  expect(JSON.stringify(source)).toBe(before)
  const refs = b.nodes.filter(n => n.stage === 'expand' && n.drawer !== 'vault')
  expect(refs).toHaveLength(3 + count + 1)
  expect(refs.find(n => n.id === 'e1')?.preview).toBe('原有记忆')
  expect(new Set(refs.map(n => n.atMs)).size).toBe(refs.length)
  expect(refs.every(n => n.logicalOrder && n.atMs >= 600 && n.atMs < 1400)).toBe(true)
  const byId = new Map(b.nodes.map(n => [n.id, n]))
  const links = b.edges.filter(e => e.stage === 'expand' && e.to.startsWith('memory-'))
  expect(links).toHaveLength(count)
  expect(links[0]).toMatchObject({ from: 'q', to: 'memory-2', via: 'vector', basis: 'recorded' })
  expect(links[1]).toMatchObject({ from: 'memory-2', to: 'memory-3', via: 'hop', basis: 'recorded' })
  expect(links.every(e => byId.get(e.from)!.atMs < e.atMs && e.atMs === byId.get(e.to)!.atMs)).toBe(true)
  expect(b.edges.some(e => e.to === 'memory-100')).toBe(false)
  expect(b.jevDecisions.find(d => d.nodeId === 'M7')).toMatchObject({
    refNodeId: 'memory-3', verdict: 'keep', segmentId: 't',
  })
  expect(b.edges.some(e => e.from === 'M7' && e.to === 'tail' && e.via === 'assemble')).toBe(true)
  expect(deliveryTime(b, 'memory-3')).toBeGreaterThanOrEqual(3550)
  expect(deliveryTime(b, 'memory-3')).toBeLessThan(3800)
  for (const stage of ['guard', 'rounds']) {
    expect(b.events.filter(e => e.stage === stage)).toEqual(source.events.filter(e => e.stage === stage))
  }
})

test('complete replay keeps legacy bindings and reveals unmatched candidates only at recorded times', () => {
  const raw = roundReplay()
  const legacy = parse(raw)
  expect(completeReplay(legacy)).toEqual(legacy)
  const b = completeReplay(parse({
    ...raw,
    nodes: [...raw.nodes, { id: 'S5', kind: 'memory', stage: 'sieve', label: '仅有候选', alias: 'S5', atMs: 2350 }],
    events: [...raw.events, { stage: 'sieve', type: 'sieve', nodeId: 'S5', atMs: 2740 }],
    jevDecisions: [...raw.jevDecisions, { nodeId: 'S5', verdict: 'dropped' }],
  }))
  const candidates = b.nodes.filter(n => n.memoryStatus === 'unlinked')
  expect(candidates).toHaveLength(1)
  const id = candidates[0].id
  expect(b.edges.some(e => e.to === id)).toBe(false)
  expect(deriveFrame(b, 2349).visibleNodes.has(id)).toBe(false)
  expect(deriveFrame(b, 2350).visibleNodes.has(id)).toBe(true)
  expect(deriveFrame(b, 2739).jev.has('S5')).toBe(false)
  expect(deriveFrame(b, 2740).jev.get('S5')).toBe('dropped')
  expect(deliveryTime(b, id)).toBe(Infinity)
})

test('complete replay admits verified owner previews only and excludes them from exports and offline imports', () => {
  const raw = roundReplay()
  const preview = '合成的所有者预览'
  const secret = '拒绝读取的合成正文'
  const payload = {
    ...raw,
    nodes: raw.nodes.map(n => ({ ...n, preview: secret })),
    memoryDetails: [
      { id: 'memory-1', source: 'plan', status: 'visible', nodeId: 'e1', preview },
      { id: 'memory-2', source: 'reference', status: 'unavailable', label: secret, preview: secret },
      { id: 'memory-3', source: 'candidate', status: 'unlinked', alias: 'S2', decision: 'open', label: secret, preview: secret, via: 'vector' },
      { id: 'memory-4', source: 'plan', status: 'visible', nodeId: 'v1', label: secret, preview: secret },
      { id: 'memory-5', source: 'reference', status: 'visible', nodeId: 's1', label: secret, preview: secret },
    ],
  }
  const owner = parseOwner(payload)
  const b = completeReplay(owner)
  expect(b.nodes.find(n => n.id === 'e1')?.preview).toBe(preview)
  expect(JSON.stringify(b)).not.toContain(secret)
  expect(b.nodes.find(n => n.id === 'memory-2')).toMatchObject({ memoryStatus: 'unavailable', label: '记忆不可用' })
  const unlinked = b.nodes.find(n => n.id === 'memory-3')!
  expect(unlinked.memoryStatus).toBe('unlinked')
  expect(unlinked.atMs).toBeGreaterThanOrEqual(2200)
  expect(b.edges.some(e => e.to === unlinked.id || e.to === 'memory-2')).toBe(false)
  const offline = parse(payload)
  expect(offline.memoryDetails).toBeUndefined()
  for (const stripped of [offline, redactReplay(owner), redactReplay(b)]) {
    for (const marker of ['memoryDetails', 'preview', secret, preview]) {
      expect(JSON.stringify(stripped)).not.toContain(marker)
    }
  }
})

test('online replay lights every owner memory and locates clipped previews on the same map', async ({ page }) => {
  const raw = recording()
  // The compact recording has ten public references. Only the owner inventory contains the remaining eight.
  const extra = Array.from({ length: 7 }, (_, i) => ({
    id: 'ref-' + (i + 4), kind: 'memory', stage: 'expand', atMs: 1050 + i * 40, label: '评审记录 ' + (i + 4),
  }))
  const ids = ['e1', 'e2', 'd1', ...extra.map(n => n.id)]
  const preview = '周四评审已改期'
  const memoryDetails = Array.from({ length: 18 }, (_, i) => ({
    id: 'memory-' + (i + 1), nodeId: ids[i], source: 'plan', status: 'visible', kind: 'claim',
    label: '评审记录 ' + (i + 1), preview: i === 17 ? preview : '核验摘要 ' + (i + 1),
    ...(i >= ids.length ? { via: 'hop', parentId: 'memory-1' } : {}),
    ...(i === 17 ? { kind: 'entity', graphKey: 'entity:minutes' } : {}),
  }))
  await mockTrace(page, { replay: 0, xray: [], all: [] })
  await page.route('**/v1/workspace/usage/calls/*/replay*', r => {
    const owner = new URL(r.request().url()).searchParams.get('graph') === '1'
    return r.fulfill({ json: { ...raw, nodes: [...raw.nodes, ...extra], memoryDetails: owner ? memoryDetails : undefined } })
  })
  await page.route('**/v1/workspace/knowledge/graph*', r => r.fulfill({ json: graph }))
  await page.goto('/observe/trace/' + USAGE_ID + '?tab=replay&replayView=map')
  const stage = page.getByRole('region', { name: /慢动作回放/ })
  const map = stage.getByRole('group', { name: '记忆星图' })
  const cells = map.locator('.sn-cell.memory')
  const slider = stage.getByRole('slider', { name: '回放进度' })
  await expectSingleMap(stage)
  await expect(map.locator('.rp-idle[data-map-key="entity:twin"]')).toHaveCount(1)
  await slider.press('Home')
  await expect(cells).toHaveCount(0)
  await expect(map.locator('[data-rest-id]')).toHaveCount(memoryDetails.length)
  const before = await memoryPositions(map)
  expect(new Set(before.map(p => p.id)).size).toBe(memoryDetails.length)
  await slider.press('End')
  await expect(cells).toHaveCount(memoryDetails.length)
  await expect(cells.locator('.sn-title')).toHaveCount(memoryDetails.length)
  await expect(map.locator('.rp-idle[data-map-key="entity:minutes"]')).toHaveCount(0)
  expect(await memoryPositions(map)).toEqual(before)
  const target = map.locator('.sn-cell.memory[data-spot="memory-18"]')
  await expect(target).toHaveAttribute('data-match', 'entity')
  await expect(target.locator('.sn-title')).toContainText('评审记录 18')
  await expect(target.locator('.sn-excerpt')).toHaveCount(0)
  const search = stage.getByRole('textbox', { name: '图内定位记忆' })
  await search.fill('周四评审')
  await expect(map.locator('.sn-cell.memory[data-found="true"]')).toHaveCount(1)
  await expect(target).toHaveAttribute('data-found', 'true')
  await expect(target.locator('.sn-excerpt')).toHaveText(preview)
  await expect(target.locator('.sn-excerpt')).toBeInViewport()
  await expect(map.locator('.sn-cell.memory[data-spot="ref-4"] .sn-excerpt')).toHaveCount(0)
  await expect(stage.getByRole('complementary', { name: '节点详情' })).toHaveCount(0)
  await search.press('Escape')
  await expect(map.locator('[data-found="true"]')).toHaveCount(0)
  await expect(target.locator('.sn-excerpt')).toHaveCount(0)
  await expect.poll(() => memoryPositions(map)).toEqual(before)
  await expect(stage).not.toContainText(SECRET_LABEL)
})
