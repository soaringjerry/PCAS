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
    if (p === '/v1/workspace/memories') return route.fulfill({ json: { items: [], total: 0, next: '' } })
    if (p === '/v1/workspace/handover') {
      return route.fulfill({
        json: {
          body: '## 他是谁和现在的处境\n全栈开发者，正在打磨 PCAS。\n\n## 怎么跟他配合\n中文直接给结论。\n\n## 时间和节奏\n白天推进核心功能。',
          builtAt: '2026-12-09T09:00:00Z',
          stale: false,
        },
      })
    }
    if (p === '/v1/workspace/memory-groups') return route.fulfill({ json: { items: [] } })
    if (p === '/v1/workspace/memory-facets') return route.fulfill({ json: { groups: [], people: [], places: [] } })
    if (p === '/v1/workspace/knowledge/tree') {
      return route.fulfill({
        json: {
          stats: { totalMemories: 0, semanticCount: 0, episodicCount: 0, referenceCount: 0, entityCount: 0, projectCount: 0, peopleCount: 0, placeCount: 0, areaCount: 0, topicCount: 0, sourceCount: 0, deadlineCount: 0, requirementCount: 0, signalCount: 0, patternCount: 0 },
          me: [],
          projects: [],
          people: [],
          areas: [],
          places: [],
          topics: [],
        },
      })
    }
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
    if (p === '/v1/workspace/roles' || p === '/v1/workspace/situation') return route.fulfill({ status: 404, json: {} })
    return route.fulfill({ json: {} })
  })

  await page.goto('/library')
  await singleMainLandmark(page)

  // Flat 3-tab Seg: 记忆 · 来源 · 目录 (no legacy "眼下" wall, but direct profile summary card IS visible!)
  const tabs = page.getByRole('radiogroup', { name: '知识库视图' })
  await expect(tabs.getByRole('radio')).toHaveCount(3)
  await expect(page.getByRole('heading', { name: '眼下' })).toHaveCount(0)
  const summaryCard = page.getByRole('region', { name: '我的记忆总结' })
  await expect(summaryCard).toBeVisible()
  await expect(summaryCard).toContainText('全栈开发者，正在打磨 PCAS。')
  await summaryCard.getByRole('button', { name: /看全文/ }).click()
  await expect(summaryCard).toContainText('白天推进核心功能。')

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
