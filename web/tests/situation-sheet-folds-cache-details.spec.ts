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

test('home and team settings omit situation controls and reads', async ({ page }) => {
  const st = baseState()
  let requests = 0

  await page.route('**/v1/**', async (route) => {
    const url = new URL(route.request().url())
    const p = url.pathname
    if (p === '/v1/workspace') return route.fulfill({ json: st })
    if (p === '/v1/workspace/schedule') return route.fulfill({ json: { days: [], overdue: [], unclear: [], conflicts: [] } })
    if (p === '/v1/workspace/in-progress') return route.fulfill({ json: { items: [], remaining: 0 } })
    if (p === '/v1/workspace/suggestions') return route.fulfill({ json: { items: [] } })
    if (p === '/v1/workspace/roles') return route.fulfill({ status: 404, json: { error: 'not_found' } })
    if (p === '/v1/workspace/orders') return route.fulfill({ json: { orders: [], summary: { totalOrders: 0, activeOrders: 0, deliveredOrders: 0, failedOrders: 0, undoneOrders: 0, totalNetCost: 0, totalCacheSavings: 0, overallCacheHitRatePct: 0 } } })
    if (p === '/v1/workspace/shops') return route.fulfill({ json: { areas: [], totalShops: 0 } })
    if (p === '/v1/workspace/situation') requests++
    return route.fulfill({ json: {} })
  })

  await page.goto('/')
  await expect(page.getByRole('region', { name: '秘书' })).toBeVisible()
  await expect(page.getByText(/此刻现场/)).toHaveCount(0)
  await page.setViewportSize({ width: 390, height: 844 })
  await noSidewaysScroll(page)
  await page.goto('/settings?tab=team')
  await expect(page.getByText(/平行世界线/).first()).toBeVisible()
  await expect(page.getByText(/此刻现场/)).toHaveCount(0)
  expect(requests).toBe(0)
})
