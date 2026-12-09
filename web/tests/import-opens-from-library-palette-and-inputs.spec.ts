import { expect, test } from '@playwright/test'
import type { State } from '../src/domain/types'

test('global import drawer opens cleanly from library and inputs without leaving the current page', async ({ page }) => {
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
    const p = new URL(route.request().url()).pathname
    if (p === '/v1/workspace') return route.fulfill({ json: state })
    if (p === '/v1/workspace/memories') return route.fulfill({ json: { items: [], total: 0, nextCursor: null } })
    if (p === '/v1/workspace/memory-groups') return route.fulfill({ json: { groups: [] } })
    if (p === '/v1/workspace/memory-facets') return route.fulfill({ json: { people: [], places: [], projects: [] } })
    if (p === '/v1/connectors') return route.fulfill({ json: [] })
    if (p === '/v1/connectors/imports') return route.fulfill({ json: [] })
    if (p === '/v1/connectors/google/status') return route.fulfill({ json: { configured: false, connected: false, accounts: [], redirectUri: '' } })
    if (p === '/v1/workspace/calendar') return route.fulfill({ json: { events: [], conflicts: [] } })
    if (p === '/v1/places/geofences') return route.fulfill({ json: { items: [] } })
    if (p === '/v1/signals') return route.fulfill({ json: { counts: {}, total: 0, items: [] } })
    if (p === '/v1/workspace/roles' || p === '/v1/workspace/situation') return route.fulfill({ status: 404, json: {} })
    return route.fulfill({ json: {} })
  })

  // Open import drawer directly from /library without navigating away
  await page.goto('/library')
  await page.getByRole('button', { name: '导入资料' }).click()
  await expect(page.getByRole('dialog')).toContainText('导入文件与归档')
  await expect(page).toHaveURL(/\/library$/)
  await page.keyboard.press('Escape')

  // Legacy /inputs?tab=import redirects to /inputs?panel=import and opens the same global drawer
  await page.goto('/inputs?tab=import')
  await expect(page.getByRole('dialog')).toContainText('导入文件与归档')
})
