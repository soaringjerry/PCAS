import { expect, test } from '@playwright/test'
import type { State } from '../src/domain/types'
import { noSidewaysScroll, singleMainLandmark } from './support/layout'

test('inputs shows clean channel status cards and opens single-purpose drawers for Gmail, calendar, sensors and connectors', async ({ page }) => {
  const state: State = {
    version: 1,
    revision: 1,
    budgetUsage: 0,
    memoryTotal: 0,
    notices: [],
    settings: { timezone: 'Asia/Shanghai', city: '上海', dailyBudget: 20, autoAccept: false, wakeIdeas: true, followUps: true, dailyReviewAt: '21:00' },
    projects: [],
    tasks: [],
    ideas: [],
    docs: [],
    runs: [],
    candidates: [],
    memories: [],
    sources: [],
    jobs: [],
    activity: [],
    excludedMemories: {},
    agents: [],
    samples: [],
  }

  await page.route('**/v1/**', async (route) => {
    const url = new URL(route.request().url())
    const p = url.pathname
    if (p === '/v1/workspace') return route.fulfill({ json: state })
    if (p === '/v1/connectors') {
      return route.fulfill({
        json: [
          { id: 'c1', name: 'UNSW 课表', kind: 'calendar_ics', url: 'https://cal.example/u.ics', enabled: true, version: 1, interval_seconds: 1800, status: 'idle', imported: 12, gaps: [] },
        ],
      })
    }
    if (p === '/v1/connectors/google/status') {
      return route.fulfill({
        json: {
          configured: true,
          connected: true,
          email: 'me@gmail.com',
          accounts: [{ email: 'me@gmail.com', primary: true, lastSyncImported: 18, lastSyncFetched: 20, lastSyncDuplicates: 2, lastSyncFailed: 0 }],
          gmailQuery: 'newer_than:30d',
          maxResults: 100,
          autoSync: true,
          syncIntervalMinutes: 15,
          syncAttachments: true,
          syncCalendar: true,
          autoCreateStudio: true,
          redirectUri: 'http://127.0.0.1/v1/connectors/google/callback',
        },
      })
    }
    if (p === '/v1/connectors/google/messages') {
      return route.fulfill({
        json: {
          total: 1,
          extractedCount: 1,
          processingCount: 0,
          failedCount: 0,
          items: [
            { id: 'src-1', version: 1, title: 'CS101 作业通知', from: 'prof@uni.edu', excerpt: '周五前提交', expressedAt: '2026-12-09T01:00:00Z', memoryCount: 2, jobState: 'done', attachments: [], derivedCount: 0, gaps: [] },
          ],
        },
      })
    }
    if (p === '/v1/connectors/google/calendars') {
      return route.fulfill({ json: { items: [{ id: 'primary', summary: '主日历', primary: true, selected: true }] } })
    }
    if (p === '/v1/workspace/calendar') {
      return route.fulfill({ json: { events: [{ id: 'e1', uid: 'u1', title: '组会', startsAt: '2026-12-10T02:00:00Z', endsAt: '2026-12-10T03:00:00Z', allDay: false, status: 'confirmed' }], conflicts: [] } })
    }
    if (p === '/v1/places/geofences') {
      return route.fulfill({ json: { items: [{ entityId: 'geo-1', name: '主图书馆', lat: -33.91, lng: 151.23, radiusM: 180 }] } })
    }
    if (p === '/v1/signals') return route.fulfill({ json: { counts: {}, total: 0, items: [] } })
    if (p === '/v1/workspace/roles' || p === '/v1/workspace/situation') return route.fulfill({ status: 404, json: {} })
    return route.fulfill({ json: {} })
  })

  await page.goto('/inputs')
  await singleMainLandmark(page)

  // Clean channel cards (no duplicate KPI strip, no tablist)
  await expect(page.getByRole('tablist')).toHaveCount(0)
  await expect(page.getByRole('heading', { name: 'Gmail' })).toBeVisible()
  await expect(page.getByRole('heading', { name: '日历与日程' })).toBeVisible()
  await expect(page.getByRole('heading', { name: '随身感知与常用地点' })).toBeVisible()

  // Gmail inbox drawer opens cleanly
  await page.getByRole('button', { name: /查看邮件/ }).click()
  await expect(page.getByRole('dialog')).toContainText('CS101 作业通知')
  await page.keyboard.press('Escape')

  // Gmail settings drawer opens cleanly
  await page.getByRole('button', { name: '同步设置' }).click()
  await expect(page.getByRole('dialog')).toContainText('同步范围与过滤规则')
  await page.keyboard.press('Escape')

  // Calendar drawer opens with multi-calendar picker and events
  await page.getByRole('button', { name: '查看日历与选择' }).click()
  await expect(page.getByRole('dialog')).toContainText('主日历')
  await expect(page.getByRole('dialog')).toContainText('组会')
  await page.keyboard.press('Escape')

  // Sensors drawer opens with geofences (no voice memo button inside sensors)
  await page.getByRole('button', { name: '管理地点与信号' }).click()
  await expect(page.getByRole('dialog')).toContainText('主图书馆')
  await expect(page.getByRole('dialog')).not.toContainText('语音备忘')
  await page.keyboard.press('Escape')

  await page.setViewportSize({ width: 390, height: 844 })
  await noSidewaysScroll(page, 'inputs channel cards 390px')
})
