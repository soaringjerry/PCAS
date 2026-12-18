import { expect, test } from '@playwright/test'
import type { State } from '../src/domain/types'
import { noSidewaysScroll } from './support/layout'

function baseState(): State {
  return {
    version: 1,
    revision: 1,
    budgetUsage: 0,
    memoryTotal: 0,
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
}

test('top bar stays at four items, settings uses grouped nav with inputs inside, and observe consolidates to four views with keyboard Seg', async ({ page }) => {
  const st = baseState()
  await page.route('**/v1/**', async (route) => {
    const url = new URL(route.request().url())
    const p = url.pathname
    if (p === '/v1/workspace') return route.fulfill({ json: st })
    if (p === '/v1/workspace/roles') return route.fulfill({ status: 404, json: { error: 'not_found' } })
    if (p === '/v1/workspace/situation') return route.fulfill({ status: 404, json: { error: 'not_found' } })
    if (p === '/v1/workspace/activity/day') {
      return route.fulfill({
        json: {
          date: '2026-12-09',
          timezone: 'Asia/Shanghai',
          eventCount: 0,
          omittedEvents: 0,
          kinds: {},
          events: [],
          cost: {
            settled: 0,
            invocations: 0,
            estimatedCostInvocations: 0,
            unknownCostInvocations: 0,
            heldReservations: 0,
            byFunction: [],
          },
          gaps: [],
        },
      })
    }
    if (p === '/v1/workspace/usage') {
      return route.fulfill({
        json: {
          days: [],
          calls: [],
          summary: { calls: 0, settled: 0, heldReservations: 0, inputTokens: 0, outputTokens: 0, unknownCostCalls: 0, estimatedCostCalls: 0, byPurpose: [], byProvider: [] },
        },
      })
    }
    if (p === '/v1/workspace/orders') {
      return route.fulfill({
        json: {
          orders: [],
          summary: { totalOrders: 0, activeOrders: 0, deliveredOrders: 0, failedOrders: 0, undoneOrders: 0, totalNetCost: 0, totalCacheSavings: 0, overallCacheHitRatePct: 0 },
        },
      })
    }
    if (p === '/v1/workspace/tidy-decisions') {
      return route.fulfill({
        json: {
          items: [],
          total: 0,
          counts: { applied: 0, undone: 0, pending: 0 },
        },
      })
    }
    if (p === '/v1/notify/config') return route.fulfill({ json: { webPush: { publicKey: '', subscriptions: 0 }, telegram: { configured: false, chatId: '' } } })
    if (p === '/v1/models/pool') return route.fulfill({ json: { providers: [], routing: { auto_enabled: true, prefer_local_background: true, budget_downgrade_pct: 80 }, previews: [] } })
    if (p === '/v1/chatgpt/account') return route.fulfill({ json: { connected: false } })
    if (p === '/v1/chatgpt/direct/account') return route.fulfill({ json: { enabled: false, connected: false } })
    if (p === '/v1/models/openai') return route.fulfill({ json: { text: { configured: false }, embedding: { configured: false } } })
    if (p === '/v1/connectors') return route.fulfill({ json: [] })
    if (p === '/v1/connectors/google/status') return route.fulfill({ json: { configured: false, connected: false, accounts: [], redirectUri: 'http://127.0.0.1/v1/connectors/google/callback' } })
    if (p === '/v1/workspace/calendar') return route.fulfill({ json: { events: [], conflicts: [] } })
    if (p === '/v1/places/geofences') return route.fulfill({ json: { items: [] } })
    if (p === '/v1/signals') return route.fulfill({ json: { items: [] } })
    return route.fulfill({ json: {} })
  })

  await page.goto('/settings')

  // Top bar has exactly 4 items: 搜索, 知识库, 观察, 设置 (no 团队 / 接入 top-bar buttons)
  const topNav = page.getByRole('navigation', { name: '导航' })
  await expect(topNav.locator('a, button')).toHaveCount(4)
  await expect(topNav.getByRole('button', { name: '团队与说明书' })).toHaveCount(0)
  await expect(topNav.getByRole('link', { name: '接入' })).toHaveCount(0)

  // Settings removes duplicate overview tiles and uses 6 grouped links
  await expect(page.locator('.set-overview')).toHaveCount(0)
  const sidebar = page.getByRole('navigation', { name: '设置分组' })
  await expect(sidebar.locator('a')).toHaveCount(6)
  await expect(sidebar.getByRole('link', { name: '通用' })).toHaveAttribute('aria-current', 'page')
  await expect(page.getByRole('heading', { name: '时间和地点' })).toBeVisible()

  // Clicking 接入 in sidebar navigates to /inputs while keeping 设置 active in top bar and sidebar visible
  await sidebar.getByRole('link', { name: '接入' }).click()
  await expect(page).toHaveURL(/\/inputs$/)
  await expect(topNav.getByRole('link', { name: '设置' })).toHaveAttribute('aria-current', 'page')
  await expect(page.getByRole('navigation', { name: '设置分组' }).getByRole('link', { name: '接入' })).toHaveAttribute('aria-current', 'page')

  // Observe consolidates to 3 top tabs (今天动态 / 花费与健康 / 记忆规则) and supports keyboard arrow navigation on Seg
  await page.goto('/observe')
  const seg = page.getByRole('radiogroup', { name: '观察面板分区' })
  const radios = seg.getByRole('radio')
  await expect(radios).toHaveCount(3)
  await expect(radios.nth(0)).toHaveAttribute('aria-checked', 'true')

  await radios.nth(0).focus()
  await page.keyboard.press('ArrowRight')
  await expect(page).toHaveURL(/\/observe\?tab=health/)
  await expect(radios.nth(1)).toHaveAttribute('aria-checked', 'true')

  await page.keyboard.press('ArrowLeft')
  await expect(page).toHaveURL(/\/observe$/)

  // Single 3-choice sub-switcher navigates cleanly between 今天时间轴 / 后台任务记录 / 自动收拾
  const sub = page.getByRole('tablist', { name: '动态视角切换' })
  await sub.getByRole('tab', { name: /后台任务记录/ }).click()
  await expect(page).toHaveURL(/\/observe\?view=orders/)
  await expect(page.getByText(/暂无后台任务记录|暂无匹配的后台任务记录/)).toBeVisible()

  await sub.getByRole('tab', { name: /自动收拾/ }).click()
  await expect(page).toHaveURL(/\/observe\?view=tidy/)

  // Verify 390px mobile zero overflow on Settings, Inputs, and Observe
  await page.setViewportSize({ width: 390, height: 844 })
  for (const path of ['/settings', '/settings?tab=team', '/inputs', '/observe']) {
    await page.goto(path)
    await noSidewaysScroll(page)
  }
})
