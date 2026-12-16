import { expect, test, type Page } from '@playwright/test'
import type { Agent, Memory, State, Task } from '../src/domain/types'
import type { Action } from '../src/store/actions'

type Command = Action & { requestId: string; expectedRevision: number }

const at = '2026-11-26T02:00:00Z'
const dayOne = '2026-11-26'
const dayZero = '2026-11-25'

function makeAgent(over: Partial<Agent> = {}): Agent {
  return {
    id: 'api',
    name: 'gpt-fake',
    enabled: true,
    available: true,
    default: true,
    channel: 'api',
    note: '',
    inputPrice: 2,
    outputPrice: 8,
    maxOutput: 100,
    memoryKinds: ['fact', 'preference'],
    includeInferred: false,
    ...over,
  }
}

function makeTask(over: Partial<Task> = {}): Task {
  return {
    id: 'task-1',
    title: '准备周五周报',
    notes: '',
    status: 'todo',
    dependsOn: [],
    checklist: [],
    triggers: [],
    sources: [],
    history: [],
    createdAt: at,
    updatedAt: at,
    ...over,
  }
}

function makeMemory(id: string, text: string, over: Partial<Memory> = {}): Memory {
  return {
    id,
    kind: 'preference',
    text,
    epistemic: 'confirmed',
    recordVersion: 2,
    pinned: false,
    halfLifeDays: 30,
    reinforcementLimit: 8,
    sources: [],
    versions: [{ at, by: 'user', text }],
    visibleTo: ['api'],
    exposure: 0.9,
    lastUsedAt: at,
    ...over,
  }
}

function baseState(over: Partial<State> = {}): State {
  return {
    version: 1,
    revision: 1,
    budgetUsage: 0.25,
    memoryTotal: 2,
    notices: [],
    settings: {
      timezone: 'Asia/Shanghai',
      city: '上海',
      dailyBudget: 10,
      autoAccept: false,
      wakeIdeas: true,
      followUps: true,
      dailyReviewAt: '09:00',
    },
    tasks: [makeTask()],
    ideas: [],
    projects: [],
    agents: [makeAgent()],
    memories: [makeMemory('mem-recent', '喜欢无糖乌龙茶')],
    candidates: [],
    docs: [],
    runs: [],
    samples: [],
    sources: [
      { id: 'src-failed', name: '扫描合同.pdf', kind: 'file', single: true, status: 'failed', note: 'OCR 失败，请重试', itemCount: 1, lastSyncAt: at },
    ],
    jobs: [
      { id: 'job-done', title: '建立检索索引', trigger: 'event', status: 'done', detail: '「扫描合同.pdf」', createdAt: at },
      { id: 'job-fail', title: '解析附件文字', trigger: 'event', status: 'failed', detail: '「扫描合同.pdf」', recovery: '检查模型配置后重试', createdAt: at },
    ],
    activity: [],
    excludedMemories: {},
    organize: { done: 42, total: 50, version: 3 },
    ...over,
  }
}

async function setupObserveMock(page: Page, state = baseState()) {
  const commands: Command[] = []
  const activityPosts: unknown[] = []
  const memoryQueries: string[] = []
  const dayRequests: string[] = []
  const errors: string[] = []
  let current = state
  let actionUndone = false

  page.on('pageerror', (e) => errors.push(e.message))
  await page.route('**/v1/**', (route) => route.fulfill({ status: 500, json: { error: 'unexpected_mock_request' } }))

  const on = (path: string, handler: Parameters<Page['route']>[1]) => page.route((url) => url.pathname === path, handler)
  await on('/v1/workspace', (route) => route.fulfill({ json: current }))

  await on('/v1/workspace/orders', (route) =>
    route.fulfill({
      json: {
        orders: [],
        summary: {
          totalOrders: 0,
          activeOrders: 0,
          deliveredOrders: 0,
          failedOrders: 0,
          undoneOrders: 0,
          totalNetCost: 0,
          totalCacheSavings: 0,
          overallCacheHitRatePct: 0,
        },
      },
    }),
  )

  await on('/v1/workspace/memory-policy', (route) => {
    if (route.request().method() === 'PUT') {
      const body = route.request().postDataJSON() as Record<string, unknown>
      return route.fulfill({
        json: {
          policy: { ...body, updatedAt: at },
          heat: { total: 2, hot: 2, fading: 0, dormant: 0, pinned: 0 },
          layers: { semantic: 1, episodic: 1, reference: 0 },
          trust: { stated: 2, tentative: 0, reported: 0, inferred: 0 },
          samples: [
            { layer: 'semantic', ageDays: 5, stability: 1 },
            { layer: 'episodic', ageDays: 2, stability: 1 },
          ],
          sampleScale: 1,
          groups: [{ key: 'self:taste', kind: 'self', name: '个人偏好', count: 1 }],
          connectors: [{ connector: 'desk', count: 2 }],
          excludedThings: 0,
          excludedMemories: 0,
        },
      })
    }
    return route.fulfill({
      json: {
        policy: {
          decay: {
            semanticHalfLifeDays: 180,
            episodicHalfLifeDays: 30,
            referenceHalfLifeDays: 7,
            reinforcementCap: 8,
            reinforcementStep: 1.1,
            groupOverrides: [],
          },
          trust: { chatMode: 'balanced', autoActionMode: 'strict', noiseCleanupLevel: 'standard' },
          sensitivity: {
            sensitiveGroups: [],
            sensitiveConnectors: [],
            allowTrustedCloudSensitive: false,
            blockSensitiveWebSearch: true,
            modelTrustTiers: {},
          },
          updatedAt: null,
        },
        heat: { total: 2, hot: 2, fading: 0, dormant: 0, pinned: 0 },
        layers: { semantic: 1, episodic: 1, reference: 0 },
        trust: { stated: 2, tentative: 0, reported: 0, inferred: 0 },
        samples: [
          { layer: 'semantic', ageDays: 5, stability: 1 },
          { layer: 'episodic', ageDays: 2, stability: 1 },
        ],
        sampleScale: 1,
        groups: [{ key: 'self:taste', kind: 'self', name: '个人偏好', count: 1 }],
        connectors: [{ connector: 'desk', count: 2 }],
        excludedThings: 0,
        excludedMemories: 0,
      },
    })
  })

  await on('/v1/workspace/activity/day', (route) => {
    const url = new URL(route.request().url())
    const date = url.searchParams.get('date') ?? dayOne
    const offset = Number(url.searchParams.get('offset') ?? '0')
    dayRequests.push(`${date}:${offset}`)

    if (date === dayZero) {
      return route.fulfill({
        json: {
          date: dayZero,
          timezone: 'Asia/Shanghai',
          eventCount: 1,
          omittedEvents: 0,
          kinds: { call: 1 },
          events: [
            {
              at: '2026-11-25T05:00:00Z',
              kind: 'call',
              eventId: 'call-prev',
              executionId: 'exec-prev',
              rootExecutionId: 'exec-prev',
              function: 'extraction',
              outcome: 'returned',
              summary: 'extract',
              reason: '',
              cost: 0.0042,
              costKnown: true,
              evidence: { provider: 'openai', model: 'gpt-fake', accounting: 'settled', inputTokens: 800, outputTokens: 120, durationMs: 920 },
            },
          ],
          cost: {
            settled: 0.0042,
            invocations: 1,
            estimatedCostInvocations: 0,
            unknownCostInvocations: 0,
            heldReservations: 0,
            byFunction: [{ function: 'extraction', invocations: 1, returned: 1, settled: 0.0042, unknownCost: 0, inputTokens: 800, outputTokens: 120 }],
          },
          gaps: [],
        },
      })
    }

    const firstPageEvents = [
      {
        at: '2026-11-26T01:10:00Z',
        kind: 'call',
        eventId: 'call-sec',
        executionId: 'exec-sec-1',
        rootExecutionId: 'exec-sec-1',
        function: 'secretary',
        outcome: 'returned',
        summary: 'answer',
        reason: '',
        cost: 0.015,
        costKnown: true,
        evidence: {
          provider: 'openai',
          model: 'gpt-fake',
          prompt: 'secretary-system',
          usageId: 'usage-sec-1',
          accounting: 'settled',
          inputTokens: 1200,
          outputTokens: 240,
          durationMs: 1450,
        },
      },
      {
        at: '2026-11-26T01:10:01Z',
        kind: 'action',
        eventId: 'act-create-1',
        executionId: 'exec-sec-1',
        rootExecutionId: 'exec-sec-1',
        function: 'desk',
        outcome: actionUndone ? 'undone' : 'executed',
        summary: '新增待办「准备周五周报」',
        reason: '',
        cost: null,
        costKnown: false,
        evidence: {
          changes: 1,
          items: ['task-1'],
          undoneAt: actionUndone ? '2026-11-26T01:20:00Z' : undefined,
        },
      },
      {
        at: '2026-11-26T01:15:00Z',
        kind: 'stage',
        eventId: 'stage-def-1',
        executionId: 'job-topic-1',
        rootExecutionId: 'job-topic-1',
        function: 'memory.topic_project',
        outcome: 'deferred',
        summary: '',
        reason: 'topic_project_hourly_limit',
        cost: null,
        costKnown: false,
        evidence: { count: 3 },
      },
      {
        at: '2026-11-26T01:18:00Z',
        kind: 'call',
        eventId: 'call-vision-unknown',
        executionId: 'exec-vis-1',
        rootExecutionId: 'exec-vis-1',
        function: 'vision',
        outcome: 'unknown',
        summary: 'image',
        reason: 'provider_outcome_unknown',
        cost: null,
        costKnown: false,
        evidence: { provider: 'openai', model: 'gpt-vision', accounting: 'held', heldReservation: 0.02, attempt: 2, attemptLimit: 5, recoveryState: 'exhausted' },
      },
    ]

    const secondPageEvents = [
      {
        at: '2026-11-26T02:00:00Z',
        kind: 'decision',
        eventId: 'dec-1',
        executionId: null,
        rootExecutionId: null,
        function: 'date_tidy',
        outcome: 'kept',
        summary: '老王成都行程',
        reason: '仍在未来',
        cost: null,
        costKnown: false,
        evidence: { claim: 'mem-recent', claimVersion: 2, class: 'dated' },
      },
    ]

    return route.fulfill({
      json: {
        date,
        timezone: 'Asia/Shanghai',
        eventCount: 5,
        omittedEvents: offset === 0 ? 1 : 0,
        kinds: { call: 2, action: 1, stage: 1, decision: 1 },
        events: offset === 0 ? firstPageEvents : secondPageEvents,
        cost: {
          settled: 0.015,
          invocations: 2,
          estimatedCostInvocations: 0,
          unknownCostInvocations: 1,
          heldReservations: 0.02,
          byFunction: [
            { function: 'secretary', invocations: 1, returned: 1, settled: 0.015, unknownCost: 0, inputTokens: 1200, outputTokens: 240 },
            { function: 'vision', invocations: 1, returned: 0, settled: 0, unknownCost: 1, inputTokens: 0, outputTokens: 0 },
          ],
        },
        gaps: [
          'an action has no recorded link to the model call that proposed it; both carry the execution identity when the action came from a secretary turn',
        ],
      },
    })
  })

  await on('/v1/workspace/usage', (route) =>
    route.fulfill({
      json: {
        days: [
          {
            date: dayZero,
            purposes: [{ purpose: 'extraction', calls: 1, inputTokens: 800, outputTokens: 120, cost: 0.0042, estimatedTokenCalls: 0, estimatedCostCalls: 0, durationMs: { measuredCalls: 1, median: 920, max: 920 } }],
            timings: [],
          },
          {
            date: dayOne,
            purposes: [{ purpose: 'secretary', calls: 2, inputTokens: 2400, outputTokens: 480, cost: 0.03, estimatedTokenCalls: 0, estimatedCostCalls: 1, durationMs: { measuredCalls: 2, median: 1300, max: 1600 } }],
            timings: [
              {
                kind: 'secretary',
                tier: 'standard',
                executions: 2,
                prepareMs: { median: 120, max: 180 },
                answerMs: { median: 1100, max: 1400 },
                selfcheckMs: { median: 0, max: 0 },
                writebackMs: { median: 40, max: 60 },
                modelMs: { median: 1100, max: 1400 },
                totalMs: { median: 1300, max: 1600 },
                otherMs: { median: 20, max: 30 },
              },
            ],
          },
        ],
      },
    }),
  )

  await on('/v1/workspace/usage/calls', (route) => {
    const url = new URL(route.request().url())
    const runId = url.searchParams.get('runId')
    if (runId === 'run-trace-1') {
      return route.fulfill({
        json: {
          items: [
            {
              id: 'usage-run-1',
              at: '2026-11-26T01:30:00Z',
              purpose: 'deputy',
              agentId: 'chatgpt',
              model: 'gpt-6.1-sol',
              inputTokens: 3200,
              outputTokens: 640,
              cost: 0.0048,
              turnId: null,
              runId: 'run-trace-1',
              jobId: null,
              refs: [{ id: 'src-orig-1', version: 1, kind: 'source', text: '周五前把周报发给组长', deleted: false }],
              tier: 'standard',
              inputEstimated: false,
              outputEstimated: false,
              costEstimated: false,
              durationMs: 2100,
            },
          ],
          next: '',
        },
      })
    }
    const before = url.searchParams.get('before')
    if (before) {
      return route.fulfill({
        json: {
          items: [
            {
              id: 'usage-older-1',
              at: '2026-11-25T05:00:00Z',
              purpose: 'extraction',
              agentId: 'openai',
              model: 'gpt-fake',
              inputTokens: 800,
              outputTokens: 120,
              cost: 0.0042,
              turnId: null,
              runId: null,
              jobId: 'job-1',
              refs: [],
              tier: '',
              inputEstimated: false,
              outputEstimated: false,
              costEstimated: false,
              durationMs: 920,
            },
          ],
          next: '',
        },
      })
    }
    return route.fulfill({
      json: {
        items: [
          {
            id: 'usage-sec-1',
            at: '2026-11-26T01:10:00Z',
            purpose: 'secretary',
            agentId: 'openai',
            model: 'gpt-fake',
            inputTokens: 1200,
            outputTokens: 240,
            cost: 0.015,
            turnId: 'turn-1',
            runId: null,
            jobId: null,
            refs: [
              { id: 'src-orig-1', version: 1, kind: 'source', text: '周五前把周报发给组长', deleted: false },
              { id: 'mem-recent', version: 2, kind: 'claim', text: '喜欢无糖乌龙茶', deleted: false },
              { id: 'mem-deleted', version: 1, kind: 'claim', text: '', deleted: true },
            ],
            tier: 'standard',
            inputEstimated: false,
            outputEstimated: false,
            costEstimated: false,
            durationMs: 1450,
            executionTiming: { kind: 'secretary', tier: 'standard', prepareMs: 120, answerMs: 1250, selfcheckMs: 0, writebackMs: 50, modelMs: 1250, totalMs: 1450, otherMs: 30 },
          },
        ],
        next: 'cursor-page-2',
      },
    })
  })

  await page.route((url) => url.pathname.startsWith('/v1/workspace/usage/calls/'), (route) => {
    const parts = new URL(route.request().url()).pathname.split('/')
    const id = decodeURIComponent(parts[parts.length - 1] === 'trace' ? parts[parts.length - 2] ?? '' : parts[parts.length - 1] ?? '')
    if (parts[parts.length - 1] === 'trace') {
      return route.fulfill({ status: 404, json: { error: 'not_found' } })
    }
    if (id === 'usage-sec-1') {
      return route.fulfill({
        json: {
          id: 'usage-sec-1',
          at: '2026-11-26T01:10:00Z',
          purpose: 'secretary',
          agentId: 'openai',
          model: 'gpt-fake',
          inputTokens: 1200,
          outputTokens: 240,
          cost: 0.015,
          turnId: 'turn-1',
          runId: null,
          jobId: null,
          refs: [
            { id: 'src-orig-1', version: 1, kind: 'source', text: '周五前把周报发给组长', deleted: false },
            { id: 'mem-recent', version: 2, kind: 'claim', text: '喜欢无糖乌龙茶', deleted: false },
            { id: 'mem-deleted', version: 1, kind: 'claim', text: '', deleted: true },
          ],
          tier: 'standard',
          inputEstimated: false,
          outputEstimated: false,
          costEstimated: false,
          durationMs: 1450,
          executionTiming: { kind: 'secretary', tier: 'standard', prepareMs: 120, answerMs: 1250, selfcheckMs: 0, writebackMs: 50, modelMs: 1250, totalMs: 1450, otherMs: 30 },
        },
      })
    }
    if (id === 'usage-old-99') {
      return route.fulfill({
        json: {
          id: 'usage-old-99',
          at: '2026-11-10T01:00:00Z',
          purpose: 'query_embedding',
          agentId: 'embed',
          model: 'text-embedding-3-small',
          inputTokens: 42,
          outputTokens: 0,
          cost: 0.0001,
          turnId: null,
          runId: null,
          jobId: null,
          tier: '',
          inputEstimated: false,
          outputEstimated: false,
          costEstimated: false,
          durationMs: 145,
          refs: [{ id: 'src-orig-1', version: 1, kind: 'source', text: '十天前的历史检索引用', deleted: false }],
        },
      })
    }
    return route.fulfill({ status: 404, json: { error: 'not_found' } })
  })

  await on('/v1/memory/sources/src-orig-1', (route) =>
    route.fulfill({
      json: {
        derived: [],
        processing: [],
        source: { id: 'src-orig-1', version: 1, title: '秘书原话', text: '周五前把周报发给组长', recorded_at: at, has_attachment: false, attachment_missing: false, representation: 'original' },
      },
    }),
  )

  await on('/v1/workspace/background', (route) =>
    route.fulfill({
      json: {
        stages: [
          {
            stage: 'memory.topic_project',
            hourlyBudget: 2,
            success: 1,
            deferred: 3,
            failure: 0,
            overflow: 0,
            deferredBy: { topic_project_hourly_limit: 3 },
            lastFailure: '',
            withdrawn: { deadlines: 0, requirements: 0 },
            calls: 2,
          },
          {
            stage: 'memory.organize',
            hourlyBudget: 40,
            success: 12,
            deferred: 0,
            failure: 1,
            overflow: 2,
            deferredBy: {},
            lastFailure: 'schedule_background_write_busy',
            withdrawn: { deadlines: 1, requirements: 0 },
            calls: 13,
          },
        ],
        overflow: [{ stage: 'secretary', reason: 'recall_budget', count: 6 }],
      },
    }),
  )

  await on('/v1/workspace/input-coverage', (route) =>
    route.fulfill({
      json: {
        sourcesTotal: 128,
        attachmentsTotal: 4,
        redactedAttachments: 1,
        sourceJobsQueued: 0,
        sourceJobsFailed: 1,
        connectors: [
          { connector: 'desk', total: 120, attachments: 2, redacted: 0, latestAt: at },
          { connector: 'archive', total: 8, attachments: 2, redacted: 1, latestAt: at },
        ],
        importBatches: [
          { id: 'batch-1', name: 'chatgpt-export.zip', state: 'done', total: 100, stored: 98, leftOut: 2, errorCode: '', updatedAt: at },
        ],
        gaps: [
          { sourceId: 'src-orig-1', version: 1, title: '扫描合同.pdf', connector: 'archive', reason: 'attachment_redacted', errorCode: '', at },
        ],
      },
    }),
  )

  await on('/v1/workspace/tidy-decisions', (route) => {
    const decision = new URL(route.request().url()).searchParams.get('decision') ?? ''
    const allItems = [
      {
        id: 'claim-flight:1:past',
        at,
        claimId: 'mem-recent',
        claimVersion: 2,
        class: 'past',
        decision: 'drop',
        entryTitle: '乘高铁前往星桥',
        title: '',
        reason: '四个月前的一次性行程，已过去',
        itemId: null,
        actionId: 'act-tidy-drop-1',
        undone: false,
        undoable: true,
        claimText: '打算四个月前乘高铁前往星桥',
      },
      {
        id: 'claim-keep:1:habit',
        at,
        claimId: 'mem-recent',
        claimVersion: 2,
        class: 'habit',
        decision: 'keep',
        entryTitle: '每日运动',
        title: '',
        reason: '长期习惯，暂保留',
        itemId: null,
        actionId: null,
        undone: false,
        undoable: false,
        claimText: '每天尽量运动半小时',
      },
    ]
    const items = decision ? allItems.filter((x) => x.decision === decision) : allItems
    return route.fulfill({
      json: {
        counts: { total: 2, drop: 1, keep: 1, task: 0, idea: 0, undone: 0 },
        total: items.length,
        hasMore: false,
        items,
      },
    })
  })

  await on('/v1/workspace/memories', (route) => {
    const url = new URL(route.request().url())
    const q = url.searchParams.get('q') ?? ''
    const cursor = url.searchParams.get('cursor') ?? ''
    memoryQueries.push(`${q}:${cursor}`)
    if (q === '成都') {
      return route.fulfill({
        json: {
          items: [makeMemory('mem-old-chengdu', '去年说过想去成都吃火锅', { halfLifeDays: 60, reinforcementLimit: 12 })],
          total: 1,
          next: '',
        },
      })
    }
    if (cursor) {
      return route.fulfill({
        json: {
          items: [makeMemory('mem-page-2', '分页第二页的记忆')],
          total: 2,
          next: '',
        },
      })
    }
    return route.fulfill({
      json: {
        items: [makeMemory('mem-recent', '喜欢无糖乌龙茶')],
        total: 2,
        next: 'mem-cursor-2',
      },
    })
  })

  await on('/v1/memory/activity', (route) => {
    activityPosts.push(route.request().postDataJSON())
    return route.fulfill({ json: { ok: true } })
  })

  await on('/v1/workspace/commands', (route) => {
    const body = route.request().postDataJSON() as Command
    commands.push(body)
    if (body.type === 'undoAction') {
      actionUndone = true
    } else if (body.type === 'retryJob') {
      current = {
        ...current,
        jobs: current.jobs.map((j) => (j.id === body.id ? { ...j, status: 'queued' } : j)),
      }
    } else if (body.type === 'updateAgent') {
      current = {
        ...current,
        agents: current.agents.map((a) => (a.id === body.id ? { ...a, ...body.patch } : a)),
      }
    }
    current = { ...current, revision: current.revision + 1 }
    return route.fulfill({ json: current })
  })

  return { commands, activityPosts, memoryQueries, dayRequests, errors }
}

test('top navigation and command palette open the Observation Panel, and daily activity traces calls, actions, costs, deferrals, undo, and gaps', async ({ page }) => {
  const m = await setupObserveMock(page)
  await page.goto('/observe?date=' + dayOne)

  await expect(page.getByRole('heading', { level: 1, name: '观察面板' })).toBeVisible()
  await expect(page.getByRole('link', { name: '观察' })).toHaveAttribute('href', '/observe')

  // Hero pulse reflects settled cost, unknown cost honesty, held reservation, and distinct historical anomaly link.
  const pulse = page.getByRole('region', { name: '当日概览' })
  await expect(pulse).toContainText('$0.0150')
  await expect(pulse).toContainText('1 次花费未知')
  await expect(pulse).toContainText('预留未结算 $0.02')
  await expect(pulse).toContainText('当日 1 次异常记录')

  // Switch to the geek raw event table to verify per-row execution tracing, inline undo, pagination, and gaps.
  await page.getByRole('button', { name: /查看原始事件表/ }).click()

  // Execution cross-filtering links secretary call and its created action without fabricating links for other rows.
  await page.getByRole('button', { name: '追踪同次执行' }).first().click()
  await expect(page.getByRole('status')).toContainText('正在按执行 ID 关联查看')
  await expect(page.getByText('新增待办「准备周五周报」')).toBeVisible()
  await expect(page.getByText('达到自动主题项目每小时限额，延后等待')).toHaveCount(0)
  await page.getByRole('button', { name: '清除关联筛选' }).click()

  // Action links to its affected item and supports inline undo through command.Undo.
  await expect(page.getByRole('link', { name: '事项：准备周五周报' })).toHaveAttribute('href', '/t/task-1')
  await page.getByRole('button', { name: '撤销', exact: true }).click()
  await expect.poll(() => m.commands.at(-1)).toMatchObject({ type: 'undoAction', id: 'act-create-1' })

  // Pagination loads remaining omitted events.
  await page.getByRole('button', { name: '再加载更多（还有 1 条）' }).click()
  await expect(page.getByText('老王成都行程')).toBeVisible()

  // Explicit gaps fold discloses unlinked records honestly.
  await page.getByRole('button', { name: /已知记录缺口说明/ }).click()
  await expect(page.getByText(/来自秘书轮次的动作与调用共享同一个执行 ID/)).toBeVisible()

  // Direct call lookup redirects cleanly into the full-screen Trace Workbench with cited memory/source refs.
  await page.goto('/observe?tab=usage&call=usage-sec-1')
  await expect(page).toHaveURL(/\/observe\/trace\/usage-sec-1/)
  await expect(page.getByText('周五前把周报发给组长')).toBeVisible()
  await expect(page.getByText(/已删除（仅保留当时引用编号）/)).toBeVisible()

  // Clicking a source ref opens SourceSheet in place.
  await page.getByRole('button', { name: '看原文' }).click()
  await expect(page.getByRole('dialog')).toContainText('周五前把周报发给组长')
  await page.keyboard.press('Escape')

  // Spend & Health tab renders DailyCostChart filling zero-usage days across the continuous 14-day window.
  await page.goto('/observe?tab=usage')
  await expect(page.getByRole('img', { name: /每日花费趋势柱状图/ })).toBeVisible()
  expect(await page.locator('.obs-bar-hit').count()).toBeGreaterThanOrEqual(14)
  expect(await page.locator('.obs-bar-rect.zero').count()).toBeGreaterThanOrEqual(12)

  // Clicking a bar in the daily cost chart navigates straight to that day's timeline.
  await page.getByRole('button', { name: new RegExp(`^${dayZero}`) }).click()
  await expect(page).toHaveURL(new RegExp(`date=${dayZero}`))
  await expect(page.getByRole('region', { name: '当日概览' })).toContainText('$0.0042')

  // Command palette includes the Observation Panel entry.
  await page.keyboard.press('Control+k')
  const palette = page.getByRole('dialog', { name: '搜索' })
  await expect(palette.getByText('观察面板')).toBeVisible()
  expect(m.errors).toEqual([])
})

test('usage deep links locate historical calls directly in Trace Workbench and report missing calls cleanly', async ({ page }) => {
  const m = await setupObserveMock(page)
  await page.goto('/observe?tab=usage&call=usage-old-99')
  await expect(page).toHaveURL(/\/observe\/trace\/usage-old-99/)
  await expect(page.getByText('检索向量化').first()).toBeVisible()
  await expect(page.getByText('十天前的历史检索引用')).toBeVisible()

  await page.goto('/observe?tab=usage&call=usage-missing-00')
  await expect(page).toHaveURL(/\/observe\/trace\/usage-missing-00/)
  await expect(page.getByText(/未找到编号 usage-mi 的调用记录/)).toBeVisible()
  expect(m.errors).toEqual([])
})

test('daily activity keeps normal overflow, replaced retries, and deleted things calm and accurate across pagination', async ({ page }) => {
  const m = await setupObserveMock(page)
  await page.route((url) => url.pathname === '/v1/workspace/activity/day', (route) =>
    route.fulfill({
      json: {
        date: dayOne,
        timezone: 'Asia/Shanghai',
        eventCount: 520,
        omittedEvents: 517,
        summary: { failures: 0, deferrals: 1, overflows: 48 },
        kinds: { call: 1, stage: 49, action: 1 },
        events: [
          {
            at: '2026-11-26T01:09:00Z',
            kind: 'call',
            eventId: 'call-retried',
            executionId: 'exec-r',
            rootExecutionId: 'exec-r',
            function: 'secretary',
            outcome: 'failed',
            summary: 'answer',
            reason: 'model_call_failed',
            cost: 0,
            costKnown: true,
            evidence: { provider: 'chatgpt', model: 'gpt-fake', accounting: 'not_reserved', recoveryState: 'replaced', recoveryReason: 'secretary_transient_retry' },
          },
          {
            at: '2026-11-26T01:09:05Z',
            kind: 'stage',
            eventId: 'st-overflow',
            executionId: null,
            rootExecutionId: null,
            function: 'secretary',
            outcome: 'overflow',
            summary: '',
            reason: 'recall_budget',
            cost: null,
            costKnown: false,
            evidence: { count: 6 },
          },
          {
            at: '2026-11-26T01:09:10Z',
            kind: 'action',
            eventId: 'act-deleted-item',
            executionId: 'exec-r',
            rootExecutionId: 'exec-r',
            function: 'desk',
            outcome: 'executed',
            summary: '修改临时事项',
            reason: '',
            cost: null,
            costKnown: false,
            evidence: { changes: 1, items: ['deleted-task-999'] },
          },
        ],
        cost: { settled: 0, invocations: 1, estimatedCostInvocations: 0, unknownCostInvocations: 0, heldReservations: 0, byFunction: [] },
        gaps: [],
      },
    }),
  )
  await page.goto('/observe?date=' + dayOne)

  const pulse = page.getByRole('region', { name: '当日概览' })
  // Whole-day summary is shown calmly: 0 anomalies, 1 normal deferral; no red status alert.
  await expect(pulse).toContainText('一切正常 · 1 次正常排队让行')
  await expect(pulse.locator('.obs-status-btn.danger')).toHaveCount(0)
  // Switch to raw event table to inspect underlying retried/overflow/deleted-ref rows.
  await page.getByRole('button', { name: /查看原始事件表/ }).click()
  // Real backend reason labels render in Chinese.
  await expect(page.getByText('已重试替换')).toBeVisible()
  await expect(page.getByText('秘书遇到临时错误，已自动重试一次')).toBeVisible()
  await expect(page.getByText('回忆到的记忆超出本次上下文预算，已按相关性裁剪')).toBeVisible()
  // Deleted work item renders a non-clickable badge instead of a dead /t/:id link.
  await expect(page.getByText('原事项已删除（delete）')).toBeVisible()
  await expect(page.locator('a[href="/t/deleted-task-999"]')).toHaveCount(0)
  expect(m.errors).toEqual([])
})

test('background health separates deferrals from failures, keeps normal overflow folded calmly, and retries failed jobs', async ({ page }) => {
  const m = await setupObserveMock(page)
  await page.goto('/observe?tab=background')

  // Overflow is NOT shown as a scary red role="alert" banner; it lives in a calm folded info panel.
  await expect(page.getByRole('alert')).toHaveCount(0)
  await expect(page.getByText('近 1 小时后台健康与队列恢复')).toBeVisible()
  await page.getByRole('button', { name: /近 1 小时预算与上下文裁剪记录/ }).click()
  await expect(page.getByText('回忆到的记忆超出本次上下文预算，已按相关性裁剪')).toBeVisible()

  await expect(page.getByText('延后等待 3')).toBeVisible()
  await expect(page.getByText('失败 1')).toBeVisible()
  await expect(page.getByText('近 1 小时最近失败：调度让行：数据库写入短暂繁忙，已自动延后重排')).toBeVisible()
  await expect(page.getByText('小时调用 2 / 2')).toBeVisible()

  // Completed jobs stay collapsed until requested; failed job retries via retryJob command.
  await expect(page.getByText('解析附件文字')).toBeVisible()
  await expect(page.getByText('建立检索索引')).toHaveCount(0)
  await page.getByRole('button', { name: '已完成 1 项，点开查看' }).click()
  await expect(page.getByText('建立检索索引')).toBeVisible()
  await page.getByRole('button', { name: '重试', exact: true }).click()
  await expect.poll(() => m.commands.at(-1)).toMatchObject({ type: 'retryJob', id: 'job-fail' })

  expect(m.errors).toEqual([])
})

test('memory and access tab debounces server-side memory search, paginates, and saves activity and agent access settings', async ({ page }) => {
  const m = await setupObserveMock(page)
  await page.goto('/observe?tab=memory')

  // Legacy per-model and single-memory controls live calmly inside the collapsed advanced geek fold.
  await page.getByRole('button', { name: /高级：单模型细粒度覆写/ }).click()

  // Pagination loads beyond the initial slice.
  await expect(page.getByRole('option', { name: /喜欢无糖乌龙茶/ })).toBeVisible()
  await page.getByRole('button', { name: '再看 50 条' }).click()
  await expect(page.getByRole('option', { name: /分页第二页的记忆/ })).toBeVisible()

  // Rapid typing is debounced rather than firing on every keystroke.
  const beforeSearchCount = m.memoryQueries.length
  const box = page.getByRole('searchbox', { name: '搜索要调节权重的记忆' })
  await box.pressSequentially('成都', { delay: 30 })
  const hit = page.getByRole('option', { name: /去年说过想去成都吃火锅/ })
  await expect(hit).toBeVisible()
  expect(m.memoryQueries.length - beforeSearchCount).toBe(1)

  await hit.click()
  await page.getByRole('button', { name: '保存权重设置' }).click()
  await expect.poll(() => m.activityPosts.length).toBe(1)
  expect(m.activityPosts[0]).toMatchObject({
    ref: { id: 'mem-old-chengdu', version: 2, kind: 'claim' },
    half_life_days: 60,
    reinforcement_limit: 12,
  })
  await expect(page.getByRole('status')).toContainText('已保存')

  // Agent memory-access toggle dispatches updateAgent.
  await page.getByRole('switch', { name: 'gpt-fake 包含推测' }).click()
  await expect.poll(() => m.commands.at(-1)).toMatchObject({ type: 'updateAgent', id: 'api', patch: { includeInferred: true } })

  // Responsive check on mobile width: no horizontal overflow.
  await page.setViewportSize({ width: 390, height: 844 })
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true)
  expect(m.errors).toEqual([])
})

test('UX polish: long call references fold by default, activity date bar stays single-line, function rows drill down, and command palette searches case-insensitively', async ({ page }) => {
  const manyRefs = Array.from({ length: 18 }, (_, i) => ({
    id: `mem-ref-${i + 1}`,
    version: 1,
    kind: 'claim' as const,
    text: `交接依据条目 ${i + 1}`,
    deleted: false,
  }))
  const manyDoneJobs = Array.from({ length: 25 }, (_, i) => ({
    id: `job-done-${i + 1}`,
    title: `已完成作业 ${i + 1}`,
    trigger: 'event' as const,
    status: 'done' as const,
    detail: `批次 ${i + 1}`,
    createdAt: at,
  }))
  const state = baseState({
    projects: [
      {
        id: 'proj-eae',
        name: 'EAE1022',
        status: 'active',
        goal: '课程作业',
        notes: '',
        sources: [],
        history: [],
        createdAt: at,
        updatedAt: at,
      },
    ],
    jobs: [
      { id: 'job-fail-1', title: '解析附件 A', trigger: 'event', status: 'failed', detail: 'A', recovery: '重试', createdAt: at },
      { id: 'job-fail-2', title: '解析附件 B', trigger: 'event', status: 'failed', detail: 'B', recovery: '重试', createdAt: at },
      ...manyDoneJobs,
    ],
  })
  const m = await setupObserveMock(page, state)

  await page.route((url) => url.pathname === '/v1/workspace/usage/calls', (route) =>
    route.fulfill({
      json: {
        items: [
          {
            id: 'usage-handover-heavy',
            at: '2026-11-26T01:10:00Z',
            purpose: 'handover',
            agentId: 'chatgpt',
            model: 'gpt-6.1-sol',
            inputTokens: 60000,
            outputTokens: 900,
            cost: 0.0007,
            turnId: null,
            runId: null,
            jobId: null,
            refs: manyRefs,
            tier: '',
            inputEstimated: false,
            outputEstimated: false,
            costEstimated: false,
            durationMs: 4200,
          },
        ],
        next: '',
      },
    }),
  )

  // 1. Desktop activity date bar stays on one horizontal row and function summary drills down into activity list.
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.goto('/observe?date=' + dayOne)
  const prevBox = await page.getByRole('button', { name: '前一天' }).boundingBox()
  const dateBox = await page.getByLabel('选择观察日期').boundingBox()
  const nextBox = await page.getByRole('button', { name: '后一天' }).boundingBox()
  expect(prevBox && dateBox && nextBox).toBeTruthy()
  expect(Math.abs(prevBox!.y - dateBox!.y)).toBeLessThan(8)
  expect(Math.abs(nextBox!.y - dateBox!.y)).toBeLessThan(8)

  await page.getByRole('button', { name: /查看原始事件表/ }).click()
  await page.getByRole('button', { name: /秘书.*1 次调用/ }).click()
  await expect(page.getByRole('button', { name: '功能：秘书 ×' })).toBeVisible()
  await page.getByRole('button', { name: '功能：秘书 ×' }).click()

  // 2. Merged Spend & Health tab stays cleanly focused on spend analytics + background health without duplicating call feed.
  await page.goto('/observe?tab=usage')
  await expect(page.getByRole('region', { name: '花费与健康总览' })).toBeVisible()
  await expect(page.getByText('交接依据条目 1', { exact: true })).toHaveCount(0)

  // 3. Background health section paginates completed jobs and supports batch retry.
  await page.goto('/observe?tab=background')
  await page.getByRole('button', { name: '已完成 25 项，点开查看' }).click()
  await expect(page.getByText('已完成作业 20', { exact: true })).toBeVisible()
  await expect(page.getByText('已完成作业 25', { exact: true })).toHaveCount(0)
  await page.getByRole('button', { name: /再看 5 项/ }).click()
  await expect(page.getByText('已完成作业 25', { exact: true })).toBeVisible()

  await page.getByRole('button', { name: '全部重试（2）' }).click()
  await expect.poll(() => m.commands.filter((c) => c.type === 'retryJob').length).toBe(2)

  // 4. Command palette shows recent active things when empty and searches case-insensitively.
  await page.keyboard.press('Control+k')
  const palette = page.getByRole('dialog', { name: '搜索' })
  await expect(palette.getByText('最近进行中')).toBeVisible()
  await expect(palette.getByRole('option', { name: 'EAE1022' })).toBeVisible()
  await palette.getByRole('textbox', { name: '搜索' }).fill('eae')
  await expect(palette.getByRole('option', { name: 'EAE1022' })).toBeVisible()
  expect(m.errors).toEqual([])
})

test('Phase 4 closure: tidy review tab, input coverage gaps, and reverse tracing from deputy run to model calls', async ({ page }) => {
  const state = baseState({
    tasks: [
      makeTask({
        creation: { by: 'background_tidy', actionId: 'act-auto-task-1', memoryIds: ['mem-recent'] },
      }),
    ],
    runs: [
      {
        id: 'run-trace-1',
        thingId: 'task-1',
        agentId: 'api',
        kind: 'plan',
        prompt: '拆成三个可执行步骤',
        status: 'done',
        output: '1. 收集进度\n2. 整理重点\n3. 发给组长',
        contextMemoryIds: ['mem-recent'],
        createdAt: at,
        finishedAt: at,
      },
    ],
  })
  const m = await setupObserveMock(page, state)

  // 1. Tidy review tab lists date_tidy decisions across days, filters cleanly, undoes via actionId, and lists auto-created items.
  await page.goto('/observe?tab=tidy')
  await expect(page.getByText('乘高铁前往星桥', { exact: true })).toBeVisible()
  await expect(page.getByText('四个月前的一次性行程，已过去')).toBeVisible()
  await page.getByRole('button', { name: '放回去' }).click()
  await expect.poll(() => m.commands.at(-1)).toMatchObject({ type: 'undoAction', id: 'act-tidy-drop-1' })

  await page.getByRole('button', { name: /系统自动建项（1）/ }).click()
  await expect(page.getByRole('link', { name: '准备周五周报' })).toBeVisible()
  await page.getByRole('button', { name: '撤销创建' }).click()
  await expect.poll(() => m.commands.at(-1)).toMatchObject({ type: 'undoAction', id: 'act-auto-task-1' })

  // 2. Background tab shows input coverage summary, import batch leftOut gap, and opens gap source in SourceSheet.
  await page.goto('/observe?tab=background')
  await expect(page.getByText('输入覆盖度与缺口')).toBeVisible()
  await expect(page.getByText('chatgpt-export.zip')).toBeVisible()
  await expect(page.getByText('未导入 2 条')).toBeVisible()
  await page.getByRole('button', { name: /覆盖缺口明细/ }).click()
  await expect(page.getByText('原始附件已移除（保留文字）')).toBeVisible()

  // 3. ThingPage deputy result traces directly into full-screen Trace Workbench with cost and cited source.
  await page.goto('/t/task-1')
  await page.getByRole('link', { name: '看调用' }).click()
  await expect(page).toHaveURL(/\/observe\/trace\?run=run-trace-1/)
  await expect(page.getByRole('region', { name: '全屏执行与 Prompt 组装解剖台' })).toContainText('$0.0048')
  await expect(page.getByText('周五前把周报发给组长')).toBeVisible()

  expect(m.errors).toEqual([])
})

test('visualizations and appearance theme: hourly rhythm bands, metric toggle, tidy donut filter, trace workbench, and theme switcher', async ({ page }) => {
  const m = await setupObserveMock(page)

  // 1. Spend & Health tab switches DailyCostChart between 花费 / 调用次数 / Token, and renders latency waterfall.
  await page.goto('/observe?tab=usage')
  await expect(page.getByRole('img', { name: /每日花费趋势柱状图/ })).toBeVisible()
  await page.getByRole('radio', { name: '调用次数' }).click()
  await expect(page.getByRole('img', { name: /每日调用次数趋势柱状图/ })).toBeVisible()
  await page.getByRole('radio', { name: 'Token' }).click()
  await expect(page.getByRole('img', { name: /每日 Token 吞吐趋势柱状图/ })).toBeVisible()

  // 2. Tidy view renders interactive donut chart and clicking a category toggles the filter.
  await page.goto('/observe?tab=tidy')
  await expect(page.getByRole('img', { name: /日程收拾判定占比环形图/ })).toBeVisible()
  await page.getByRole('button', { name: /移出日程/ }).click()
  await expect(page.getByRole('button', { name: /移出日程/ })).toHaveAttribute('aria-pressed', 'true')

  // 3. Memory tab renders organization progress in hero summary and log-scale forgetting curve.
  await page.goto('/observe?tab=memory')
  await expect(page.getByRole('region', { name: '记忆与规则概览' })).toContainText('整理进度 42/50')
  await expect(page.getByRole('img', { name: /三层记忆遗忘曲线图/ })).toBeVisible()

  // 5. Settings page switches appearance theme and persists to data-theme.
  await page.goto('/settings')
  await page.getByRole('radio', { name: '深色' }).click()
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark')
  await page.getByRole('radio', { name: '浅色' }).click()
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'light')
  await page.getByRole('radio', { name: '跟随系统' }).click()
  await expect(page.locator('html')).not.toHaveAttribute('data-theme', /.+/)

  // 6. End-to-end call trace visual flowchart shows trigger question, pre-retrieval embedding chain, plan groups, direct citation badge, model reasoning, and workspace writeback.
  await page.route((url) => url.pathname === '/v1/workspace/usage/calls/usage-sec-1/trace', (route) =>
    route.fulfill({
      json: {
        call: {
          id: 'usage-sec-1',
          at: '2026-11-26T01:10:00Z',
          purpose: 'secretary',
          agentId: 'api',
          model: 'gpt-fake',
          inputTokens: 1200,
          outputTokens: 240,
          cost: 0.015,
          turnId: 'turn-1',
          runId: null,
          jobId: null,
          refs: [
            { id: 'mem-recent', version: 2, kind: 'claim', text: '喜欢无糖乌龙茶', deleted: false },
            { id: 'src-chat-1', version: 1, kind: 'source', text: '周五前把周报发给组长', deleted: false },
          ],
          tier: 'medium',
          plan: { groups: ['self:rule', 'entity:ent-1'], depth: 'medium' },
          inputEstimated: false,
          outputEstimated: false,
          costEstimated: false,
          durationMs: 1450,
          executionTiming: { kind: 'secretary', tier: 'medium', prepareMs: 320, answerMs: 980, selfcheckMs: 0, writebackMs: 150, modelMs: 1100, totalMs: 1450, otherMs: 0 },
        },
        invocation: {
          id: 'inv-1',
          executionId: 'exec-sec-1',
          rootExecutionId: 'exec-sec-1',
          function: 'secretary',
          stage: 'answer',
          provider: 'openai',
          model: 'gpt-fake',
          promptName: 'secretary-system',
          schemaName: 'secretary_reply',
          outcome: 'returned',
          errorCode: '',
          accountingState: 'settled',
          attempt: 1,
          attemptLimit: 5,
          recoveryState: 'active',
          inputBytes: 12800,
          coverage: 'legacy_context_builder',
          gaps: [],
        },
        chain: [
          {
            id: 'inv-emb',
            usageId: 'usage-emb-1',
            function: 'query_embedding',
            stage: 'query',
            provider: 'openai',
            model: 'text-embedding-3-small',
            promptName: '',
            outcome: 'returned',
            errorCode: '',
            accountingState: 'settled',
            durationMs: 210,
            inputTokens: 28,
            outputTokens: 0,
            cost: 0.0001,
            refCount: 0,
            at: '2026-11-26T01:09:59Z',
            isCurrent: false,
          },
          {
            id: 'inv-1',
            usageId: 'usage-sec-1',
            function: 'secretary',
            stage: 'answer',
            provider: 'openai',
            model: 'gpt-fake',
            promptName: 'secretary-system',
            outcome: 'returned',
            errorCode: '',
            accountingState: 'settled',
            durationMs: 1450,
            inputTokens: 1200,
            outputTokens: 240,
            cost: 0.015,
            refCount: 2,
            at: '2026-11-26T01:10:00Z',
            isCurrent: true,
          },
        ],
        planGroups: [
          { key: 'self:rule', kind: 'self', name: '' },
          { key: 'entity:ent-1', kind: 'entity', name: '张组长' },
        ],
        turn: {
          id: 'turn-1',
          thingId: 'task-1',
          question: '周报什么时候交？',
          answer: '根据你之前的聊天记录，周五前要把周报发给组长。',
          createdAt: '2026-11-26T01:10:00Z',
          dependencyKeys: ['source:src-chat-1:1'],
        },
        run: null,
        actions: [
          {
            id: 'act-create-1',
            source: 'desk',
            summary: '新增待办「准备周五周报」',
            changes: 1,
            createdAt: '2026-11-26T01:10:01Z',
            undoneAt: null,
            expiredAt: null,
            itemIds: ['task-1'],
          },
        ],
      },
    }),
  )
  // 6. Unified ExecutionXRay opens inline on deep-linked call AND raw activity rows (no duplicate CallTraceFlow/CallPayloadSheet modals!).
  await page.route((url) => /^\/v1\/workspace\/model-calls\/[^/]+\/payload$/.test(url.pathname), (route) => {
    const callId = new URL(route.request().url()).pathname.split('/').at(-2) ?? ''
    return route.fulfill({
      json: {
        callId,
        executionId: 'exec-sec-1',
        rootExecutionId: 'exec-sec-1',
        usageId: 'usage-sec-1',
        function: 'secretary',
        stage: 'answer',
        provider: 'openai',
        model: 'gpt-fake',
        promptName: 'secretary-system',
        instructionHash: 'a'.repeat(64),
        schemaName: 'secretary_reply',
        outcome: 'returned',
        errorCode: '',
        accountingState: 'settled',
        attempt: 1,
        attemptLimit: 5,
        createdAt: '2026-11-26T01:10:00Z',
        startedAt: '2026-11-26T01:10:00Z',
        finishedAt: '2026-11-26T01:10:01Z',
        durationMs: 1450,
        inputTokens: 1200,
        outputTokens: 240,
        cost: 0.015,
        hasPayload: true,
        truncated: false,
        instructions: 'You are the PCAS front-desk secretary.\nAlways verify dates.',
        modelInput: JSON.stringify({ question: '周报什么时候交？', context: ['周五前把周报发给张组长'] }),
        schemaJson: { type: 'object', properties: { reply: { type: 'string' } } },
        requestMeta: { search: false, refsCount: 2 },
        rawOutput: JSON.stringify({ reply: '根据你之前的聊天记录，周五前要把周报发给组长。' }),
        errorDetail: '',
      },
    })
  })
  await page.goto('/observe?tab=usage&call=usage-sec-1')
  const wb = page.getByRole('region', { name: '全屏执行与 Prompt 组装解剖台' })
  await expect(wb).toBeVisible()

  // Inspect Prompt Assembly (System is auto-expanded on background/JSON calls; Input expands cleanly), Raw Input/System/Output, Full JSON, and Evidence!
  await expect(wb).toContainText('You are the PCAS front-desk secretary.')
  await wb.getByRole('button', { name: /Input.*任务输入/ }).click()
  await expect(wb).toContainText('周五前把周报发给张组长')

  await wb.getByRole('tab', { name: /依据/ }).first().click()
  await expect(wb).toContainText('这次它翻了你 2 条记忆和资料，真正用来回答的是这 1 条：')
  await expect(wb).toContainText('「周报什么时候交？」')
  await expect(wb).toContainText('text-embedding-3-small')
  await expect(wb).toContainText('对象：张组长')
  await expect(wb).toContainText('直接用到')
  await expect(wb).toContainText('新增待办「准备周五周报」')

  await wb.getByRole('tab', { name: '输入输出' }).click()
  await wb.getByRole('button', { name: /模型原始输出/ }).click()
  await expect(wb).toContainText('根据你之前的聊天记录，周五前要把周报发给组长。')
  await wb.getByRole('tab', { name: '完整 JSON' }).click()
  await expect(wb).toContainText('"secretary_reply"')

  // Verify raw Activity row opens Trace Workbench and opens chunk source in SourceSheet!
  await page.route((url) => url.pathname === '/v1/workspace/usage/calls/usage-sec-1/trace', (route) =>
    route.fulfill({
      json: {
        call: {
          id: 'usage-sec-1',
          callId: 'call-sec',
          hasPayload: false,
          at: '2026-11-26T01:10:00Z',
          purpose: 'secretary',
          agentId: 'api',
          model: 'gpt-fake',
          inputTokens: 1200,
          outputTokens: 240,
          cost: 0.015,
          turnId: 'turn-1',
          runId: null,
          jobId: null,
          tier: 'light',
          inputEstimated: false,
          outputEstimated: false,
          costEstimated: false,
          durationMs: 1450,
          refs: [
            {
              id: 'chunk-live-1',
              version: 1,
              kind: 'chunk',
              text: '活跃的原文切片预览内容',
              deleted: false,
              sourceId: 'src-orig-1',
              sourceVersion: 1,
            },
          ],
        },
        invocation: null,
        chain: [],
        planGroups: [],
        turn: null,
        run: null,
        actions: [],
      },
    }),
  )
  await page.goto('/observe?date=' + dayOne)
  await page.getByRole('button', { name: /查看原始事件表/ }).click()
  await page.getByRole('button', { name: '打开解剖台' }).first().click()
  await expect(page).toHaveURL(/\/observe\/trace\/usage-sec-1/)
  await expect(page.getByText('原文切片', { exact: true })).toBeVisible()
  await expect(page.getByText('活跃的原文切片预览内容')).toBeVisible()
  await page.getByRole('button', { name: '看原文' }).click()
  await expect(page.getByRole('dialog')).toContainText('周五前把周报发给组长')
  await page.keyboard.press('Escape')

  expect(m.errors).toEqual([])
})

test('failed calls explain the cause on the timeline and link to raw output, while replacements stay calm', async ({ page }) => {
  const mock = await setupObserveMock(page)
  const detail = 'provider openai HTTP 400 (invalid_argument): incompatible parameter'
  const call = {
    kind: 'call', function: 'secretary', outcome: 'failed', at, cost: 0, costKnown: true,
    summary: 'answer', reason: 'model_call_failed', eventId: 'failure', executionId: 'first',
    evidence: { provider: 'openai', model: 'fixture', hasPayload: true, errorDetail: detail },
  }
  const merged = {
    ...call, eventId: 'merged', executionId: 'next', reason: 'turn_superseded',
    evidence: { recoveryState: 'replaced', recoveryReason: 'turn_superseded' },
  }
  await page.route('**/v1/workspace/activity/day?*', (route) => route.fulfill({ json: {
    date: dayOne, timezone: 'Asia/Shanghai', eventCount: 2, omittedEvents: 0, kinds: { call: 2 },
    events: [call, merged], cost: { settled: 0, invocations: 2, estimatedCostInvocations: 0,
      unknownCostInvocations: 0, heldReservations: 0, byFunction: [] }, gaps: [],
  } }))
  await page.route('**/v1/workspace/model-calls/failure/payload', (route) => route.fulfill({ json: {
    ...call.evidence, callId: 'failure', function: 'secretary', stage: 'answer', outcome: 'failed',
    errorCode: call.reason, instructions: '', modelInput: 'input', rawOutput: 'synthetic output',
  } }))
  await page.goto('/observe?date=' + dayOne)
  const issue = page.locator('.obs-feed-row.is-issue')
  await expect(issue).toHaveCount(1)
  await expect(issue.locator('.obs-row-diagnostic')).toContainText(detail)
  await expect(page.getByText('已让行合并', { exact: false })).toBeVisible()
  await issue.click()
  const bar = page.locator('.obs-trace-diagnostic')
  await expect(bar).toContainText(detail)
  await expect(bar).toContainText('answer · openai/fixture')
  await expect(page.locator('.obs-tree-node.failed')).toContainText(detail)
  await bar.getByRole('button', { name: '查看原始输出' }).click()
  await expect(page.getByText('synthetic output', { exact: true })).toBeVisible()
  expect(mock.errors).toEqual([])
})
