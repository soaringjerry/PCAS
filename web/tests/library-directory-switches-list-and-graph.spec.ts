import { expect, test } from '@playwright/test'
import type { State } from '../src/domain/types'
import { noSidewaysScroll, singleMainLandmark } from './support/layout'

test('library has flat three-view navigation and directory switches cleanly between list and graph', async ({ page }) => {
  const state: State = {
    version: 1,
    revision: 1,
    budgetUsage: 0,
    memoryTotal: 2,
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
    if (p === '/v1/workspace/knowledge/tree') return route.fulfill({ json: { sections: [], layers: { semantic: 0, episodic: 0, reference: 0 } } })
    if (p === '/v1/workspace/knowledge/graph') return route.fulfill({ json: { nodes: [], edges: [], areas: [], meta: { totalEntities: 0, visibleEntities: 0, totalEdges: 0, visibleEdges: 0, hierarchyEdges: 0 } } })
    if (p === '/v1/workspace/roles' || p === '/v1/workspace/situation') return route.fulfill({ status: 404, json: {} })
    return route.fulfill({ json: {} })
  })

  await page.goto('/library')
  await singleMainLandmark(page)

  // Flat 3-tab Seg: 记忆 · 来源 · 目录 (no nested training tab or NowPanel)
  const tabs = page.getByRole('radiogroup', { name: '知识库视图' })
  await expect(tabs.getByRole('radio')).toHaveCount(3)
  await expect(page.getByRole('heading', { name: '眼下' })).toHaveCount(0)

  // Switch to 目录 -> shows 列表 / 星图 view toggle
  await tabs.getByRole('radio', { name: '目录' }).click()
  await expect(page).toHaveURL(/\/library\?tab=repo/)
  const viewSwitch = page.getByRole('radiogroup', { name: '目录呈现方式' })
  await expect(viewSwitch).toBeVisible()
  await viewSwitch.getByRole('radio', { name: '星图' }).click()
  await expect(page).toHaveURL(/\/library\?tab=repo&view=graph/)

  await page.setViewportSize({ width: 390, height: 844 })
  await noSidewaysScroll(page, 'library directory 390px')
})
