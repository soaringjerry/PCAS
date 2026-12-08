import { expect, test, type Page } from '@playwright/test'
import type { State } from '../src/domain/types'
import type { OrdersResponse, RosterResponse, ShopsResponse, Situation, TaskDossier } from '../src/domain/team'

const PROJ_ID = '11111111-1111-4111-8111-111111111111'
const TASK_ID = '22222222-2222-4222-8222-222222222222'
const AREA_ID = '33333333-3333-4333-8333-333333333333'
const CALL_ID = '44444444-4444-4444-8444-444444444444'
const ACT_ID = '55555555-5555-4555-8555-555555555555'

function makeState(): State {
  const now = '2026-12-08T10:00:00Z'
  return {
    version: 1,
    revision: 5,
    budgetUsage: 0.42,
    memoryTotal: 12,
    notices: [],
    settings: {
      timezone: 'Australia/Sydney',
      city: 'Sydney',
      dailyBudget: 20,
      autoAccept: false,
      wakeIdeas: true,
      followUps: true,
      dailyReviewAt: '21:00',
    },
    projects: [
      {
        id: PROJ_ID,
        name: 'CS101 编译器',
        goal: '按时交付词法与语法分析器',
        status: 'active',
        createdAt: now,
        updatedAt: now,
      },
    ],
    tasks: [
      {
        id: TASK_ID,
        title: '提交 CS101 实验报告',
        notes: '需要附带压测图表',
        status: 'doing',
        projectId: PROJ_ID,
        due: '2026-12-10T10:00:00Z',
        urgent: true,
        dependsOn: [],
        checklist: [
          { id: 'c1', text: '跑通单元测试', done: true },
          { id: 'c2', text: '整理性能对比表', done: false },
        ],
        triggers: [],
        sources: [],
        history: [],
        createdAt: now,
        updatedAt: now,
      },
    ],
    ideas: [],
    docs: [],
    runs: [],
    candidates: [],
    memories: [],
    sources: [],
    jobs: [],
    activity: [],
    excludedMemories: {},
    agents: [
      {
        id: 'openai-api',
        name: '主力模型',
        channel: 'api',
        protocol: 'openai',
        enabled: true,
        available: true,
        default: true,
        note: '',
        inputPrice: 10,
        outputPrice: 20,
        maxOutput: 4096,
        memoryKinds: ['fact', 'preference', 'goal'],
        includeInferred: false,
      },
    ],
    samples: [],
  }
}

async function mountTeamAndOrders(page: Page) {
  let roster: RosterResponse = {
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
      charter: '唯一面向主人的总入口，包办所有事情并派单追踪。',
      responsibilities: ['一轮办掉多项内部动作', '复杂任务派单给门店掌门人'],
      guardrails: ['绝不私自对外发消息或不可逆删除'],
      contextRecipe: ['L1 全局前缀 + L2 门店冻结快照 + L3 此刻现场尾'],
      standingRules: [],
      prompts: [{ name: 'secretary', hash: 'abcdef1234567890abcdef1234567890', text: '你是用户的前台秘书。' }],
      stats7d: { calls: 12, inputTokens: 100000, cachedInputTokens: 82000, cacheHitRatePct: 82, outputTokens: 4000, cost: 0.35, cacheSavings: 0.62 },
    },
    core: [],
    shopkeepers: [
      {
        key: `shop:${PROJ_ID}`,
        category: 'shopkeeper',
        defaultName: 'CS101 编译器 掌门',
        defaultTitle: '项目门店掌门人',
        name: 'CS101 编译器 掌门',
        title: '项目门店掌门人',
        icon: 'store',
        badgeColor: '#0284c7',
        workspaceRoute: `/t/${PROJ_ID}`,
        workspaceLabel: 'CS101 编译器',
        targetId: PROJ_ID,
        authority: 'reversible_write',
        authorityLabel: '内部直办 · 可撤销',
        routingRole: 'deputy',
        charter: '专职打理「CS101 编译器」门店。',
        responsibilities: ['维护交接单与文档版本'],
        guardrails: ['不修改其他门店事项'],
        contextRecipe: ['L2 门店冻结快照'],
        standingRules: ['报告必须附压测数据'],
        prompts: [{ name: 'project-handover', hash: '1234567890abcdef1234567890abcdef', text: '项目交接单提示词原文。' }],
        stats7d: { calls: 0, inputTokens: 0, cachedInputTokens: 0, cacheHitRatePct: 0, outputTokens: 0, cost: 0, cacheSavings: 0 },
      },
    ],
    areas: [
      {
        key: `area:${AREA_ID}`,
        category: 'area_manager',
        defaultName: '学业 经理',
        defaultTitle: '区域态势经理',
        name: '学业 经理',
        title: '区域态势经理',
        icon: 'layers',
        badgeColor: '#9333ea',
        workspaceRoute: '/library?tab=graph',
        workspaceLabel: '学业 区域',
        targetId: AREA_ID,
        authority: 'read_only',
        authorityLabel: '只读观察',
        routingRole: 'background',
        charter: '统筹「学业」区域下全部门店的健康度。',
        responsibilities: ['监测死线撞车与工时负荷'],
        guardrails: ['不拦截在线请求'],
        contextRecipe: ['0-LLM 聚合'],
        standingRules: [],
        prompts: [{ name: 'handover', hash: 'fedcba0987654321fedcba0987654321', text: '交接单系统指令。' }],
        stats7d: { calls: 0, inputTokens: 0, cachedInputTokens: 0, cacheHitRatePct: 0, outputTokens: 0, cost: 0, cacheSavings: 0 },
      },
    ],
  }
  roster.core = [roster.frontDoor]

  let situation: Situation = {
    timezone: 'Australia/Sydney',
    localTime: '2026-12-08 21:00',
    who: { summary: '悉尼 CS 学生，偏好简洁结论', details: [], pinned: false, source: '记忆画像与全局守则' },
    where: { summary: '主图书馆 3F', details: ['时区：Australia/Sydney'], pinned: false, source: '地理围栏 / 伴随信号' },
    what: { summary: '正在推进：提交 CS101 实验报告', details: [], pinned: false, source: '活跃任务与日程' },
    pin: { identitySummary: '', locationPin: '', focusPin: '' },
    cache: {
      l1: { tier: 'L1', label: '全局稳定前缀（我是谁 + 全局守则）', stability: '跨全站长期稳定', hash: 'aaaa1111bbbb2222', bytes: 420, approxTokens: 180, preview: '悉尼 CS 学生' },
      l2: { tier: 'L2', label: '门店/角色冻结快照（交接单 + 便签）', stability: '按版本冻结', hash: 'cccc3333dddd4444', bytes: 960, approxTokens: 410, preview: 'CS101 编译器交接' },
      l3: { tier: 'L3', label: '此刻动态尾部（我在哪 + 此刻在干什么）', stability: '仅尾部短增量', hash: 'eeee5555ffff6666', bytes: 140, approxTokens: 60, preview: '主图书馆 3F' },
      stablePrefixRatio: 90.8,
    },
  }

  const orders: OrdersResponse = {
    orders: [
      {
        id: 'ord-turn-1',
        orderCode: 'ORD-A1B2C3',
        kind: 'turn',
        status: 'delivered',
        statusLabel: '已送达签收',
        title: '帮我安排 CS101 实验报告并拆解步骤',
        summary: '已建好待办并交给 CS101 门店掌门跟进。',
        createdAt: '2026-12-08T09:50:00Z',
        updatedAt: '2026-12-08T09:50:05Z',
        shopId: PROJ_ID,
        shopName: 'CS101 编译器',
        areaName: '学业',
        frontDoor: { key: 'secretary', name: '阿序', title: '前台总管', color: '#2563eb' },
        shopkeeper: { key: `shop:${PROJ_ID}`, name: 'CS101 编译器 掌门', title: '项目门店掌门人', color: '#0284c7' },
        roles: [
          { key: 'secretary', name: '阿序', title: '前台总管', color: '#2563eb' },
          { key: `shop:${PROJ_ID}`, name: 'CS101 编译器 掌门', title: '项目门店掌门人', color: '#0284c7' },
        ],
        stepper: [
          { key: 'accepted', label: '前台接单', state: 'done' },
          { key: 'preparing', label: '备料调档', state: 'done' },
          { key: 'processing', label: '处理制作', state: 'done' },
          { key: 'delivered', label: '送达签收', state: 'done' },
        ],
        hops: [
          {
            at: '2026-12-08T09:50:01Z',
            role: { key: 'secretary', name: '阿序', title: '前台总管', color: '#2563eb' },
            label: '前台总管接单与拆解',
            stage: 'answer',
            provider: 'openai-api',
            model: 'gpt-6.1-sol',
            outcome: 'returned',
            durationMs: 1120,
            inputTokens: 12000,
            cachedInputTokens: 9600,
            outputTokens: 280,
            cost: 0.05,
            cacheSavings: 0.072,
            callId: CALL_ID,
            usageId: 'usage-1',
            hasPayload: true,
            routingTier: 'balanced',
            routingReason: '按角色岗位档位（balanced）并保持缓存粘性，持续复用 Prompt 缓存前缀',
            routingSticky: true,
          },
        ],
        receipt: {
          calls: 1,
          totalInputTokens: 12000,
          cachedInputTokens: 9600,
          cacheHitRatePct: 80,
          outputTokens: 280,
          grossCost: 0.122,
          cacheSavings: 0.072,
          netCost: 0.05,
        },
        actions: [{ id: ACT_ID, summary: '创建了待办：提交 CS101 实验报告', undone: false, undoable: true, itemIds: [TASK_ID] }],
        itemIds: [TASK_ID],
      },
    ],
    summary: {
      totalOrders: 1,
      activeOrders: 0,
      deliveredOrders: 1,
      failedOrders: 0,
      undoneOrders: 0,
      totalNetCost: 0.05,
      totalCacheSavings: 0.072,
      overallCacheHitRatePct: 80,
    },
  }

  const shops: ShopsResponse = {
    totalShops: 1,
    areas: [
      {
        id: AREA_ID,
        name: '学业',
        manager: { key: `area:${AREA_ID}`, name: '学业 经理', title: '区域态势经理', color: '#9333ea' },
        briefing: '1 家门店 · 1 项进行中 · 7天内 1 项到期 · 约 6.0h 工作量',
        health: 'busy',
        healthLabel: '节奏紧凑',
        shopCount: 1,
        openTasks: 1,
        overdueTasks: 0,
        dueIn7Days: 1,
        estimatedHours: 6,
        shops: [
          {
            id: PROJ_ID,
            name: 'CS101 编译器',
            status: 'active',
            areaId: AREA_ID,
            areaName: '学业',
            shopkeeper: { key: `shop:${PROJ_ID}`, name: 'CS101 编译器 掌门', title: '项目门店掌门人', color: '#0284c7' },
            headline: '词法分析器已过测，正在冲刺实验报告',
            nextAction: '补齐性能压测对比图',
            openTasks: 1,
            overdueTasks: 0,
            dueIn7Days: 1,
            estimatedHours: 6,
            activeRuns: 0,
            health: 'busy',
            healthLabel: '节奏紧凑',
            updatedAt: '2026-12-08T10:00:00Z',
          },
        ],
      },
    ],
  }

  const dossier: TaskDossier = {
    itemId: TASK_ID,
    kind: 'task',
    title: '提交 CS101 实验报告',
    shopkeeper: { key: `shop:${PROJ_ID}`, name: 'CS101 编译器 掌门', title: '项目门店掌门人', color: '#0284c7' },
    when: {
      createdAt: '2026-12-08T09:50:00Z',
      dueAt: '2026-12-10T10:00:00Z',
      startDate: '2026-12-08',
      estimatedHours: 6,
      urgent: true,
      overdue: false,
      summary: '截止 12-10 21:00 · 建议开工 2026-12-08 · 预估 6.0h',
    },
    where: {
      shopId: PROJ_ID,
      shopName: 'CS101 编译器',
      areaName: '学业',
      places: ['主图书馆 3F'],
      activeGeofence: '主图书馆 3F',
      summary: '门店：CS101 编译器（学业） · 关联地点：主图书馆 3F',
    },
    who: {
      realPeople: [{ name: 'Prof. Lin', relation: '在等你交付' }],
      aiTeam: [
        { key: 'secretary', name: '阿序', title: '前台总管', color: '#2563eb' },
        { key: `shop:${PROJ_ID}`, name: 'CS101 编译器 掌门', title: '项目门店掌门人', color: '#0284c7' },
      ],
      summary: 'Prof. Lin(在等你交付) · 经手团队：阿序 → CS101 编译器 掌门',
    },
    origin: {
      turnQuestion: '帮我安排 CS101 实验报告并拆解步骤',
      summary: '源自前台交代：「帮我安排 CS101 实验报告并拆解步骤」',
    },
    journey: [
      {
        at: '2026-12-08T09:50:01Z',
        kind: 'call',
        title: '模型步骤 · secretary/answer',
        detail: 'gpt-6.1-sol',
        status: 'returned',
        role: { key: 'secretary', name: '阿序', title: '前台总管', color: '#2563eb' },
        durationMs: 1120,
        inputTokens: 12000,
        cachedInputTokens: 9600,
        cost: 0.05,
        cacheSavings: 0.072,
        callId: CALL_ID,
        hasPayload: true,
      },
      {
        at: '2026-12-08T09:50:02Z',
        kind: 'action',
        title: '创建了待办：提交 CS101 实验报告',
        status: 'done',
        role: { key: 'secretary', name: '阿序', title: '前台总管', color: '#2563eb' },
        actionId: ACT_ID,
        undoable: true,
      },
    ],
    outcome: {
      status: 'doing',
      statusLabel: '进行中',
      summary: '进行中 · 已完成 1/2 个子步骤',
      handoverConclusion: '词法分析器已过测，正在冲刺实验报告',
      handoverNext: '补齐性能压测对比图',
      checklistDone: 1,
      checklistTotal: 2,
      documents: [{ id: 'doc-1', title: 'CS101 报告草稿', version: 2 }],
      undoableActionId: ACT_ID,
    },
  }

  await page.route('**/*', async (route) => {
    const url = new URL(route.request().url())
    const p = url.pathname
    if (!p.startsWith('/v1/')) return route.continue()

    const method = route.request().method()
    const json = (body: unknown, status = 200) =>
      route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) })

    if (p === '/v1/workspace') return json(makeState())
    if (p === '/v1/workspace/schedule') return json({ entries: [], conflicts: [], overdueCount: 0 })
    if (p === '/v1/workspace/in-progress') return json({ items: makeState().tasks, remaining: 0 })
    if (p === '/v1/workspace/suggestions') return json({ items: [] })
    if (p === '/v1/desk/turns') return json({ conversationId: 'conv-1', turns: [] })
    if (p === '/v1/workspace/roles' && method === 'GET') return json(roster)
    if (p.startsWith('/v1/workspace/roles/') && method === 'PUT') {
      const body = route.request().postDataJSON() as { customName?: string; standingRules?: string[] }
      const nextName = body.customName || roster.frontDoor.defaultName
      roster = {
        ...roster,
        frontDoor: {
          ...roster.frontDoor,
          name: nextName,
          standingRules: body.standingRules ?? [],
          updatedAt: '2026-12-08T10:05:00Z',
        },
        core: [{ ...roster.frontDoor, name: nextName, standingRules: body.standingRules ?? [], updatedAt: '2026-12-08T10:05:00Z' }],
      }
      return json(roster.frontDoor)
    }
    if (p === '/v1/workspace/situation' && method === 'GET') return json(situation)
    if (p === '/v1/workspace/situation' && method === 'PUT') {
      const body = route.request().postDataJSON() as { identitySummary?: string; locationPin?: string; focusPin?: string }
      situation = {
        ...situation,
        who: { ...situation.who, summary: body.identitySummary || situation.who.summary, pinned: Boolean(body.identitySummary) },
        where: { ...situation.where, summary: body.locationPin || situation.where.summary, pinned: Boolean(body.locationPin) },
        what: { ...situation.what, summary: body.focusPin || situation.what.summary, pinned: Boolean(body.focusPin) },
        pin: {
          identitySummary: body.identitySummary ?? '',
          locationPin: body.locationPin ?? '',
          focusPin: body.focusPin ?? '',
          updatedAt: '2026-12-08T10:06:00Z',
        },
      }
      return json(situation)
    }
    if (p === '/v1/workspace/orders') return json(orders)
    if (p === '/v1/workspace/shops') return json(shops)
    if (p === `/v1/workspace/items/${TASK_ID}/dossier`) return json(dossier)
    if (p === `/v1/workspace/model-calls/${CALL_ID}/payload`) {
      return json({
        callId: CALL_ID,
        function: 'secretary',
        stage: 'answer',
        provider: 'openai-api',
        model: 'gpt-6.1-sol',
        promptName: 'secretary',
        outcome: 'returned',
        accountingState: 'settled',
        hasPayload: true,
        instructions: '你是用户的前台秘书。',
        modelInput: '此刻现场锚点：主图书馆 3F\n用户请求：帮我安排 CS101 实验报告并拆解步骤',
        rawOutput: '{"reply":"已建好待办并交给 CS101 门店掌门跟进。"}',
        createdAt: '2026-12-08T09:50:01Z',
      })
    }
    if (p.startsWith('/v1/workspace/items/') && p.endsWith('/files')) return json({ files: [] })
    if (p.startsWith('/v1/workspace/projects/')) return json({ writtenAt: null, conclusion: [], blockers: [], nextSteps: [] })
    return json({})
  })
}

test('named team playbooks, situational anchor, delivery orders, shops, and 6-element dossier end-to-end', async ({ page }) => {
  await mountTeamAndOrders(page)

  // 1. Home: Single Front-Door Secretary + Situational Bar + Delivery Order Tracker + Area/Shop Directory
  await page.goto('/')
  await expect(page.getByRole('button', { name: '阿序 · 前台总管' })).toBeVisible()
  await expect(page.getByText('主图书馆 3F')).toBeVisible()
  await expect(page.getByText('ORD-A1B2C3')).toBeVisible()
  await expect(page.getByText('帮我安排 CS101 实验报告并拆解步骤')).toBeVisible()
  await expect(page.getByText('学业 经理')).toBeVisible()
  await expect(page.getByText('CS101 编译器').first()).toBeVisible()

  // 2. Pin situational awareness ("我是谁 / 我在哪 / 我在干什么") and verify 3-layer cache visualization
  await page.getByRole('button', { name: '调整现场' }).click()
  await expect(page.getByText('Prompt 缓存三层架构')).toBeVisible()
  await expect(page.getByText('稳定前缀占比 91%')).toBeVisible()
  await page.getByLabel(/我在哪/).fill('工程楼 402 实验室')
  await page.getByRole('button', { name: '同步给全团队' }).click()
  await expect(page.getByText('工程楼 402 实验室')).toBeVisible()

  // 3. Open Team Playbook Sheet, inspect embedded System Prompt, rename Front-Door role & add standing rule
  await page.getByRole('button', { name: /岗位说明书/ }).click()
  await expect(page.getByText('团队名录与岗位说明书')).toBeVisible()
  await page.getByRole('button', { name: /展开 1 份底层说明书/ }).click()
  await expect(page.getByText('你是用户的前台秘书。')).toBeVisible()

  await page.getByLabel('给 TA 起个好记的名字').fill('知微')
  await page.getByPlaceholder(/贴一条新便签/).fill('所有回复先给结论表格')
  await page.getByRole('button', { name: '贴上' }).click()
  await page.getByRole('button', { name: '保存工牌与便签' }).click()
  await page.getByRole('button', { name: '关闭', exact: true }).click()
  await expect(page.getByText('知微').first()).toBeVisible()

  // 4. Open Task page (/t/:id) and verify Six-Element Case File + Payload inspection
  await page.goto(`/t/${TASK_ID}`)
  await expect(page.getByText('六要素案卷')).toBeVisible()
  await expect(page.getByText('Prof. Lin')).toBeVisible()
  await expect(page.getByText('源自前台交代：「帮我安排 CS101 实验报告并拆解步骤」')).toBeVisible()
  await page.getByRole('button', { name: /看包裹/ }).click()
  await expect(page.getByText('此刻现场锚点：主图书馆 3F')).toBeVisible()
  await page.getByRole('button', { name: '关闭', exact: true }).click()

  // 5. Open Observation Panel Logistics Center (/observe?tab=orders)
  await page.goto('/observe?tab=orders')
  await expect(page.getByText('综合 Prompt 缓存命中')).toBeVisible()
  await expect(page.getByText('结算小票 · Cache Receipt')).toBeVisible()
  await expect(page.getByText('balanced · 缓存粘性')).toBeVisible()
  await expect(page.getByText(/路由决策：按角色岗位档位/)).toBeVisible()
  await expect(page.getByText('-¥0.07')).toBeVisible()
  await page.getByRole('button', { name: /查看完整包裹/ }).click()
  await expect(page.getByText('此刻现场锚点：主图书馆 3F')).toBeVisible()
  await page.getByText('System Prompt').click()
  await expect(page.getByText('你是用户的前台秘书。').first()).toBeVisible()
  await page.getByRole('button', { name: '关闭', exact: true }).click()

  // 6. Mobile responsiveness check (390px): zero horizontal overflow across /, /t/:id, /observe?tab=orders
  await page.setViewportSize({ width: 390, height: 844 })
  for (const route of ['/', `/t/${TASK_ID}`, '/observe?tab=orders']) {
    await page.goto(route)
    await page.waitForTimeout(200)
    const noOverflow = await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)
    expect(noOverflow, `horizontal overflow detected on mobile route ${route}`).toBe(true)
  }
})
