import { expect, test, type Page } from '@playwright/test'
import type { State } from '../src/domain/types'

function emptyState(): State {
  return {
    version: 1,
    revision: 1,
    budgetUsage: 0,
    tasks: [],
    ideas: [],
    projects: [],
    docs: [],
    runs: [],
    candidates: [],
    memories: [],
    memoryTotal: 0,
    sources: [],
    jobs: [],
    notices: [],
    activity: [],
    excludedMemories: {},
    agents: [
      { id: 'chatgpt', name: 'ChatGPT · Codex 登录', channel: 'api', protocol: 'codex', enabled: true, available: true, default: true, note: '', inputPrice: 0, outputPrice: 0, maxOutput: 0, memoryKinds: ['fact', 'preference', 'goal'], includeInferred: false },
    ],
    settings: { dailyBudget: 20, autoAccept: false, followUps: true, wakeIdeas: true, dailyReviewAt: '21:00', timezone: 'UTC' },
    samples: [],
  }
}

async function mountPhase5(page: Page) {
  const suggestions = [
    {
      id: 'sug-lib-1',
      kind: 'arrival',
      title: '已到达「图书馆」· 建议先专注学习《COMP3121 Assignment 2》（距截止 5 天）',
      reason: '你刚到达「图书馆」，系统已从学习与近期截止待办中挑出最紧迫的一项。',
      placeName: '图书馆',
      projectId: 'proj-comp',
      taskId: 'task-comp',
      status: 'active',
      createdAt: '2026-12-06T10:00:00Z',
    },
  ]
  const geofences = [
    { entityId: 'ent-lib', name: '图书馆', lat: -33.9173, lng: 151.2313, radiusM: 200, address: 'Main Library' },
  ]
  const signals = {
    counts: { location: 2, calendar: 1, mood: 1 },
    total: 4,
    items: [
      { id: 'sig-1', kind: 'location', occurredAt: '2026-12-06T10:00:00Z', placeName: '图书馆', payload: { lat: -33.9173, lng: 151.2313 } },
      { id: 'sig-2', kind: 'mood', occurredAt: '2026-12-06T09:00:00Z', payload: { note: '精力充沛，准备写算法作业' } },
    ],
  }
  const calendar = {
    from: '2026-12-06T00:00:00Z',
    to: '2026-12-20T00:00:00Z',
    events: [
      { id: 'ev-1', uid: 'u1', title: 'COMP3121 Lecture', location: 'CLB 7', startsAt: '2026-12-07T02:00:00Z', endsAt: '2026-12-07T04:00:00Z', allDay: false, status: 'confirmed' },
      { id: 'ev-2', uid: 'u2', title: '导师 1-on-1', location: 'Zoom', startsAt: '2026-12-07T03:00:00Z', endsAt: '2026-12-07T04:00:00Z', allDay: false, status: 'confirmed' },
    ],
    conflicts: [
      {
        id: 'ev-1::ev-2',
        leftTitle: 'COMP3121 Lecture',
        leftKind: 'calendar',
        rightTitle: '导师 1-on-1',
        rightKind: 'calendar',
        overlapStart: '2026-12-07T03:00:00Z',
        overlapEnd: '2026-12-07T04:00:00Z',
        overlapMinutes: 60,
        summary: '《COMP3121 Lecture》与《导师 1-on-1》时间重叠 60 分钟',
      },
    ],
  }
  let pool = {
    editable: true,
    providers: [
      { id: 'chatgpt', name: 'ChatGPT · Codex 登录', protocol: 'codex', model: 'gpt-6.1-sol', tier: 'balanced', local: false, uncensored: false, vision: true, search: true, input_usd_per_million: 0, output_usd_per_million: 0, cost_mode: 'subscription', enabled: true, available: true, key_configured: true, managed: false },
      { id: 'ollama-local', name: 'Ollama 本地模型', protocol: 'openai', base_url: 'http://127.0.0.1:11434/v1', model: 'qwen2.5:14b', tier: 'local', local: true, uncensored: true, vision: false, search: false, input_usd_per_million: 0, output_usd_per_million: 0, cost_mode: 'free', enabled: true, available: true, key_configured: true, managed: true },
    ],
    routing: { auto_enabled: true, budget_downgrade_pct: 80, prefer_local_background: true },
    previews: [
      { role: 'secretary', provider_id: 'chatgpt', provider_name: 'ChatGPT · Codex 登录', model: 'gpt-6.1-sol', tier: 'balanced', local: false, reason: '日常秘书对话自动匹配均衡响应档（balanced）', fallback_used: false, candidates_count: 2 },
      { role: 'deputy', provider_id: 'chatgpt', provider_name: 'ChatGPT · Codex 登录', model: 'gpt-6.1-sol', tier: 'balanced', local: false, reason: '副手深度起草/规划自动选用强能力档（balanced）保障质量', fallback_used: false, candidates_count: 2 },
      { role: 'background', provider_id: 'ollama-local', provider_name: 'Ollama 本地模型', model: 'qwen2.5:14b', tier: 'local', local: true, reason: '后台记忆整理自动优先本地/免费模型，零 Token 消耗', fallback_used: false, candidates_count: 2 },
      { role: 'private', provider_id: 'ollama-local', provider_name: 'Ollama 本地模型', model: 'qwen2.5:14b', tier: 'local', local: true, reason: '隐私/本地场景自动路由至本地模型，数据不出本机', fallback_used: false, candidates_count: 2 },
    ],
  }

  let googleStatus = {
    configured: false,
    envConfigured: false,
    clientId: '',
    secretConfigured: false,
    connected: false,
    email: '',
    scopes: [] as string[],
    gmailQuery: 'newer_than:30d -category:promotions -category:social',
    syncCalendar: false,
    autoCreateStudio: true,
    lastSyncAt: '',
    lastSyncImported: 0,
    lastError: '',
    redirectUri: 'http://localhost:5173/v1/connectors/google/callback',
  }

  await page.route('**/v1/**', async (route) => {
    const url = new URL(route.request().url())
    const path = url.pathname
    const method = route.request().method()
    if (path === '/v1/workspace') return route.fulfill({ json: emptyState() })
    if (path === '/v1/workspace/schedule') {
      return route.fulfill({ json: { from: '2026-12-06', to: '2026-12-13', timezone: 'UTC', days: [], unclear: [], overdue: [], calendarEvents: calendar.events, conflicts: calendar.conflicts } })
    }
    if (path === '/v1/workspace/in-progress') return route.fulfill({ json: { items: [], total: 0, remaining: 0 } })
    if (path === '/v1/workspace/suggestions') return route.fulfill({ json: { items: suggestions } })
    if (path.endsWith('/dismiss')) return route.fulfill({ json: { ok: true } })
    if (path === '/v1/connectors' && method === 'GET') {
      return route.fulfill({ json: [{ id: 'conn-1', name: '学校课表 ICS', kind: 'calendar_ics', enabled: true, version: 1, interval_seconds: 600, status: 'idle', imported: 12, gaps: [] }] })
    }
    if (path === '/v1/connectors/google/status' && method === 'GET') {
      return route.fulfill({ json: googleStatus })
    }
    if (path === '/v1/connectors/google/config' && method === 'PUT') {
      const body = route.request().postDataJSON() as Record<string, unknown>
      googleStatus = {
        ...googleStatus,
        clientId: typeof body.clientId === 'string' && body.clientId ? body.clientId : googleStatus.clientId,
        secretConfigured: Boolean(body.clientSecret) || googleStatus.secretConfigured,
        configured: Boolean((body.clientId || googleStatus.clientId) && (body.clientSecret || googleStatus.secretConfigured)),
        gmailQuery: typeof body.gmailQuery === 'string' && body.gmailQuery ? body.gmailQuery : googleStatus.gmailQuery,
        syncCalendar: typeof body.syncCalendar === 'boolean' ? body.syncCalendar : googleStatus.syncCalendar,
        autoCreateStudio: typeof body.autoCreateStudio === 'boolean' ? body.autoCreateStudio : googleStatus.autoCreateStudio,
      }
      return route.fulfill({ json: googleStatus })
    }
    if (path === '/v1/connectors/google/sync' && method === 'POST') {
      googleStatus = { ...googleStatus, connected: true, email: 'student@gmail.example', lastSyncAt: '2026-12-08T10:00:00Z', lastSyncImported: 3 }
      return route.fulfill({
        json: {
          fetched: 5,
          imported: 3,
          duplicates: 2,
          studiosCreated: 1,
          calendarEvents: 4,
          status: googleStatus,
        },
      })
    }
    if (path === '/v1/connectors/google/connection' && method === 'DELETE') {
      googleStatus = { ...googleStatus, connected: false, email: '' }
      return route.fulfill({ json: googleStatus })
    }
    if (path === '/v1/connectors/email/import' && method === 'POST') {
      return route.fulfill({
        json: {
          email: { subject: 'COMP3121 Assignment 2', from: 'prof@uni.edu', date: '2026-12-06T09:00:00Z', attachments: ['Spec.pdf'] },
          proposal: { detected: true, projectTitle: 'COMP3121 Assignment 2', taskTitle: '完成并提交：COMP3121 Assignment 2', dueAt: '2026-12-13T23:59:00Z', startDate: '2026-12-09', estimatedHours: 6, reason: '检测到交付/作业邮件并附带 1 份资料，已计算工作量与建议开始日期。' },
          projectId: 'proj-new-1',
          taskId: 'task-new-1',
        },
      })
    }
    if (path === '/v1/signals' && method === 'GET') return route.fulfill({ json: signals })
    if (path === '/v1/signals' && method === 'POST') {
      return route.fulfill({ status: 201, json: { signal: signals.items[0], matchedPlaces: geofences, newSuggestions: suggestions } })
    }
    if (path === '/v1/places/geofences') return route.fulfill({ json: { items: geofences } })
    if (path === '/v1/workspace/calendar') return route.fulfill({ json: calendar })
    if (path === '/v1/notify/config') {
      return route.fulfill({ json: { webPush: { publicKey: '', subscriptions: 0 }, telegram: { configured: false, chatId: '' } } })
    }
    if (path === '/v1/models') {
      return route.fulfill({ json: { chatgptEnabled: false, chatgptDirectEnabled: false } })
    }
    if (path === '/v1/models/openai') {
      return route.fulfill({
        json: {
          editable: true,
          text: { base_url: '', model: '', input_usd_per_million: 0, output_usd_per_million: 0, default: false, key_configured: false },
          embedding: { base_url: '', model: '', input_usd_per_million: 0, output_usd_per_million: 0, default: false, key_configured: false },
          decision: { key_configured: false, saved: false },
        },
      })
    }
    if (path === '/v1/models/pool' && method === 'GET') return route.fulfill({ json: pool })
    if (path === '/v1/models/routing' && method === 'PUT') {
      const next = route.request().postDataJSON()
      pool = { ...pool, routing: next }
      return route.fulfill({ json: pool })
    }
    if (path === '/v1/models/routing/preview') {
      return route.fulfill({ json: { role: 'deputy', provider_id: 'ollama-local', provider_name: 'Ollama 本地模型', model: 'qwen2.5:14b', tier: 'local', local: true, reason: '当日预算使用已达 88%（阈值 80%），自动降级至低成本/本地模型', fallback_used: false, candidates_count: 2 } })
    }
    return route.fulfill({ json: {} })
  })
}

test('Home shows library arrival suggestion; /inputs opens Gmail, Import, Calendar & Sensors drawers and /inputs?tab=models redirects to /settings?tab=models', async ({ page }) => {
  await mountPhase5(page)
  await page.setViewportSize({ width: 1440, height: 900 })

  // 1. Home page shows proactive Library arrival suggestion (max 1 quiet line).
  await page.addInitScript(() => localStorage.setItem('pcas_dev_mode', '1'))
  await page.goto('/')
  await expect(page.getByText('已到达「图书馆」')).toBeVisible()

  // 2. Navigate to Settings -> 接入 (/inputs).
  await page.getByRole('link', { name: '设置', exact: true }).click()
  await page.getByRole('navigation', { name: '设置分组' }).getByRole('link', { name: '接入' }).click()
  await expect(page).toHaveURL(/\/inputs$/)
  await expect(page.getByRole('heading', { name: '外部接入' })).toBeVisible()

  // Open Gmail Settings drawer: save OAuth credentials and enable Google Sign-in button.
  await page.getByRole('button', { name: '配置并连接' }).click()
  const gmSheet = page.getByRole('dialog')
  await expect(gmSheet.getByText('同步 Google 日历', { exact: true })).toBeVisible()
  await expect(gmSheet.getByText('作业邮件自动建项目', { exact: true })).toBeVisible()
  const googleSignInBtn = gmSheet.getByRole('button', { name: /使用 Google 登录并连接 Gmail/ })
  await expect(googleSignInBtn).toBeDisabled()
  await gmSheet.getByPlaceholder(/apps\.googleusercontent\.com/).fill('123456-demo.apps.googleusercontent.com')
  await gmSheet.getByPlaceholder('GOCSPX-...').fill('GOCSPX-demo-secret')
  await gmSheet.getByRole('button', { name: '保存 Google 配置' }).click()
  await expect(googleSignInBtn).toBeEnabled()
  await page.keyboard.press('Escape')

  // 3. Open global Import drawer and test School Email -> Auto-Studio creation flow.
  await page.getByRole('button', { name: '导入文件' }).click()
  const impSheet = page.getByRole('dialog')
  await impSheet.getByPlaceholder(/COMP3121 Assignment 2/).fill('COMP3121 Assignment 2 — due in 7 days')
  await impSheet.getByPlaceholder(/粘贴课程作业/).fill('Due in 7 days, 2000 words report.')
  await impSheet.getByRole('button', { name: '导入并自动准备' }).click()
  await expect(impSheet.getByRole('link', { name: /打开自动建好的工作室/ })).toBeVisible()
  await page.keyboard.press('Escape')

  // 4. Open Calendar drawer & Sensors drawer: verify conflict radar, geofence arrival simulation, and 0-LLM signal timeline.
  await page.getByRole('button', { name: '查看日历与选择' }).click()
  await expect(page.getByRole('dialog').getByText('《COMP3121 Lecture》与《导师 1-on-1》时间重叠 60 分钟')).toBeVisible()
  await page.keyboard.press('Escape')

  await page.getByRole('button', { name: '管理地点与信号' }).click()
  const sensorsSheet = page.getByRole('dialog')
  await expect(sensorsSheet.getByText('图书馆').first()).toBeVisible()
  await expect(sensorsSheet.getByText('当前主动建议（1）')).toBeVisible()
  await expect(sensorsSheet.getByText(/已到达「图书馆」/)).toBeVisible()
  await sensorsSheet.getByRole('button', { name: /测试一下/ }).click()
  await expect(sensorsSheet.getByText('最近信号')).toBeVisible()
  await sensorsSheet.getByRole('button', { name: '忽略' }).click()
  await expect(sensorsSheet.getByText('当前主动建议')).toHaveCount(0)
  await page.keyboard.press('Escape')

  // Check zero horizontal overflow on /inputs desktop and mobile 390px.
  expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0)
  await page.setViewportSize({ width: 390, height: 844 })
  await page.waitForTimeout(200)
  expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0)

  // 5. Legacy /inputs?tab=models redirects cleanly to THE single unified /settings?tab=models hub!
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.goto('/inputs?tab=models')
  await expect(page).toHaveURL(/\/settings\?tab=models/)
  await expect(page.getByText('后台记忆整理自动优先本地/免费模型，零 Token 消耗')).toBeVisible()
  await page.getByLabel('模拟当日预算达 88%（查看自动降级效果）').check()
  await expect(page.getByText(/自动降级至低成本\/本地模型/).first()).toBeVisible()

  // Check zero horizontal overflow on /settings?tab=models desktop and mobile 390px.
  expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0)
  await page.setViewportSize({ width: 390, height: 844 })
  await page.waitForTimeout(200)
  expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0)
})
