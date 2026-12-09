import { expect, test, type Page } from '@playwright/test'
import type { OrdersResponse, RosterResponse, ShopsResponse, Situation } from '../src/domain/team'
import type { State } from '../src/domain/types'
import { noSidewaysScroll, singleMainLandmark } from './support/layout'

const PROJ_A = '11111111-1111-4111-8111-111111111111'
const PROJ_B = '11111111-1111-4111-8111-111111111112'
const TASK_1 = '22222222-2222-4222-8222-222222222221'
const AREA_1 = '33333333-3333-4333-8333-333333333331'
const AREA_2 = '33333333-3333-4333-8333-333333333332'
const RUN_1 = '44444444-4444-4444-8444-444444444441'

function makeState(): State {
  const now = '2026-12-09T02:00:00Z'
  return {
    version: 1,
    revision: 3,
    budgetUsage: 0.2,
    memoryTotal: 8,
    notices: [],
    settings: {
      timezone: 'Asia/Shanghai',
      city: '上海',
      dailyBudget: 20,
      autoAccept: false,
      wakeIdeas: true,
      followUps: true,
      dailyReviewAt: '21:00',
    },
    projects: [
      { id: PROJ_A, name: 'CS101 编译器', goal: '交付词法分析器', status: 'active', createdAt: now, updatedAt: now },
      { id: PROJ_B, name: '个人博客重构', goal: '上线新主题', status: 'active', createdAt: now, updatedAt: now },
    ],
    tasks: [
      {
        id: TASK_1,
        title: '提交 CS101 实验报告',
        notes: '补齐性能测试',
        status: 'doing',
        projectId: PROJ_A,
        due: '2026-12-09T10:00:00Z',
        urgent: true,
        dependsOn: [],
        checklist: [],
        triggers: [],
        sources: [],
        history: [],
        createdAt: now,
        updatedAt: now,
      },
    ],
    ideas: [],
    docs: [],
    runs: [
      {
        id: RUN_1,
        thingId: PROJ_A,
        agentId: 'openai-api',
        kind: 'plan',
        prompt: '整理实验压测大纲',
        status: 'running',
        brief: '',
        contextMemoryIds: [],
        createdAt: now,
      },
    ],
    candidates: [],
    memories: [],
    sources: [],
    jobs: [],
    activity: [],
    excludedMemories: {},
    agents: [],
    samples: [],
  }
}

async function mountHome(page: Page) {
  const state = makeState()
  const roster: RosterResponse = {
    frontDoor: {
      key: 'secretary',
      category: 'core',
      isFrontDoor: true,
      defaultName: '阿序',
      defaultTitle: '前台总管',
      name: '阿序',
      title: '前台总管',
      icon: 'concierge',
      badgeColor: '#2563eb',
      workspaceRoute: '/',
      workspaceLabel: '大厅总入口',
      authority: 'reversible_write',
      authorityLabel: '内部直办 · 可撤销',
      routingRole: 'secretary',
      charter: '总入口',
      responsibilities: [],
      guardrails: [],
      contextRecipe: [],
      standingRules: [],
      prompts: [],
      stats7d: { calls: 0, inputTokens: 0, cachedInputTokens: 0, cacheHitRatePct: 0, outputTokens: 0, cost: 0, cacheSavings: 0 },
    },
    core: [],
    shopkeepers: [],
    areas: [],
  }
  const situation: Situation = {
    timezone: 'Asia/Shanghai',
    localTime: '2026-12-09 10:00',
    who: { summary: '软件工程师', details: [], pinned: false, source: 'auto' },
    where: { summary: '图书馆', details: [], pinned: true, source: 'pin' },
    what: { summary: '赶 CS101 实验', details: [], pinned: false, source: 'auto' },
    pin: { identitySummary: '', locationPin: '图书馆', focusPin: '' },
    cache: {
      l1: { tier: 'L1', label: 'L1', stability: 'high', hash: 'aaaa', bytes: 100, approxTokens: 40, preview: '' },
      l2: { tier: 'L2', label: 'L2', stability: 'high', hash: 'bbbb', bytes: 100, approxTokens: 40, preview: '' },
      l3: { tier: 'L3', label: 'L3', stability: 'low', hash: 'cccc', bytes: 20, approxTokens: 10, preview: '' },
      stablePrefixRatio: 88,
    },
  }
  const shops: ShopsResponse = {
    totalShops: 2,
    areas: [
      {
        id: AREA_1,
        name: '学业',
        manager: { key: `area:${AREA_1}`, name: '学业经理', title: '区域经理', color: '#0d9488' },
        briefing: '1 个项目 · 1 项紧急',
        health: 'critical',
        healthLabel: '紧急推进',
        shopCount: 1,
        openTasks: 1,
        overdueTasks: 0,
        dueIn7Days: 1,
        estimatedHours: 4,
        shops: [
          {
            id: PROJ_A,
            name: 'CS101 编译器',
            status: 'active',
            areaId: AREA_1,
            areaName: '学业',
            shopkeeper: { key: `shop:${PROJ_A}`, name: 'CS101 掌门', title: '项目掌门人', color: '#7c3aed' },
            headline: '按时交付词法分析器',
            nextAction: '先补齐性能测试图表',
            openTasks: 1,
            overdueTasks: 0,
            dueIn7Days: 1,
            estimatedHours: 4,
            activeRuns: 1,
            health: 'critical',
            healthLabel: '紧急推进',
            updatedAt: '2026-12-09T02:00:00Z',
          },
        ],
      },
      {
        id: AREA_2,
        name: '个人',
        manager: { key: `area:${AREA_2}`, name: '个人经理', title: '区域经理', color: '#059669' },
        briefing: '1 个项目 · 平稳',
        health: 'calm',
        healthLabel: '平稳运行',
        shopCount: 1,
        openTasks: 0,
        overdueTasks: 0,
        dueIn7Days: 0,
        estimatedHours: 0,
        shops: [
          {
            id: PROJ_B,
            name: '个人博客重构',
            status: 'active',
            areaId: AREA_2,
            areaName: '个人',
            shopkeeper: { key: `shop:${PROJ_B}`, name: '博客掌门', title: '项目掌门人', color: '#2563eb' },
            headline: '上线新主题',
            openTasks: 0,
            overdueTasks: 0,
            dueIn7Days: 0,
            estimatedHours: 0,
            activeRuns: 0,
            health: 'calm',
            healthLabel: '平稳运行',
            updatedAt: '2026-12-09T02:00:00Z',
          },
        ],
      },
    ],
  }
  const orders: OrdersResponse = {
    orders: [
      // Secretary turn must NOT be echoed inside Home's TeamActivity strip.
      {
        id: 'turn-1',
        orderCode: 'ORD-TURN01',
        kind: 'turn',
        status: 'delivered',
        statusLabel: '已送达签收',
        title: '不要把秘书对话重复画在首页',
        summary: '好的',
        createdAt: '2026-12-09T01:55:00Z',
        updatedAt: '2026-12-09T01:55:00Z',
        frontDoor: { key: 'secretary', name: '阿序', title: '前台总管', color: '#2563eb' },
        roles: [],
        stepper: [],
        hops: [],
        receipt: { calls: 1, totalInputTokens: 1000, cachedInputTokens: 800, cacheHitRatePct: 80, outputTokens: 100, grossCost: 0.1, cacheSavings: 0.06, netCost: 0.04 },
        actions: [],
        itemIds: [],
      },
      // Active deputy run SHOULD appear in the concise SF-style in-flight row with zero cost/cache noise.
      {
        id: RUN_1,
        orderCode: 'ORD-RUN001',
        kind: 'deputy_run',
        status: 'working',
        statusLabel: '门店制作中',
        title: '整理实验压测大纲',
        summary: '正在生成',
        createdAt: '2026-12-09T02:00:00Z',
        updatedAt: '2026-12-09T02:00:00Z',
        shopId: PROJ_A,
        shopName: 'CS101 编译器',
        frontDoor: { key: 'secretary', name: '阿序', title: '前台总管', color: '#2563eb' },
        shopkeeper: { key: `shop:${PROJ_A}`, name: 'CS101 掌门', title: '项目掌门人', color: '#7c3aed' },
        roles: [{ key: `shop:${PROJ_A}`, name: 'CS101 掌门', title: '项目掌门人', color: '#7c3aed' }],
        stepper: [
          { key: 's1', label: '接单', state: 'done' },
          { key: 's2', label: '准备', state: 'active' },
          { key: 's3', label: '制作', state: 'pending' },
          { key: 's4', label: '完成', state: 'pending' },
        ],
        hops: [],
        receipt: { calls: 1, totalInputTokens: 1000, cachedInputTokens: 800, cacheHitRatePct: 80, outputTokens: 100, grossCost: 0.1, cacheSavings: 0.06, netCost: 0.04 },
        actions: [],
        itemIds: [PROJ_A],
        runId: RUN_1,
      },
    ],
    summary: { totalOrders: 2, activeOrders: 1, deliveredOrders: 1, failedOrders: 0, undoneOrders: 0, totalNetCost: 0.08, totalCacheSavings: 0.12, overallCacheHitRatePct: 80 },
  }

  await page.route('**/v1/**', async (route) => {
    const p = new URL(route.request().url()).pathname
    if (p === '/v1/workspace') return route.fulfill({ json: state })
    if (p === '/v1/workspace/roles') return route.fulfill({ json: roster })
    if (p === '/v1/workspace/situation') return route.fulfill({ json: situation })
    if (p === '/v1/workspace/shops') return route.fulfill({ json: shops })
    if (p === '/v1/workspace/orders') return route.fulfill({ json: orders })
    if (p === '/v1/workspace/schedule') {
      return route.fulfill({
        json: {
          from: '2026-12-09',
          to: '2026-12-12',
          timezone: 'Asia/Shanghai',
          days: [],
          overdue: [],
          unclear: [],
          conflicts: [
            {
              id: 'conf-1',
              leftTitle: '组会',
              leftKind: 'calendar',
              rightTitle: '算法答疑',
              rightKind: 'calendar',
              overlapStart: '2026-12-09T06:00:00Z',
              overlapEnd: '2026-12-09T06:30:00Z',
              overlapMinutes: 30,
              summary: '组会 与 算法答疑 冲突',
            },
          ],
        },
      })
    }
    if (p === '/v1/workspace/in-progress') return route.fulfill({ json: { items: [], total: 0, remaining: 0 } })
    if (p === '/v1/workspace/suggestions') return route.fulfill({ json: { items: [] } })
    if (p === '/v1/desk/turns') return route.fulfill({ json: { conversationId: '', turns: [] } })
    return route.fulfill({ json: {} })
  })
}

test('home renders unified projects once, shows only active deputy runs with zero cost noise, and places conflicts on today timeline', async ({ page }) => {
  await page.clock.install({ time: new Date('2026-12-09T02:00:00Z') })
  await mountHome(page)
  await page.goto('/')
  await singleMainLandmark(page)

  // Compact situational pill in greeting (replaces 6-button SituationBar)
  await expect(page.getByRole('button', { name: /图书馆/ })).toBeVisible()

  // Front-door role appears on Secretary composer
  await expect(page.locator('.sec-speaker-row')).toContainText('阿序')

  // Team activity shows active deputy run only; Secretary turn & cost/cache metrics do NOT appear
  const activity = page.getByRole('region', { name: '团队动态' })
  await expect(activity).toContainText('整理实验压测大纲')
  await expect(activity).not.toContainText('不要把秘书对话重复画在首页')
  await expect(page.locator('.hall')).not.toContainText('缓存省')
  await expect(page.locator('.hall')).not.toContainText('ORD-')

  // Projects appear exactly ONCE (no duplicate ShopDirectory + ProjectWall)
  const projects = page.getByRole('region', { name: '项目' })
  await expect(projects.getByRole('link', { name: /CS101 编译器/ })).toHaveCount(1)
  await expect(projects).toContainText('紧急推进')
  await expect(projects).toContainText('CS101 掌门')
  // Calm project stays quiet (no "平稳运行" badge noise)
  await expect(projects).not.toContainText('平稳运行')
  // >= 2 areas -> area headings with area managers appear
  await expect(projects).toContainText('学业经理')
  await expect(projects).toContainText('个人经理')

  // Today's calendar conflict appears directly on Today's timeline
  const today = page.getByRole('region', { name: '今天', exact: true })
  await expect(today).toContainText('「组会」和「算法答疑」时间重叠')

  // Mobile 390px zero horizontal overflow
  await page.setViewportSize({ width: 390, height: 844 })
  await noSidewaysScroll(page, 'home 390px')
})
