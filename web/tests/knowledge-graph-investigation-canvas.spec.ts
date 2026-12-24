import { expect, test } from '@playwright/test'
import type { State } from '../src/domain/types'
import { graphNeighborhood } from '../src/components/graph/graphFocus'
import { noSidewaysScroll } from './support/layout'

const at = '2026-12-10T09:00:00Z'

function baseState(): State {
  return {
    version: 1,
    revision: 1,
    budgetUsage: 0,
    settings: {
      dailyBudget: 10,
      autoAccept: false,
      wakeIdeas: false,
      followUps: false,
      dailyReviewAt: '09:00',
      timezone: 'Asia/Shanghai',
    },
    tasks: [],
    ideas: [],
    projects: [],
    memories: [],
    memoryTotal: 6,
    candidates: [],
    docs: [],
    runs: [],
    samples: [],
    sources: [],
    jobs: [],
    notices: [],
    activity: [],
    excludedMemories: {},
    agents: [
      {
        id: 'model',
        name: 'GPT',
        enabled: true,
        available: true,
        default: true,
        channel: 'api',
        note: '',
        inputPrice: 0,
        outputPrice: 0,
        maxOutput: 100,
        memoryKinds: ['fact'],
        includeInferred: false,
      },
    ],
  }
}

test('关系图谱案板侦查：机构节点、零孤立连线、全库1-2跳展开、查暗线与侦探洞察反馈及移动端零溢出', async ({ page }) => {
  const errors: string[] = []
  page.on('pageerror', (e) => errors.push(e.message))

  let feedbackAction = ''
  let weaveCalled = false
  let detectiveCalled = false
  let actCalled = false
  let edgeCorrectionAction = ''
  let searchCalled = false

  const stats = {
    totalMemories: 4855,
    semanticCount: 2411,
    episodicCount: 2263,
    referenceCount: 181,
    entityCount: 740,
    projectCount: 38,
    organizationCount: 12,
    peopleCount: 44,
    placeCount: 18,
    areaCount: 9,
    topicCount: 619,
    sourceCount: 920,
    deadlineCount: 5,
    requirementCount: 4,
    signalCount: 0,
    patternCount: 1,
  }

  const graphFixture = {
    stats,
    nodes: [
      { key: 'entity:e-alex', kind: 'person', name: 'Alex Chen', count: 4, degree: 3, entityId: 'e-alex', communityId: 0, communityName: 'AcmeLabs 创业圈', hasAlert: true, woven: true },
      { key: 'entity:e-nv', kind: 'organization', name: 'NovaVoice', count: 6, degree: 3, entityId: 'e-nv', communityId: 0, communityName: 'AcmeLabs 创业圈', woven: true },
      { key: 'entity:e-acmelabs', kind: 'project', name: 'AcmeLabs', count: 14, degree: 3, entityId: 'e-acmelabs', communityId: 0, communityName: 'AcmeLabs 创业圈', woven: true },
      { key: 'entity:e-Pulse', kind: 'project', name: 'Pulse', count: 8, degree: 2, entityId: 'e-Pulse', communityId: 0, communityName: 'AcmeLabs 创业圈', woven: true },
      { key: 'entity:e-c1', kind: 'topic', name: '语音评测', count: 5, degree: 1, entityId: 'e-c1', communityId: 1, communityName: '语音研究', woven: true },
      { key: 'entity:e-c2', kind: 'topic', name: '低延迟流', count: 5, degree: 1, entityId: 'e-c2', communityId: 1, communityName: '语音研究', woven: true },
      { key: 'entity:e-c3', kind: 'topic', name: '音频编码', count: 4, degree: 1, entityId: 'e-c3', communityId: 1, communityName: '语音研究', woven: true },
      { key: 'entity:e-c4', kind: 'place', name: '墨尔本', count: 6, degree: 1, entityId: 'e-c4', communityId: 1, communityName: '语音研究', woven: true },
    ],
    edges: [
      {
        id: 'rel-1',
        source: 'entity:e-alex',
        target: 'entity:e-nv',
        weight: 3,
        score: 9.5,
        pmi: 4.8,
        channelCount: 2,
        kind: 'relation',
        relationType: 'represents',
        epistemicTier: 'inferred',
        label: '代表 NovaVoice 对接',
        evidenceQuote: 'Alex Chen 代表 NovaVoice 跟进创业额度',
        confidence: 0.96,
        evidenceCount: 3,
        evidenceClaimIds: ['mem-k1'],
      },
      {
        source: 'entity:e-nv',
        target: 'entity:e-acmelabs',
        weight: 3,
        score: 9.2,
        pmi: 4.5,
        channelCount: 2,
        kind: 'relation',
        relationType: 'funds_or_grants',
        epistemicTier: 'fact',
        label: '授额 2000 credits',
        validFrom: '2026-09-14',
        validTo: '2026-12-13',
        confidence: 0.94,
        evidenceCount: 2,
      },
      {
        source: 'entity:e-Pulse',
        target: 'entity:e-acmelabs',
        weight: 4,
        score: 8.8,
        kind: 'hierarchy',
        relationType: 'part_of',
        epistemicTier: 'fact',
        label: '旗下语音产品',
        confidence: 0.92,
      },
      {
        source: 'entity:e-alex',
        target: 'entity:e-Pulse',
        weight: 1,
        score: 4.2,
        kind: 'hypothesis',
        relationType: 'related_to',
        epistemicTier: 'hypothesis',
        label: '额度到期断崖预警',
        confidence: 0.87,
        evidenceCount: 3,
      },
    ],
    communities: [
      { id: 0, name: 'AcmeLabs 创业圈', count: 4 },
      { id: 1, name: '语音研究', count: 4 },
    ],
    months: ['2026-09', '2026-10', '2026-11', '2026-12'],
    totalNodes: 740,
    totalEdges: 4,
    maxWeight: 4,
    truncated: true,
    orphanCount: 0,
    hierarchyEdgeCount: 1,
    typedEdgeCount: 2,
    selectorEdgeCount: 1,
    hypothesisEdgeCount: 1,
    activeInsightCount: 1,
    wovenEntityCount: 4,
    unknownEntityCount: 12,
    selfNodeHidden: true,
    selfNodeName: 'Jordan Lin',
  }

  const alexDossier = {
    node: { key: 'entity:e-alex', kind: 'person', name: 'Alex Chen', path: 'people/Alex Chen.md', entityId: 'e-alex', count: 4 },
    earliestAt: '2026-09-14T00:00:00Z',
    latestAt: at,
    layerBreakdown: { semantic: 0, episodic: 4, reference: 0 },
    monthlyActivity: [
      { month: '2026-09', count: 1 },
      { month: '2026-12', count: 3 },
    ],
    selectors: [
      { kind: 'email_address', value: 'alex@novavoice.example' },
      { kind: 'email_domain', value: 'novavoice.example' },
    ],
    typedRelations: [
      {
        key: 'entity:e-nv',
        kind: 'organization',
        name: 'NovaVoice',
        sharedCount: 3,
        relationType: 'represents',
        epistemicTier: 'fact',
        label: '代表 NovaVoice 对接',
        direction: 'out',
        evidenceCount: 3,
      },
    ],
    relatedNodes: [
      { key: 'entity:e-acmelabs', kind: 'project', name: 'AcmeLabs', sharedCount: 2 },
      { key: 'entity:e-Pulse', kind: 'project', name: 'Pulse', sharedCount: 1 },
    ],
    memories: [
      {
        id: 'mem-k1',
        text: '在 2026 年 9 月 14 日的历史邮件中，Alex Chen 确认已向 jordan@acmelabs.example 充值 2,000 credits，有效至 2026 年 12 月 13 日。',
        kind: 'fact',
        category: 'event',
        memoryLayer: 'episodic',
        expressedAt: at,
        sourceCount: 2,
      },
    ],
    totalMemories: 4,
  }

  let activeInsights = [
    {
      id: 'ins-cliff-1',
      kind: 'silence_cliff',
      kindLabel: '沉默断崖 / 临期预警',
      title: 'NovaVoice 2,000 credits 即将于 12 月 13 日到期',
      summary: 'Alex 曾于 9 月为 AcmeLabs 充值 2,000 credits 并于近期询问用量下降原因，但距到期仅剩 2 天。',
      actionHint: '建议尽快回复 Alex 说明 Pulse 试点进展并申请额度延期。',
      entityId: 'e-alex',
      entityKey: 'entity:e-alex',
      entityName: 'Alex Chen',
      entityKind: 'person',
      secondaryEntityId: 'e-nv',
      secondaryEntityKey: 'entity:e-nv',
      secondaryEntityName: 'NovaVoice',
      secondaryEntityKind: 'organization',
      sampleCount: 3,
      counterexampleCount: 0,
      windowDays: 90,
      confidence: 0.91,
      state: 'active',
      metrics: { days_since_last: 1 },
      evidence: [
        { sourceId: 's-1', at: '2026-09-14', connector: 'gmail', title: 'NovaVoice Startup Credits', excerpt: '已向 jordan@acmelabs.example 充值 2,000 credits，有效至 2026-12-13' },
        { sourceId: 's-2', at: '2026-12-10', connector: 'gmail', title: 'Checking in on usage', excerpt: '观察到 NovaVoice 使用量下降，希望了解进展' },
      ],
      createdAt: at,
      updatedAt: at,
    },
  ]

  await page.route('**/v1/**', async (route) => {
    const url = new URL(route.request().url())
    const p = url.pathname
    if (p === '/v1/workspace') return route.fulfill({ json: baseState() })
    if (p === '/v1/workspace/handover') return route.fulfill({ json: { body: '', builtAt: '', stale: false } })
    if (p === '/v1/workspace/memory-groups') return route.fulfill({ json: { items: [] } })
    if (p === '/v1/workspace/memory-facets') return route.fulfill({ json: { groups: [], people: [], places: [] } })
    if (p === '/v1/workspace/memories') return route.fulfill({ json: { items: [], next: '', total: 0 } })
    if (p === '/v1/workspace/roles' || p === '/v1/workspace/situation') return route.fulfill({ status: 404, json: {} })
    if (p === '/v1/workspace/knowledge/graph') return route.fulfill({ json: graphFixture })
    if (p === '/v1/workspace/knowledge/node') return route.fulfill({ json: alexDossier })
    if (p === '/v1/workspace/knowledge/subgraph') {
      return route.fulfill({
        json: {
          centerKey: 'entity:e-alex',
          centerName: 'Alex Chen',
          hops: Number(url.searchParams.get('hops') || 2),
          nodes: graphFixture.nodes,
          edges: graphFixture.edges,
          communities: graphFixture.communities,
        },
      })
    }
    if (p === '/v1/workspace/knowledge/path') {
      return route.fulfill({
        json: {
          fromKey: 'entity:e-alex',
          toKey: 'entity:e-Pulse',
          found: true,
          hops: 2,
          nodes: [graphFixture.nodes[0], graphFixture.nodes[1], graphFixture.nodes[2], graphFixture.nodes[3]],
          edges: [graphFixture.edges[0], graphFixture.edges[1], graphFixture.edges[2]],
          semanticSimilarity: 0.84,
          semanticBridge: true,
        },
      })
    }
    if (p === '/v1/workspace/knowledge/search') {
      searchCalled = true
      return route.fulfill({
        json: {
          items: [
            { key: 'entity:e-alex', entityId: 'e-alex', kind: 'person', name: 'Alex Chen', count: 4 },
            { key: 'entity:e-offcanvas', entityId: 'e-offcanvas', kind: 'organization', name: 'OffCanvas Lab', count: 2 },
          ],
        },
      })
    }
    if (p === '/v1/workspace/knowledge/edge-evidence') {
      return route.fulfill({
        json: {
          items: [
            { claimId: 'mem-k1', text: '原始邮件证据：Alex Chen 确认向 jordan@acmelabs.example 充值 2,000 credits。', connector: 'gmail', expressedAt: at },
          ],
        },
      })
    }
    if (p === '/v1/workspace/knowledge/relations/rel-1') {
      const body = route.request().postDataJSON() as { action?: string }
      edgeCorrectionAction = body.action ?? ''
      return route.fulfill({ json: { ok: true } })
    }
    if (p === '/v1/workspace/knowledge/insights/ins-cliff-1/act') {
      actCalled = true
      activeInsights = activeInsights.map((i) => ({ ...i, actionItemId: 'task-created-1' }))
      return route.fulfill({ json: { insight: activeInsights[0], item: { id: 'task-created-1', title: '处理 credits' } } })
    }
    if (p === '/v1/workspace/knowledge/insights') {
      const st = url.searchParams.get('state') || 'active'
      return route.fulfill({ json: { insights: st === 'active' ? activeInsights : [] } })
    }
    if (p === '/v1/workspace/knowledge/insights/ins-cliff-1/feedback') {
      const body = route.request().postDataJSON() as { action?: string }
      feedbackAction = body.action ?? ''
      activeInsights = []
      return route.fulfill({ json: { id: 'ins-cliff-1', state: 'confirmed' } })
    }
    if (p === '/v1/workspace/knowledge/weave') {
      weaveCalled = true
      return route.fulfill({
        json: {
          entitiesWoven: 4,
          relationsSaved: 3,
          curationsSaved: 1,
          selectorsSynced: 2,
          coverageWoven: 4,
          coverageTotal: 740,
          model: 'test-model',
        },
      })
    }
    if (p === '/v1/workspace/knowledge/detective/run') {
      detectiveCalled = true
      return route.fulfill({
        json: {
          candidatesMined: 2,
          insightsSaved: 1,
          hypothesesLinked: 1,
          model: 'test-model',
          insights: [...activeInsights, { ...activeInsights[0], id: 'already-confirmed', title: '已确认的历史线索', state: 'confirmed' }],
        },
      })
    }
    return route.fulfill({ status: 404, json: { error: 'unhandled', path: p } })
  })

  await page.emulateMedia({ colorScheme: 'light' })
  await page.goto('/library?tab=repo&view=graph')

  // 1. Organization pill, Community 0 badge (P1-14), unknown entity pill, top detective lead strip & zero-orphan nodes
  await expect(page.getByRole('button', { name: /机构 1/ })).toBeVisible()
  await expect(page.getByRole('button', { name: /待定型 12/ })).toBeVisible()
  await expect(page.getByRole('img', { name: '全景交互知识图谱' })).toContainText('AcmeLabs 创业圈')
  await expect(page.getByRole('img', { name: '全景交互知识图谱' })).toContainText('NovaVoice')
  await expect(page.getByRole('img', { name: '全景交互知识图谱' })).toContainText('Alex Chen')
  await expect(page.getByRole('button', { name: /已去中心/ })).toBeVisible()
  await expect(page.getByRole('region', { name: '首要侦探线索' })).toContainText('NovaVoice 2,000 credits 即将于 12 月 13 日到期')

  // 2. Full-DB search shows off-canvas badge & local hit -> opens dossier with selectors & typed relations
  const searchBox = page.getByLabel('搜索图谱节点')
  await searchBox.fill('Alex')
  await expect(page.getByRole('listbox')).toContainText('OffCanvas Lab')
  await expect(page.getByRole('listbox')).toContainText('全库展开')
  expect(searchCalled).toBe(true)
  await searchBox.press('Enter')
  const drawer = page.getByRole('complementary', { name: '节点知识档案' })
  await expect(drawer).toBeVisible()
  await expect(drawer).toContainText('alex@novavoice.example')
  await expect(drawer).toContainText('代表 NovaVoice 对接')

  // Two-hop focus uses actual graph distance. The four unconnected nodes stay dim.
  const distant = page.locator('.gkg-node[data-hop="2"]')
  await expect(distant).toHaveCount(1)
  await expect(distant.first()).toContainText('AcmeLabs')
  await page.getByRole('button', { name: '二跳 1' }).click()
  await expect(distant).toHaveCount(0)
  await page.getByRole('button', { name: '二跳 1' }).click()
  await expect(distant).toHaveCount(1)
  await page.getByRole('button', { name: '放大图谱' }).click()
  await expect(page.locator('.gkg-zoom-pct')).toHaveText('122%')
  await page.getByRole('button', { name: '重置视角' }).click()
  await expect(page.locator('.gkg-zoom-pct')).toHaveText('100%')
  // System and PCAS preferences both reach a mounted graph. A local switch never writes the app theme.
  const stage = page.locator('.gkg-stage')
  await expect(stage).toHaveAttribute('data-stage', 'light')
  await expect(stage).toHaveCSS('background-image', 'none')
  await expect(stage.locator('radialGradient, filter')).toHaveCount(0)
  await page.emulateMedia({ colorScheme: 'dark' })
  await expect(stage).toHaveAttribute('data-stage', 'dark')
  await page.evaluate(() => { document.documentElement.dataset.theme = 'light' })
  await expect(stage).toHaveAttribute('data-stage', 'light')
  await page.getByRole('button', { name: '切换深色画布' }).click()
  await expect(stage).toHaveAttribute('data-stage', 'dark')
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'light')
  await page.getByRole('button', { name: '切换浅色画布' }).click()
  await expect(stage).toHaveAttribute('data-stage', 'light')
  await expect(drawer).toBeVisible()
  await expect(page.locator('.gkg-node.selected')).toContainText('Alex Chen')

  // 2b. Click the inferred relation verb pill -> verify live /edge-evidence + one-click confirm
  await page.locator('.gkg-edge-pill-g', { hasText: '代表 NovaVoice 对接' }).click()
  const edgeSheet = page.getByRole('region', { name: '关系边证据卡片' })
  await expect(edgeSheet).toBeVisible()
  await expect(edgeSheet).toContainText('AI 推演关系边')
  await expect(edgeSheet).toContainText('原始邮件证据：Alex Chen 确认向 jordan@acmelabs.example 充值 2,000 credits')
  await edgeSheet.getByRole('button', { name: /确认为事实/ }).click()
  expect(edgeCorrectionAction).toBe('confirm')

  // 3. Expand full-DB 1-2 hop Investigation Board
  await drawer.getByRole('button', { name: /展开全库案板/ }).click()
  await expect(page.getByText(/案板侦查：/)).toBeVisible()
  await expect(page.getByRole('button', { name: /返回全景星图/ })).toBeVisible()
  await page.getByRole('button', { name: /返回全景星图/ }).click()

  // Close node drawer so stage controls are clear
  await drawer.getByRole('button', { name: '关闭节点档案' }).click()

  // 4. Find Hidden Path + semantic bridge card
  await page.getByRole('button', { name: /查暗线/ }).click()
  await page.getByLabel('暗线起点实体').selectOption('entity:e-alex')
  await page.getByLabel('暗线终点实体').selectOption('entity:e-Pulse')
  await page.getByRole('button', { name: '查找关系链' }).click()
  await expect(page.getByText(/找到.*2 跳.*关系链/)).toBeVisible()
  await expect(page.getByText(/84%.*跨界语义暗桥/)).toBeVisible()

  // 5. Open Detective Insights drawer, inspect evidence, run AI weave & detective, confirm insight
  await page.getByRole('button', { name: /情报洞察/ }).click()
  const dialog = page.getByRole('dialog', { name: '图谱情报洞察与 AI 编织' })
  await expect(dialog).toBeVisible()
  await expect(dialog).toContainText('NovaVoice 2,000 credits 即将于 12 月 13 日到期')

  await dialog.getByRole('button', { name: /原始证据链/ }).click()
  await expect(dialog).toContainText('已向 jordan@acmelabs.example 充值 2,000 credits')

  await dialog.getByRole('button', { name: /AI 编织/ }).click()
  await expect(dialog).toContainText('新织入 3 条有向关系边、1 条整理建议')
  expect(weaveCalled).toBe(true)

  await dialog.getByRole('button', { name: /运行侦探扫描/ }).click()
  await expect(dialog).toContainText('侦探扫描完成')
  expect(detectiveCalled).toBe(true)
  await expect(dialog).not.toContainText('已确认的历史线索')

  await dialog.getByRole('button', { name: /转为待办/ }).click()
  await expect(dialog).toContainText('已将该洞察转为工作室待办事项')
  expect(actCalled).toBe(true)

  await dialog.getByRole('button', { name: /一针见血/ }).click()
  await expect(dialog).toContainText('已认同为真实认知')
  expect(feedbackAction).toBe('confirm')

  await dialog.getByRole('button', { name: '关闭情报中心' }).click()

  // 6. Mobile 390px zero horizontal overflow
  await page.setViewportSize({ width: 390, height: 844 })
  await noSidewaysScroll(page, 'knowledge graph v2 mobile 390px')
  const options = page.getByRole('button', { name: '图谱选项' })
  await expect(options).toHaveAttribute('aria-expanded', 'false')
  await options.click()
  await expect(page.getByRole('button', { name: /机构 1/ })).toBeVisible()
  await expect(page.getByRole('button', { name: /查暗线/ })).toBeVisible()
  await noSidewaysScroll(page, 'expanded graph controls at 390px')
  await options.click()

  await page.goto('/library?tab=repo&view=graph&q=Alex%20Chen&replayUsageId=sample-usage')
  await expect(page.getByRole('link', { name: '返回回放' })).toHaveAttribute('href', '/observe/trace/sample-usage?tab=replay')
  await expect(page.locator('.gkg-node.selected')).toContainText('Alex Chen')
  await noSidewaysScroll(page, 'selected replay entity at 390px')
  await drawer.getByRole('button', { name: '关闭节点档案' }).click()
  await searchBox.fill('a')
  await searchBox.press('ArrowDown')
  await expect(page.getByRole('option', { selected: true })).toContainText('NovaVoice')
  await searchBox.press('Escape')
  await expect(page.getByRole('listbox')).toHaveCount(0)
  expect(errors).toEqual([])
})

test('network distance ignores repeated edges, cycles, and unrelated components', () => {
  const links = [['a','b'], ['c','a'], ['b','c'], ['b','d'], ['d','b'], ['c','d'], ['d','e'], ['f','g']]
    .map(([source, target], i) => ({ id: 'r-' + i, source, target, weight: 1 }))
  const { near, outer, secondEdges } = graphNeighborhood('a', links)
  expect([...near]).toEqual(['a', 'b', 'c'])
  expect([...outer]).toEqual(['d'])
  expect([...secondEdges]).toEqual(['r-3', 'r-4', 'r-5'])
  expect(graphNeighborhood('', links).near.size).toEqual(0)
})
