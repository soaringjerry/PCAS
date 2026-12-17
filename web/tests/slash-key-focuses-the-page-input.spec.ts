import { expect, test, type Page } from '@playwright/test'
import type { State } from '../src/domain/types'

const TASK_ID = '22222222-2222-4222-8222-222222222222'

function sampleState(): State {
  const now = '2026-12-09T08:00:00Z'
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
    tasks: [
      {
        id: TASK_ID,
        title: '验证快捷键聚焦',
        notes: '',
        status: 'todo',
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
  const st = sampleState()
  await page.route('**/v1/**', async (route) => {
    const p = new URL(route.request().url()).pathname
    if (p === '/v1/workspace') return route.fulfill({ json: st })
    if (p === '/v1/workspace/schedule') return route.fulfill({ json: { days: [], overdue: [], unclear: [], conflicts: [] } })
    if (p === '/v1/workspace/in-progress') return route.fulfill({ json: { items: [], remaining: 0 } })
    if (p === '/v1/workspace/suggestions') return route.fulfill({ json: { items: [] } })
    if (p === '/v1/workspace/roles') return route.fulfill({ status: 404, json: {} })
    if (p === '/v1/workspace/situation') return route.fulfill({ status: 404, json: {} })
    if (p === '/v1/workspace/orders') return route.fulfill({ json: { orders: [], summary: { totalOrders: 0, activeOrders: 0, deliveredOrders: 0, failedOrders: 0, undoneOrders: 0, totalNetCost: 0, totalCacheSavings: 0, overallCacheHitRatePct: 0 } } })
    if (p === '/v1/workspace/shops') return route.fulfill({ json: { areas: [], totalShops: 0 } })
    if (p === '/v1/workspace/memories') return route.fulfill({ json: { items: [], total: 0, next: '' } })
    if (p === '/v1/workspace/memory-groups') return route.fulfill({ json: { items: [] } })
    if (p === '/v1/workspace/memory-facets') return route.fulfill({ json: { groups: [], people: [], places: [] } })
    if (p === '/v1/workspace/handover') return route.fulfill({ json: { body: '', stale: false, builtAt: '' } })
    if (p === '/v1/workspace/deadlines') return route.fulfill({ json: { items: [] } })
    if (p === '/v1/workspace/knowledge/graph') {
      return route.fulfill({
        json: {
          stats: { totalMemories: 0, semanticCount: 0, episodicCount: 0, referenceCount: 0, entityCount: 0, projectCount: 0, peopleCount: 0, placeCount: 0, areaCount: 0, topicCount: 0, sourceCount: 0, deadlineCount: 0, requirementCount: 0, signalCount: 0, patternCount: 0 },
          nodes: [],
          edges: [],
          truncated: false,
        },
      })
    }
    if (p === '/v1/workspace/items/' + TASK_ID + '/dossier') return route.fulfill({ status: 404, json: {} })
    if (p === '/v1/workspace/conflicts') return route.fulfill({ json: { items: [] } })
    if (p === '/v1/desk/turns') return route.fulfill({ json: [] })
    return route.fulfill({ json: {} })
  })
}

test('"/" focuses the active page input and falls back to command palette when no page input exists', async ({ page }) => {
  await mockApp(page)

  // Home: "/" focuses secretary textarea
  await page.goto('/')
  await expect(page.getByRole('textbox', { name: '跟秘书说' })).toBeVisible()
  await page.keyboard.press('/')
  await expect(page.getByRole('textbox', { name: '跟秘书说' })).toBeFocused()

  // Thing page: "/" focuses thing secretary textarea
  await page.goto(`/t/${TASK_ID}`)
  await expect(page.getByRole('textbox', { name: '跟秘书说' })).toBeVisible()
  await page.keyboard.press('/')
  await expect(page.getByRole('textbox', { name: '跟秘书说' })).toBeFocused()

  // Library memory tab: "/" focuses memory search input
  await page.goto('/library')
  await expect(page.getByRole('textbox', { name: '搜索记忆' })).toBeVisible()
  await page.keyboard.press('/')
  await expect(page.getByRole('textbox', { name: '搜索记忆' })).toBeFocused()

  // Library graph view (via legacy ?tab=graph -> ?tab=repo&view=graph): "/" opens CommandPalette cleanly
  await page.goto('/library?tab=graph')
  await expect(page).toHaveURL(/\/library\?tab=repo&view=graph/)
  await expect(page.getByRole('radiogroup', { name: '目录呈现方式' })).toBeVisible()
  await page.keyboard.press('/')
  await expect(page.getByRole('dialog')).toBeVisible()

  // While dialog is open, pressing "/" does not leak outside
  await page.keyboard.press('Escape')
  await expect(page.getByRole('dialog')).toHaveCount(0)
})
