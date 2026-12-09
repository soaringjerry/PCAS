import { expect, test } from '@playwright/test'
import type { State } from '../src/domain/types'
import { noSidewaysScroll } from './support/layout'

test('home opens full schedule and global handover in a sheet and navigates cleanly to memory', async ({ page }) => {
  const state: State = {
    version: 1,
    revision: 1,
    budgetUsage: 0,
    memoryTotal: 1,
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

  const dismissedIds: string[] = []
  await page.route('**/v1/**', async (route) => {
    const p = new URL(route.request().url()).pathname
    if (p === '/v1/workspace') return route.fulfill({ json: state })
    if (p === '/v1/workspace/schedule') {
      return route.fulfill({
        json: {
          from: '2026-12-09',
          to: '2026-12-12',
          timezone: 'Asia/Shanghai',
          days: [],
          overdue: [],
          unclear: [
            { id: 'u-1', kind: 'appointment', title: '约导师聊论文方向', timeNote: '只说下周找时间', originalText: '下周抽空找导师聊论文', source: { kind: 'deadline', memoryId: 'mem-1' } },
          ],
          conflicts: [],
        },
      })
    }
    if (p === '/v1/workspace/in-progress') return route.fulfill({ json: { items: [], total: 0, remaining: 0 } })
    if (p === '/v1/workspace/suggestions') {
      return route.fulfill({
        json: {
          items: [
            { id: 'sug-1', kind: 'arrival', title: '到达图书馆 · 推进开题报告', reason: '刚到达常用学习地点' },
            { id: 'sug-2', kind: 'deadline', title: '临近截止 · 核对实验数据', reason: '距离截止不足 48 小时' },
            { id: 'sug-3', kind: 'habit', title: '晚间复盘 · 整理今日笔记', reason: '接近你平时的晚间收尾时段' },
          ],
        },
      })
    }
    if (p.startsWith('/v1/workspace/suggestions/') && p.endsWith('/dismiss')) {
      dismissedIds.push(p.split('/')[4] ?? '')
      return route.fulfill({ json: { ok: true } })
    }
    if (p === '/v1/workspace/handover') return route.fulfill({ json: { body: '## 本周重点\n准备期末演示与架构评审', builtAt: '2026-12-09T01:00:00Z', stale: false } })
    if (p === '/v1/workspace/deadlines') {
      return route.fulfill({
        json: {
          items: [
            { id: 'd1', memoryId: 'mem-1', kind: 'deadline', title: '提交开题报告', at: '2026-12-15T10:00:00Z', recurrence: '', timeNote: '', originalText: '12月15日前交开题报告' },
          ],
        },
      })
    }
    if (p === '/v1/workspace/memories') return route.fulfill({ json: { items: [], total: 0, next: '' } })
    if (p === '/v1/workspace/memories/mem-1') return route.fulfill({ json: { id: 'mem-1', text: '12月15日前交开题报告', kind: 'plan', epistemic: 'confirmed', visibleTo: [], exposure: 1, lastUsedAt: '2026-12-09T00:00:00Z', versions: [], sources: [] } })
    if (p === '/v1/workspace/memory-groups') return route.fulfill({ json: { items: [] } })
    if (p === '/v1/workspace/memory-facets') return route.fulfill({ json: { groups: [], people: [], places: [] } })
    if (p === '/v1/workspace/roles' || p === '/v1/workspace/situation') return route.fulfill({ status: 404, json: {} })
    if (p === '/v1/workspace/shops') return route.fulfill({ json: { areas: [], totalShops: 0 } })
    return route.fulfill({ json: {} })
  })

  await page.goto('/')
  // Up to 3 proactive suggestions stay visible simultaneously and dismiss individually
  const proactive = page.getByRole('region', { name: '主动场景建议' })
  await expect(proactive.getByText('到达图书馆 · 推进开题报告')).toBeVisible()
  await expect(proactive.getByText('临近截止 · 核对实验数据')).toBeVisible()
  await expect(proactive.getByText('晚间复盘 · 整理今日笔记')).toBeVisible()
  await proactive.getByRole('button', { name: '知道了' }).first().click()
  await expect.poll(() => dismissedIds).toEqual(['sug-1'])
  await expect(proactive.getByText('到达图书馆 · 推进开题报告')).toHaveCount(0)
  await expect(proactive.getByText('临近截止 · 核对实验数据')).toBeVisible()

  // Unclear dates pill surfaces on Home without cluttering the timeline, opening the full sheet on click
  await expect(page.getByRole('button', { name: '1 条日期未定' })).toBeVisible()
  await page.getByRole('button', { name: '1 条日期未定' }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog).toBeVisible()
  await expect(dialog).toContainText('准备期末演示与架构评审')
  await expect(dialog).toContainText('提交开题报告')

  await page.setViewportSize({ width: 390, height: 844 })
  await noSidewaysScroll(page, 'home now sheet 390px')

  await dialog.getByRole('button', { name: /提交开题报告/ }).click()
  await expect(page).toHaveURL(/\/library\?m=mem-1/)
})
