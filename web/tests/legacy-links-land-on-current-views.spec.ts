import { expect, test, type Page } from '@playwright/test'
import type { State } from '../src/domain/types'
import { singleMainLandmark } from './support/layout'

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

async function mockApp(page: Page) {
  const st = baseState()
  await page.route('**/v1/**', async (route) => {
    const url = new URL(route.request().url())
    const p = url.pathname
    if (p === '/v1/workspace') return route.fulfill({ json: st })
    if (p === '/v1/workspace/schedule') return route.fulfill({ json: { days: [], overdue: [], unclear: [], conflicts: [] } })
    if (p === '/v1/workspace/in-progress') return route.fulfill({ json: { items: [], remaining: 0 } })
    if (p === '/v1/workspace/suggestions') return route.fulfill({ json: { items: [] } })
    if (p === '/v1/workspace/roles') return route.fulfill({ status: 404, json: { error: 'not_found' } })
    if (p === '/v1/workspace/situation') return route.fulfill({ status: 404, json: { error: 'not_found' } })
    if (p === '/v1/workspace/orders') return route.fulfill({ json: { orders: [], summary: { totalOrders: 0, activeOrders: 0, deliveredOrders: 0, failedOrders: 0, undoneOrders: 0, totalNetCost: 0, totalCacheSavings: 0, overallCacheHitRatePct: 0 } } })
    if (p === '/v1/workspace/shops') return route.fulfill({ json: { areas: [], totalShops: 0 } })
    if (p === '/v1/workspace/memories') return route.fulfill({ json: { items: [], total: 0, nextCursor: null } })
    if (p === '/v1/workspace/memory-groups') return route.fulfill({ json: { groups: [] } })
    if (p === '/v1/workspace/memory-facets') return route.fulfill({ json: { people: [], places: [], projects: [] } })
    if (p === '/v1/workspace/handover') return route.fulfill({ json: { body: '', stale: false, builtAt: '' } })
    if (p === '/v1/workspace/deadlines') return route.fulfill({ json: { items: [] } })
    if (p === '/v1/workspace/knowledge/graph') return route.fulfill({ json: { nodes: [], edges: [], areas: [], meta: { totalEntities: 0, visibleEntities: 0, totalEdges: 0, visibleEdges: 0, hierarchyEdges: 0 } } })
    if (p === '/v1/workspace/knowledge/tree') return route.fulfill({ json: { sections: [], layers: { semantic: 0, episodic: 0, reference: 0 } } })
    if (p === '/v1/workspace/activity/day') return route.fulfill({ json: { date: '2026-12-09', items: [], summary: { total: 0, settledCost: 0, heldReservations: 0, failures: 0, deferrals: 0, unknownCostCalls: 0, estimatedCostCalls: 0 }, byFunction: [], gaps: [] } })
    if (p === '/v1/workspace/calendar') return route.fulfill({ json: { events: [], conflicts: [] } })
    if (p === '/v1/connectors') return route.fulfill({ json: [] })
    if (p === '/v1/connectors/google/status') return route.fulfill({ json: { configured: false, connected: false, accounts: [], redirectUri: 'http://127.0.0.1/v1/connectors/google/callback' } })
    if (p === '/v1/places/geofences') return route.fulfill({ json: { items: [] } })
    if (p === '/v1/models/pool') return route.fulfill({ json: { providers: [], routing: { auto_enabled: true, prefer_local_background: true, budget_downgrade_pct: 80 }, previews: [] } })
    if (p === '/v1/notify/config') return route.fulfill({ json: { vapidPublicKey: '', subscribed: false, telegramConfigured: false } })
    if (p === '/v1/chatgpt/account') return route.fulfill({ json: { connected: false } })
    if (p === '/v1/chatgpt/direct/account') return route.fulfill({ json: { enabled: false, connected: false } })
    if (p === '/v1/models/openai') return route.fulfill({ json: { text: { configured: false }, embedding: { configured: false } } })
    return route.fulfill({ json: {} })
  })
}

test('legacy links redirect cleanly and every page exposes a single main landmark', async ({ page }) => {
  await mockApp(page)

  // /inputs?tab=models -> /settings?tab=models
  await page.addInitScript(() => localStorage.setItem('pcas_dev_mode', '1'))
  await page.goto('/inputs?tab=models')
  await expect(page).toHaveURL(/\/settings\?tab=models/)
  await singleMainLandmark(page)

  // Legacy library tabs preserve params cleanly
  await page.goto('/library?tab=memory&q=hello')
  await expect(page).toHaveURL(/\/library\?q=hello/)
  await page.goto('/library?tab=graph&node=proj-1')
  await expect(page).toHaveURL(/\/library\?node=proj-1&tab=repo&view=graph|\/library\?tab=repo&node=proj-1&view=graph/)
  await page.goto('/library?tab=training')
  await expect(page).toHaveURL(/\/settings\?tab=data/)

  // Legacy inputs tabs map to clean channel drawers (preserving OAuth params)
  await page.goto('/inputs?tab=sensors')
  await expect(page).toHaveURL(/\/inputs\?panel=sensors/)
  await page.goto('/inputs?tab=calendar')
  await expect(page).toHaveURL(/\/inputs\?panel=calendar/)
  await page.goto('/inputs?tab=connectors')
  await expect(page).toHaveURL(/\/inputs$/)

  // Legacy observe & settings tabs normalize to canonical routes
  await page.goto('/observe?tab=orders')
  await expect(page).toHaveURL(/\/observe\?view=orders/)
  await page.goto('/observe?tab=tidy')
  await expect(page).toHaveURL(/\/observe\?view=tidy/)
  await page.goto('/observe?tab=activity&date=2026-12-09')
  await expect(page).toHaveURL(/\/observe\?date=2026-12-09/)
  await page.goto('/settings?tab=all')
  await expect(page).toHaveURL(/\/settings$/)

  // Retired home routes land on /
  for (const legacy of ['/today', '/inbox', '/upcoming', '/ideas', '/things']) {
    await page.goto(legacy)
    await expect(page).toHaveURL(/\/$/)
    await singleMainLandmark(page)
  }

  // Primary pages each render a single <main> landmark
  for (const path of ['/library', '/inputs', '/observe', '/observe/trace', '/settings', '/does-not-exist']) {
    await page.goto(path)
    await singleMainLandmark(page)
  }
})
