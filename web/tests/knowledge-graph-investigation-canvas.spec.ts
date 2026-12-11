import { expect, test } from '@playwright/test'
import type { State } from '../src/domain/types'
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
      { key: 'entity:e-kayee', kind: 'person', name: 'Ka Yee Lafee Lo', count: 4, degree: 3, entityId: 'e-kayee', communityId: 1, communityName: 'COYUME 创业圈', hasAlert: true, woven: true },
      { key: 'entity:e-sm', kind: 'organization', name: 'Speechmatics', count: 6, degree: 3, entityId: 'e-sm', communityId: 1, communityName: 'COYUME 创业圈', woven: true },
      { key: 'entity:e-coyume', kind: 'project', name: 'COYUME', count: 14, degree: 3, entityId: 'e-coyume', communityId: 1, communityName: 'COYUME 创业圈', woven: true },
      { key: 'entity:e-yufolo', kind: 'project', name: 'yufolo', count: 8, degree: 2, entityId: 'e-yufolo', communityId: 1, communityName: 'COYUME 创业圈', woven: true },
    ],
    edges: [
      {
        source: 'entity:e-kayee',
        target: 'entity:e-sm',
        weight: 3,
        score: 9.5,
        pmi: 4.8,
        channelCount: 2,
        kind: 'relation',
        relationType: 'represents',
        epistemicTier: 'fact',
        label: '代表 Speechmatics 对接',
        confidence: 0.96,
        evidenceCount: 3,
      },
      {
        source: 'entity:e-sm',
        target: 'entity:e-coyume',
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
        source: 'entity:e-yufolo',
        target: 'entity:e-coyume',
        weight: 4,
        score: 8.8,
        kind: 'hierarchy',
        relationType: 'part_of',
        epistemicTier: 'fact',
        label: '旗下语音产品',
        confidence: 0.92,
      },
      {
        source: 'entity:e-kayee',
        target: 'entity:e-yufolo',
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
    communities: [{ id: 1, name: 'COYUME 创业圈', colorIndex: 0, nodeCount: 4 }],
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
    selfNodeHidden: true,
    selfNodeName: 'Yifan Wu',
  }

  const kayeeDossier = {
    node: { key: 'entity:e-kayee', kind: 'person', name: 'Ka Yee Lafee Lo', path: 'people/Ka Yee Lafee Lo.md', entityId: 'e-kayee', count: 4 },
    earliestAt: '2026-09-14T00:00:00Z',
    latestAt: at,
    layerBreakdown: { semantic: 0, episodic: 4, reference: 0 },
    monthlyActivity: [
      { month: '2026-09', count: 1 },
      { month: '2026-12', count: 3 },
    ],
    selectors: [
      { kind: 'email_address', value: 'kayee@speechmatics.com' },
      { kind: 'email_domain', value: 'speechmatics.com' },
    ],
    typedRelations: [
      {
        key: 'entity:e-sm',
        kind: 'organization',
        name: 'Speechmatics',
        sharedCount: 3,
        relationType: 'represents',
        epistemicTier: 'fact',
        label: '代表 Speechmatics 对接',
        direction: 'out',
        evidenceCount: 3,
      },
    ],
    relatedNodes: [
      { key: 'entity:e-coyume', kind: 'project', name: 'COYUME', sharedCount: 2 },
      { key: 'entity:e-yufolo', kind: 'project', name: 'yufolo', sharedCount: 1 },
    ],
    memories: [
      {
        id: 'mem-k1',
        text: '在 2026 年 9 月 14 日的历史邮件中，Ka Yee Lafee Lo 确认已向 yifan@coyume.com 充值 2,000 credits，有效至 2026 年 12 月 13 日。',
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
      title: 'Speechmatics 2,000 credits 即将于 12 月 13 日到期',
      summary: 'Ka Yee 曾于 9 月为 COYUME 充值 2,000 credits 并于近期询问用量下降原因，但距到期仅剩 2 天。',
      actionHint: '建议尽快回复 Ka Yee 说明 yufolo 试点进展并申请额度延期。',
      entityId: 'e-kayee',
      entityKey: 'entity:e-kayee',
      entityName: 'Ka Yee Lafee Lo',
      entityKind: 'person',
      secondaryEntityId: 'e-sm',
      secondaryEntityKey: 'entity:e-sm',
      secondaryEntityName: 'Speechmatics',
      secondaryEntityKind: 'organization',
      sampleCount: 3,
      counterexampleCount: 0,
      windowDays: 90,
      confidence: 0.91,
      state: 'active',
      metrics: { days_since_last: 1 },
      evidence: [
        { sourceId: 's-1', at: '2026-09-14', connector: 'gmail', title: 'Speechmatics Startup Credits', excerpt: '已向 yifan@coyume.com 充值 2,000 credits，有效至 2026-12-13' },
        { sourceId: 's-2', at: '2026-12-10', connector: 'gmail', title: 'Checking in on usage', excerpt: '观察到 Speechmatics 使用量下降，希望了解进展' },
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
    if (p === '/v1/workspace/knowledge/node') return route.fulfill({ json: kayeeDossier })
    if (p === '/v1/workspace/knowledge/subgraph') {
      return route.fulfill({
        json: {
          centerKey: 'entity:e-kayee',
          centerName: 'Ka Yee Lafee Lo',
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
          fromKey: 'entity:e-kayee',
          toKey: 'entity:e-yufolo',
          found: true,
          hops: 2,
          nodes: [graphFixture.nodes[0], graphFixture.nodes[1], graphFixture.nodes[2], graphFixture.nodes[3]],
          edges: [graphFixture.edges[0], graphFixture.edges[1], graphFixture.edges[2]],
          semanticSimilarity: 0.84,
          semanticBridge: true,
        },
      })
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
          relationsAdded: 3,
          curationsAdded: 1,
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
          insights: activeInsights,
        },
      })
    }
    return route.fulfill({ status: 404, json: { error: 'unhandled', path: p } })
  })

  await page.goto('/library?tab=repo&view=graph')

  // 1. Organization pill & zero-orphan Speechmatics / Ka Yee nodes render cleanly
  await expect(page.getByRole('button', { name: /机构 1/ })).toBeVisible()
  await expect(page.getByRole('img', { name: '全景交互知识图谱' })).toContainText('Speechmatics')
  await expect(page.getByRole('img', { name: '全景交互知识图谱' })).toContainText('Ka Yee Lafee Lo')
  await expect(page.getByRole('button', { name: /已去中心/ })).toBeVisible()

  // 2. Locate & focus Ka Yee via search -> opens dossier with selectors & typed relations
  const searchBox = page.getByLabel('搜索图谱节点')
  await searchBox.fill('Ka Yee')
  await searchBox.press('Enter')
  const drawer = page.getByRole('complementary', { name: '节点知识档案' })
  await expect(drawer).toBeVisible()
  await expect(drawer).toContainText('kayee@speechmatics.com')
  await expect(drawer).toContainText('代表 Speechmatics 对接')

  // 3. Expand full-DB 1-2 hop Investigation Board
  await drawer.getByRole('button', { name: /展开全库案板/ }).click()
  await expect(page.getByText(/案板侦查：/)).toBeVisible()
  await expect(page.getByRole('button', { name: /返回全景星图/ })).toBeVisible()
  await page.getByRole('button', { name: /返回全景星图/ }).click()

  // Close node drawer so stage controls are clear
  await drawer.getByRole('button', { name: '关闭节点档案' }).click()

  // 4. Find Hidden Path + semantic bridge card
  await page.getByRole('button', { name: /查暗线/ }).click()
  await page.getByLabel('暗线起点实体').selectOption('entity:e-kayee')
  await page.getByLabel('暗线终点实体').selectOption('entity:e-yufolo')
  await page.getByRole('button', { name: '查找关系链' }).click()
  await expect(page.getByText(/找到.*2 跳.*关系链/)).toBeVisible()
  await expect(page.getByText(/84%.*跨界语义暗桥/)).toBeVisible()

  // 5. Open Detective Insights drawer, inspect evidence, run AI weave & detective, confirm insight
  await page.getByRole('button', { name: /情报洞察/ }).click()
  const dialog = page.getByRole('dialog', { name: '图谱情报洞察与 AI 编织' })
  await expect(dialog).toBeVisible()
  await expect(dialog).toContainText('Speechmatics 2,000 credits 即将于 12 月 13 日到期')

  await dialog.getByRole('button', { name: /原始证据链/ }).click()
  await expect(dialog).toContainText('已向 yifan@coyume.com 充值 2,000 credits')

  await dialog.getByRole('button', { name: /AI 编织/ }).click()
  await expect(dialog).toContainText('AI 关系编织完成')
  expect(weaveCalled).toBe(true)

  await dialog.getByRole('button', { name: /运行侦探扫描/ }).click()
  await expect(dialog).toContainText('侦探扫描完成')
  expect(detectiveCalled).toBe(true)

  await dialog.getByRole('button', { name: /一针见血/ }).click()
  await expect(dialog).toContainText('已认同为真实认知')
  expect(feedbackAction).toBe('confirm')

  await dialog.getByRole('button', { name: '关闭情报中心' }).click()

  // 6. Mobile 390px zero horizontal overflow
  await page.setViewportSize({ width: 390, height: 844 })
  await noSidewaysScroll(page, 'knowledge graph v2 mobile 390px')

  expect(errors).toEqual([])
})
