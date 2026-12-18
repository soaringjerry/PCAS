import { expect, test, type Page } from '@playwright/test'
import type { State } from '../src/domain/types'

function baseState(): State {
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
    agents: [],
    settings: { dailyBudget: 20, autoAccept: false, followUps: true, wakeIdeas: true, dailyReviewAt: '21:00', timezone: 'UTC' },
    samples: [],
  }
}

async function mountUpgradedInputs(page: Page) {
  let googleStatus = {
    configured: true,
    envConfigured: false,
    clientId: 'demo.apps.googleusercontent.com',
    secretConfigured: true,
    connected: true,
    email: 'primary@gmail.example',
    gmailQuery: 'newer_than:30d -category:promotions -category:social',
    maxResults: 200,
    autoSync: true,
    syncIntervalMinutes: 15,
    syncAttachments: true,
    syncCalendar: true,
    calendarIds: ['primary'],
    autoCreateStudio: true,
    lastSyncAt: '2026-12-08T10:00:00Z',
    nextSyncAt: '2026-12-08T10:15:00Z',
    lastSyncFetched: 120,
    lastSyncImported: 38,
    lastSyncDuplicates: 82,
    lastSyncFailed: 0,
    lastSyncDurationMs: 2400,
    redirectUri: 'http://localhost:5173/v1/connectors/google/callback',
    accounts: [
      {
        email: 'primary@gmail.example',
        connected: true,
        primary: true,
        lastSyncAt: '2026-12-08T10:00:00Z',
        nextSyncAt: '2026-12-08T10:15:00Z',
        lastSyncFetched: 120,
        lastSyncImported: 38,
        lastSyncDuplicates: 82,
        lastSyncFailed: 0,
        lastSyncDurationMs: 2400,
      },
      {
        email: 'school@unsw.edu.au',
        connected: true,
        primary: false,
        lastSyncAt: '2026-12-08T09:40:00Z',
        nextSyncAt: '2026-12-08T09:55:00Z',
        lastSyncFetched: 45,
        lastSyncImported: 12,
        lastSyncDuplicates: 33,
        lastSyncFailed: 0,
        lastSyncDurationMs: 1100,
      },
    ],
  }

  const allGmailItems = [
    {
      id: 'src-gm-1',
      version: 1,
      connector: 'gmail',
      externalId: 'gmail:m1',
      title: 'COMP3121 Assignment 3 Released',
      excerpt: 'Please submit your dynamic programming analysis by next Friday.',
      from: 'prof@unsw.edu.au',
      account: 'school@unsw.edu.au',
      attachments: ['Assignment3.pdf'],
      expressedAt: '2026-12-08T09:00:00Z',
      recordedAt: '2026-12-08T09:05:00Z',
      jobState: 'done',
      memoryCount: 4,
      derivedCount: 1,
    },
    {
      id: 'src-gm-2',
      version: 1,
      connector: 'gmail',
      externalId: 'gmail:m2',
      title: 'Flight Confirmation SYD-PVG',
      excerpt: 'Your booking reference is ABC123, departing at 21:30.',
      from: 'bookings@airline.com',
      account: 'primary@gmail.example',
      attachments: [],
      expressedAt: '2026-12-07T14:00:00Z',
      recordedAt: '2026-12-07T14:02:00Z',
      jobState: 'processing',
      memoryCount: 0,
      derivedCount: 0,
    },
  ]

  let connectorsList = [
    {
      id: '11111111-1111-1111-1111-111111111111',
      name: '学校课表 ICS',
      kind: 'calendar_ics',
      url: 'https://uni.edu/timetable.ics',
      enabled: true,
      version: 1,
      interval_seconds: 600,
      status: 'idle',
      imported: 24,
      gaps: [],
    },
  ]

  let geofences = [
    { entityId: '22222222-2222-2222-2222-222222222222', name: 'UNSW 图书馆', lat: -33.9173, lng: 151.2313, radiusM: 200, address: 'Main Library' },
  ]

  let lastSyncBody: Record<string, unknown> | null = null

  await page.route('**/v1/**', async (route) => {
    const url = new URL(route.request().url())
    const path = url.pathname
    const method = route.request().method()

    if (path === '/v1/workspace') return route.fulfill({ json: baseState() })
    if (path === '/v1/workspace/in-progress') return route.fulfill({ json: { items: [], total: 0, remaining: 0 } })
    if (path === '/v1/workspace/suggestions') return route.fulfill({ json: { items: [] } })
    if (path === '/v1/signals') return route.fulfill({ json: { counts: {}, total: 0, items: [] } })
    if (path === '/v1/workspace/calendar') {
      const days = Number(url.searchParams.get('days') || '14')
      return route.fulfill({
        json: {
          from: '2026-12-08T00:00:00Z',
          to: days >= 60 ? '2027-02-06T00:00:00Z' : '2026-12-22T00:00:00Z',
          events: [
            { id: 'ev-1', uid: 'u1', title: `COMP3121 Weekly Lecture (${days}d)`, startsAt: '2026-12-10T02:00:00Z', endsAt: '2026-12-10T04:00:00Z', allDay: false, status: 'confirmed' },
          ],
          conflicts: [],
        },
      })
    }
    if (path === '/v1/connectors/google/status' && method === 'GET') return route.fulfill({ json: googleStatus })
    if (path === '/v1/connectors/google/config' && method === 'PUT') {
      const body = route.request().postDataJSON() as Record<string, unknown>
      googleStatus = { ...googleStatus, ...body } as typeof googleStatus
      return route.fulfill({ json: googleStatus })
    }
    if (path === '/v1/connectors/google/sync-progress') {
      return route.fulfill({ json: { running: false, phase: 'done', listed: 200, skipped: 150, fetched: 50, imported: 50, duplicates: 150, attachments: 3, errors: 0, totalEstimate: 350 } })
    }
    if (path === '/v1/connectors/google/calendars') {
      return route.fulfill({
        json: {
          items: [
            { id: 'primary', summary: '个人主日历', primary: true, selected: true },
            { id: 'unsw@group.calendar.google.com', summary: 'UNSW 课表日历', primary: false, selected: false },
          ],
        },
      })
    }
    if (path === '/v1/connectors/google/sync' && method === 'POST') {
      lastSyncBody = route.request().postDataJSON() as Record<string, unknown>
      return route.fulfill({
        json: {
          account: lastSyncBody.account || 'primary@gmail.example',
          fetched: 200,
          listed: 200,
          imported: 50,
          duplicates: 150,
          skippedExisting: 150,
          attachmentsImported: 3,
          studiosCreated: 1,
          calendarEvents: 8,
          hasMore: true,
          nextPageToken: 'next-page-token-2',
          status: googleStatus,
        },
      })
    }
    if (path === '/v1/connectors/google/messages' && method === 'GET') {
      const q = (url.searchParams.get('q') || '').toLowerCase()
      const st = url.searchParams.get('status') || ''
      const acct = url.searchParams.get('account') || ''
      const filtered = allGmailItems.filter((it) => {
        if (acct && it.account !== acct) return false
        if (st === 'extracted' && it.memoryCount <= 0) return false
        if (st && st !== 'extracted' && it.jobState !== st) return false
        if (q && !it.title.toLowerCase().includes(q) && !it.excerpt.toLowerCase().includes(q) && !it.from.toLowerCase().includes(q)) return false
        return true
      })
      return route.fulfill({
        json: {
          total: allGmailItems.length,
          extractedCount: 1,
          processingCount: 1,
          failedCount: 0,
          items: filtered,
        },
      })
    }
    if (path === '/v1/memory/summary') {
      return route.fulfill({
        json: {
          text: 'COMP3121 Assignment 3 要求在下周五前提交动态规划分析报告。',
          coverage: { gaps: [] },
          dependencies: [{ id: 'src-gm-1', version: 1 }],
        },
      })
    }
    if (path === '/v1/memory/sources/src-gm-1') {
      return route.fulfill({
        json: {
          source: {
            id: 'src-gm-1',
            version: 1,
            title: 'COMP3121 Assignment 3 Released',
            text: '主题：COMP3121 Assignment 3 Released\n发件人：prof@unsw.edu.au\n\nPlease submit your dynamic programming analysis by next Friday.',
            recorded_at: '2026-12-08T09:05:00Z',
            has_attachment: false,
            attachment_missing: false,
            representation: 'original',
          },
          processing: [],
          derived: [],
        },
      })
    }
    if (path === '/v1/connectors' && method === 'GET') return route.fulfill({ json: connectorsList })
    if (path === '/v1/connectors' && method === 'POST') {
      const body = route.request().postDataJSON() as Record<string, unknown>
      if (body.id) {
        connectorsList = connectorsList.map((c) => (c.id === body.id ? { ...c, name: String(body.name), version: c.version + 1 } : c))
        return route.fulfill({ json: { connection: connectorsList[0] } })
      }
      const created = { id: '33333333-3333-3333-3333-333333333333', name: String(body.name), kind: String(body.kind), url: String(body.url || ''), enabled: true, version: 1, interval_seconds: 600, status: 'idle', imported: 0, gaps: [] }
      connectorsList = [...connectorsList, created]
      return route.fulfill({ json: { connection: created } })
    }
    if (path === '/v1/connectors/test' && method === 'POST') {
      return route.fulfill({ json: { ok: true, kind: 'calendar_ics', latencyMs: 42, count: 18, samples: ['COMP3121 Lecture', 'Tutorial'], message: '连通成功！解析到 18 条日程（含周期重复展开）' } })
    }
    if (path.endsWith('/items') && path.startsWith('/v1/connectors/')) {
      return route.fulfill({
        json: {
          kind: 'calendar',
          connection: connectorsList[0],
          total: 2,
          events: [
            { id: 'cev-1', uid: 'u1', title: 'COMP3121 Algorithms Weekly', location: 'CLB 7', startsAt: '2026-12-10T02:00:00Z', endsAt: '2026-12-10T04:00:00Z', allDay: false, status: 'confirmed' },
          ],
        },
      })
    }
    if (path.startsWith('/v1/connectors/') && method === 'DELETE') {
      const id = path.split('/').pop()
      connectorsList = connectorsList.filter((c) => c.id !== id)
      return route.fulfill({ json: { deleted: true, id } })
    }
    if (path === '/v1/places/geofences' && method === 'GET') return route.fulfill({ json: { items: geofences } })
    if (path === '/v1/places/geofences' && method === 'POST') {
      const body = route.request().postDataJSON() as Record<string, unknown>
      if (body.entityId) {
        geofences = geofences.map((g) => (g.entityId === body.entityId ? { ...g, name: String(body.name), radiusM: Number(body.radiusM) } : g))
        return route.fulfill({ json: geofences[0] })
      }
      return route.fulfill({ json: body })
    }
    if (path.startsWith('/v1/places/geofences/') && method === 'DELETE') {
      const id = path.split('/').pop()
      geofences = geofences.filter((g) => g.entityId !== id)
      return route.fulfill({ json: { deleted: true, entityId: id } })
    }
    return route.fulfill({ json: {} })
  })

  return { getLastSyncBody: () => lastSyncBody }
}

test('Gmail 100x command center, synced email inbox, multi-calendar, connector CRUD & geofence edit/delete', async ({ page }) => {
  const { getLastSyncBody } = await mountUpgradedInputs(page)
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.addInitScript(() => localStorage.setItem('pcas_dev_mode', '1'))
  await page.goto('/inputs')

  // 1. Multi-account status on Gmail card, then open Gmail inbox drawer
  await expect(page.getByText('已连接 2 个账号')).toBeVisible()
  await page.getByRole('button', { name: /查看邮件/ }).click()
  const inboxSheet = page.getByRole('dialog')
  await expect(inboxSheet.getByText('COMP3121 Assignment 3 Released')).toBeVisible()
  await expect(inboxSheet.getByText('已提炼 4 条记忆')).toBeVisible()

  // 2. Click synced email -> opens SourceSheet with original email content!
  await inboxSheet.getByRole('button', { name: /COMP3121 Assignment 3 Released/ }).click()
  await expect(page.getByRole('dialog').last()).toBeVisible()
  await page.keyboard.press('Escape')
  await page.keyboard.press('Escape')

  // 3. Open Gmail Settings drawer -> multi-account list + preset chip + paginated sync ("继续同步下一页")
  await page.getByRole('button', { name: /同步设置/ }).click()
  const gmSettings = page.getByRole('dialog')
  await expect(gmSettings.getByText('primary@gmail.example', { exact: true })).toBeVisible()
  await expect(gmSettings.getByText('school@unsw.edu.au', { exact: true })).toBeVisible()
  await gmSettings.getByRole('button', { name: '近 90 天重要' }).click()
  await gmSettings.getByRole('button', { name: '保存过滤规则' }).click()
  await page.keyboard.press('Escape')
  await page.getByRole('button', { name: /立即同步/ }).first().click()
  await expect(page.getByRole('button', { name: '继续同步下一页' })).toBeVisible()
  expect(getLastSyncBody()?.maxResults).toBe(200)

  // 4. Calendar drawer: 60-day switcher + Google multi-calendar picker auto-loaded directly
  await page.getByRole('button', { name: '查看日历与选择' }).click()
  const calSheet = page.getByRole('dialog')
  await calSheet.getByRole('button', { name: '60 天' }).click()
  await expect(calSheet.getByText('COMP3121 Weekly Lecture (60d)')).toBeVisible()
  await expect(calSheet.getByText('UNSW 课表日历')).toBeVisible()
  await page.keyboard.press('Escape')

  // 5. General connector: inline connectivity test, inspect synced items drawer, modal test, edit & delete!
  await page.getByRole('button', { name: '测试连通 学校课表 ICS' }).click()
  await expect(page.getByText(/连通正常（42 ms）：.*解析到 18 条日程/)).toBeVisible()
  await page.getByRole('button', { name: '关闭 学校课表 ICS 测试结果' }).click()

  await page.getByRole('button', { name: '查看已同步' }).click()
  await expect(page.getByText('COMP3121 Algorithms Weekly')).toBeVisible()
  await page.keyboard.press('Escape')

  await page.getByRole('button', { name: '编辑' }).click()
  await page.getByRole('button', { name: '测试连通', exact: true }).click()
  await expect(page.getByText(/解析到 18 条日程/)).toBeVisible()
  await page.getByRole('button', { name: '保存修改' }).click()

  await page.getByRole('button', { name: '删除 学校课表 ICS' }).click()
  await page.getByRole('button', { name: '确认删除' }).click()
  await expect(page.getByText('持续同步连接器（0）')).toBeVisible()

  // 6. Sensors drawer: geofence edit & delete!
  await page.getByRole('button', { name: '管理地点与信号' }).click()
  const sensorsSheet = page.getByRole('dialog')
  await sensorsSheet.getByRole('button', { name: '编辑 UNSW 图书馆' }).click()
  await sensorsSheet.getByRole('button', { name: '保存' }).click()

  await sensorsSheet.getByRole('button', { name: '删除 UNSW 图书馆' }).click()
  await page.getByRole('button', { name: '确认删除' }).click()
  await expect(sensorsSheet.getByText('常用地点（0）')).toBeVisible()
  await page.keyboard.press('Escape')

  // 7. Zero horizontal overflow on both desktop 1440px and mobile 390px!
  expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0)
  await page.setViewportSize({ width: 390, height: 844 })
  await page.waitForTimeout(200)
  expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0)
})
