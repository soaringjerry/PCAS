import { expect, test, type Page } from '@playwright/test'
import { completeReplay } from '../src/components/observe/replay/completeReplay'
import { memoryTools, roundMemories, toolMemories, toolReturns } from '../src/components/observe/replay/evidence'
import { redactReplay } from '../src/components/observe/replay/exportReplay'
import { deriveFrame } from '../src/components/observe/replay/replayFrame'
import { parseReplayBundle } from '../src/components/observe/replay/types'
import { roundReplay, SECRET_LABEL } from './support/observe-replay'
import { mockTrace, USAGE_ID } from './support/observe-trace'

const ownerOnly = '项目评审时间已调整'
const hit = '评审改到周四下午'
const secret = '受保护的合成记录'

function fixture() {
  const b = roundReplay()
  return {
    ...b,
    nodes: [...b.nodes, { id: 'M7', stage: 'sieve', kind: 'memory', alias: 'M7', label: '评审候选', atMs: 2400 }],
    edges: b.edges.map((e) => ({ ...e, basis: e.id === 'flight-2' ? 'recorded' : 'logical' })),
    jevDecisions: [{ nodeId: 'M7', refNodeId: 'e1', segmentId: 't', verdict: 'keep' }],
    memoryDetails: [
      {
        id: 'memory-1',
        source: 'plan',
        kind: 'entity',
        status: 'visible',
        nodeId: 'e1',
        alias: 'M7',
        preview: ownerOnly,
      },
      { id: 'memory-2', source: 'tool', kind: 'source', status: 'visible', label: '改期邮件', preview: hit },
      { id: 'memory-3', source: 'plan', status: 'visible', nodeId: 'v1', preview: secret },
      { id: 'memory-4', source: 'reference', status: 'unavailable', preview: secret },
      { id: 'memory-5', source: 'tool', status: 'visible', drawer: 'private', preview: secret },
      { id: 'memory-6', source: 'tool', status: 'visible', preview: secret },
    ],
    rounds: b.rounds.map((r) => ({
      ...r,
      tools: r.tools.map((t) => ({
        ...t,
        source: 'both',
        arguments: secret,
        output: secret,
        memoryIds:
          r.round === 1 ? ['memory-1', 'memory-2', 'memory-1', 'memory-3', 'memory-4', 'memory-5', secret] : [],
      })),
    })),
  }
}

function read(raw: unknown, owner = true) {
  const parsed = parseReplayBundle(raw, owner)
  if (!parsed.ok) throw Error(parsed.error)
  return parsed.bundle
}

test('tool references reuse earlier nodes and first appear in the right round before recorded return', () => {
  const b = completeReplay(read(fixture()))
  const node = (id: string) => b.nodes.find((n) => n.id === id)!
  const tool = node('tool-1-1')
  const added = node('memory-2')
  expect(added.memorySource).toBe('tool')
  expect(added.atMs).toBeGreaterThan(tool.atMs)
  expect(added.atMs).toBeLessThan(b.edges.find((e) => e.id === 'flight-2')!.atMs)
  expect(b.edges.some((e) => e.to === added.id)).toBe(false)
  const prior = deriveFrame(b, tool.atMs - 1)
  expect(toolMemories(b, tool, prior)).toEqual([])
  expect(memoryTools(b, node('e1'), prior)).toEqual([])
  expect(roundMemories(b, 1, deriveFrame(b, tool.atMs))).toEqual([node('e1')])
  const now = deriveFrame(b, added.atMs)
  expect(roundMemories(b, 1, now)).toEqual([node('e1'), added])
  expect(memoryTools(b, added, now)).toEqual([tool])
  expect(toolReturns(b, tool, now)).toEqual([])
  expect(toolReturns(b, tool)).toEqual([node('round-2')])
  expect(toolReturns(b, node('tool-2-1'))).toEqual([])
})

test('clipped tool and round nodes are restored from recorded dispatches, without guessing destinations', () => {
  const raw = fixture()
  const removed = new Set(['tool-1-1', 'round-2', 'tool-2-1'])
  const first = raw.rounds[0].tools[0]
  const b = completeReplay(
    read({
      ...raw,
      nodes: raw.nodes.filter((n) => !removed.has(n.id)),
      edges: raw.edges.filter((e) => !removed.has(e.from) && !removed.has(e.to)),
      events: raw.events.filter((e) => !('kind' in e) || ('nodeId' in e && !removed.has(e.nodeId))),
      rounds: [
        { ...raw.rounds[0], tools: [first, { ...first, memoryIds: ['memory-2'] }] },
        ...raw.rounds.slice(1),
        { round: 4, toolCount: 9 },
      ],
    }),
  )
  const restored = ['round-1', 'tool-1-1', 'tool-1-2', 'round-2', 'tool-2-1', 'round-3'].map(
    (id) => b.nodes.find((n) => n.id === id)!,
  )
  expect(restored.every((n, i) => !i || n.atMs > restored[i - 1].atMs)).toBe(true)
  expect(b.nodes.some((n) => n.id === 'round-4')).toBe(false)
  expect(new Set(b.nodes.map((n) => n.id)).size).toBe(b.nodes.length)
  expect(toolMemories(b, restored[1]).map((n) => n.id)).toEqual(['e1', 'memory-2'])
  expect(toolMemories(b, restored[2]).map((n) => n.id)).toEqual(['memory-2'])
  expect(roundMemories(b, 1)).toHaveLength(2)
  expect(b.edges.some((e) => e.via === 'append')).toBe(false)
})

test('offline input and redacted exports cannot bind tools to owner-only source identities', () => {
  const raw = fixture()
  const online = read(raw)
  expect(online.rounds![0].tools[0].memoryIds).toEqual(['memory-1', 'memory-2'])
  expect(online.rounds![1].tools[0].memoryIds).toEqual([])
  expect(JSON.stringify(online)).not.toContain(secret)
  for (const b of [read(raw, false), redactReplay(online), redactReplay(completeReplay(online))]) {
    for (const key of ['memoryIds', 'memoryDetails', 'preview', secret, ownerOnly, hit])
      expect(JSON.stringify(b)).not.toContain(key)
    expect(roundMemories(completeReplay(b), 1)).toEqual([])
  }
})

test('the inspector connects JEV and memory to the exact tool, its sources and its receiving round', async ({
  page,
}) => {
  await mockTrace(page, { replay: 0, xray: [], all: [] })
  await page.route('**/v1/workspace/usage/calls/*/replay*', (r) => r.fulfill({ json: fixture() }))
  await page.goto('/observe/trace/' + USAGE_ID + '?tab=replay&replayView=map')
  const stage = page.getByRole('region', { name: /慢动作回放/ })
  const detail = stage.getByRole('complementary', { name: '节点详情' })
  await stage.getByRole('slider', { name: '回放进度' }).press('End')
  await stage.getByRole('button', { name: /JEV/ }).click()
  await stage
    .getByRole('complementary', { name: 'JEV 筛选' })
    .getByRole('button', { name: /评审候选/ })
    .click()
  await expect(detail.getByText(ownerOnly)).toBeVisible()
  await detail.getByRole('button', { name: /组会 ↗/ }).click()
  await expect(detail.getByText(ownerOnly)).toBeVisible()
  await detail.getByRole('button', { name: /第 1 轮 · 档案员/ }).click()
  await expect(detail).toContainText('命中 2 条')
  await expect(detail.getByText(hit)).toBeVisible()
  await detail.getByRole('button', { name: /工具消息带入第 2 轮/ }).click()
  await expect(detail).toContainText('带入本轮的工具消息')
  await expect(detail).toContainText('未记录可确认的回流')
  await expect(detail).toContainText('执行失败')
  await detail.getByRole('button', { name: /改期邮件 ↗/ }).click()
  await expect(detail.getByText(hit)).toBeVisible()
  await expect(stage.locator('[data-node-id="memory-2"]')).toHaveAttribute('aria-pressed', 'true')
  for (const text of [secret, SECRET_LABEL]) await expect(stage).not.toContainText(text)
})

const key1 = '1'.repeat(32)
const key2 = '2'.repeat(32)
const protectedKey = 'a'.repeat(32)
const currentKey = 'b'.repeat(32)
const original = '完整的合成记忆正文。'.repeat(25) + '最后一行，不能截断。'
const locked = '仅供有权查看的用户读取的合成原件'

function originals() {
  const raw = fixture()
  return {
    ...raw,
    nodes: raw.nodes.map((n) => (n.id === 'v1' ? { ...n, attrs: { recordedCount: 3, currentCount: 1 } } : n)),
    memoryDetails: raw.memoryDetails.map((m, i) => ({
      ...m,
      detailKey: [key1, key2][i] ?? protectedKey,
      text: secret,
    })),
  }
}

async function openOriginals(page: Page) {
  await mockTrace(page, { replay: 0, xray: [], all: [] })
  await page.route('**/v1/workspace/usage/calls/*/replay?graph=1', (r) => r.fulfill({ json: originals() }))
  const requests: unknown[] = []
  const guardRequests: string[] = []
  await page.route('**/v1/workspace/usage/calls/*/replay/guard/*', (r) => {
    guardRequests.push(r.request().method())
    return r.fulfill({
      json: {
        drawer: 'vault',
        recordedCount: 3,
        currentCount: 1,
        items: [
          { kind: 'claim', detailKey: protectedKey, source: 'recorded', title: secret, text: secret },
          { kind: 'source', detailKey: currentKey, source: 'current' },
        ],
      },
    })
  })
  await page.route('**/v1/workspace/usage/calls/*/replay/memory', (r) => {
    const body = r.request().postDataJSON()
    requests.push(body)
    if (body.detailKey === key1)
      return r.fulfill({
        json: {
          kind: 'entity',
          drawer: 'work',
          version: 2,
          title: '原始日程',
          text: original,
          sources: [{ title: '异议邮件', version: 3, excerpt: '直到周五才方便', stance: 'refutes' }],
        },
      })
    if (body.detailKey === key2)
      return r.fulfill({
        json: { kind: 'source', drawer: 'public', version: 7, title: '改期通知', text: '合成的邮件全文' },
      })
    if (body.reveal && body.detailKey === protectedKey)
      return r.fulfill({ json: { drawer: 'vault', kind: 'claim', version: 4, text: locked } })
    return r.fulfill({ status: 403, json: { message: secret } })
  })
  await page.goto('/observe/trace/' + USAGE_ID + '?tab=replay&replayView=map')
  const stage = page.getByRole('region', { name: /慢动作回放/ })
  const detail = stage.getByRole('complementary', { name: '节点详情' })
  await stage.getByRole('slider', { name: '回放进度' }).press('End')
  return { stage, detail, requests, guardRequests }
}

test('only visible owner references carry the opaque locator and it never enters an export', () => {
  const raw = originals()
  const b = read(raw)
  expect(b.memoryDetails?.map((m) => m.detailKey).filter(Boolean)).toEqual([key1, key2])
  expect(JSON.stringify(b)).not.toContain(secret)
  for (const stripped of [read(raw, false), redactReplay(b), redactReplay(completeReplay(b))]) {
    for (const marker of ['detailKey', key1, key2, protectedKey]) expect(JSON.stringify(stripped)).not.toContain(marker)
  }
})

test('JEV reads the exact original, follows a tool source and restores the previous inspector', async ({ page }) => {
  const { stage, detail, requests, guardRequests } = await openOriginals(page)
  expect(requests).toEqual([])
  await stage.getByRole('button', { name: /JEV/ }).click()
  await stage
    .getByRole('complementary', { name: 'JEV 筛选' })
    .getByRole('button', { name: /评审候选/ })
    .click()
  await expect(detail.getByLabel('记忆原文')).toContainText(original)
  await detail.getByText('来源片段', { exact: false }).click()
  await expect(detail.getByText('直到周五才方便')).toBeVisible()
  await detail.getByRole('button', { name: /第 1 轮 · 档案员/ }).click()
  await expect(detail).not.toContainText(original)
  await detail.getByRole('button', { name: /改期邮件 ↗/ }).click()
  await expect(detail.getByText('合成的邮件全文')).toBeVisible()
  const back = detail.getByRole('button', { name: '返回上一个节点' })
  await back.click()
  await expect(detail).toContainText('命中 2 条')
  await back.click()
  await expect(detail).toContainText(original)
  expect(requests).toEqual([{ detailKey: key1 }, { detailKey: key2 }, { detailKey: key1 }])
  expect(guardRequests).toHaveLength(0)
  expect(await stage.innerHTML()).not.toContain(key1)
})

test('guard counts and safe items are distinct, and only explicit reveal can request protected text', async ({
  page,
}) => {
  const { stage, detail, requests, guardRequests } = await openOriginals(page)
  expect(guardRequests).toHaveLength(0)
  await stage.locator('[data-node-id="v1"]').click()
  await expect(detail).toContainText('可核对条目 · 2')
  await expect(detail).toContainText('当时过滤 3 次')
  await expect(detail).toContainText('回看时隐藏 1 条引用')
  expect(guardRequests).toEqual(['GET'])
  expect(requests).toHaveLength(0)
  await expect(stage).not.toContainText(locked)
  await detail.getByRole('button', { name: '查看原文', exact: true }).first().click()
  await expect(detail.getByText(locked)).toBeVisible()
  expect(requests).toEqual([{ detailKey: protectedKey, reveal: true }])
  await detail.getByRole('button', { name: '查看全部原文' }).click()
  await expect(detail).toContainText('当前账号无权')
  expect(requests[1]).toEqual({ detailKey: currentKey, reveal: true })
  expect(await stage.innerHTML()).not.toContain(protectedKey)
  await expect(stage).not.toContainText(secret)
  const pending = page.waitForEvent('download')
  await stage.getByTitle('导出脱敏 JSON').click()
  const download = await pending
  const file = await download.createReadStream()
  const chunks: Buffer[] = []
  for await (const chunk of file) chunks.push(chunk)
  const saved = Buffer.concat(chunks).toString('utf8')
  expect(JSON.parse(saved).schema).toBe('coyume.replay/v1')
  for (const marker of [locked, 'detailKey', 'memoryDetails', protectedKey, key1, secret]) {
    expect(saved).not.toContain(marker)
  }
  await detail.getByRole('button', { name: '隐藏全部原文' }).click()
  await expect(stage).not.toContainText(locked)
  await page.keyboard.press('Escape')
  await stage.locator('[data-node-id="v1"]').click()
  await expect(detail).toContainText('可核对条目 · 2')
  await expect(stage).not.toContainText(locked)
  expect(requests).toHaveLength(2)
})

test('offline replays cannot query owner originals or guard items even with injected locators', async ({ page }) => {
  const { stage, detail, requests, guardRequests } = await openOriginals(page)
  await stage.getByTitle('加载离线 JSON').click()
  await page.getByLabel('粘贴回放 JSON').fill(JSON.stringify({ ...originals(), id: 'offline' }))
  await page.getByRole('button', { name: '载入', exact: true }).click()
  await expect(stage.getByText('回到在线数据', { exact: false })).toBeVisible()
  await stage.getByRole('slider', { name: '回放进度' }).press('End')
  await stage.locator('[data-node-id="e1"]').click()
  await expect(detail).toContainText('离线回放不包含原文')
  await page.keyboard.press('Escape')
  await stage.locator('[data-node-id="v1"]').click()
  await expect(detail).toContainText('离线回放不包含受保护')
  expect([...requests, ...guardRequests]).toEqual([])
})

test('a drawer change cannot reveal a protected body through a normal memory reader', async ({ page }) => {
  const { stage, detail } = await openOriginals(page)
  await page.route('**/v1/workspace/usage/calls/*/replay/memory', (r) =>
    r.fulfill({
      json: {
        kind: 'claim',
        drawer: 'private',
        title: secret,
        text: locked,
        version: 2,
      },
    }),
  )
  await stage.locator('[data-node-id="e1"]').click()
  await expect(detail).toContainText('无法核对本次使用的原版本')
  for (const value of [locked, secret]) await expect(stage).not.toContainText(value)
  await page.keyboard.press('Escape')
  await page.route('**/v1/workspace/usage/calls/*/replay/memory', (r) =>
    r.fulfill({
      json: {
        kind: 'source',
        drawer: 'work',
        title: '仅有标题的文件',
        text: '',
        version: 2,
      },
    }),
  )
  await stage.locator('[data-node-id="memory-2"]').click()
  await expect(detail).toContainText('仅有标题的文件')
  await expect(detail).toContainText('未保存可读正文')
})
