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

const mockSituation = {
  who: { summary: '独立开发者，偏爱简洁结论', source: '记忆画像', pinned: false },
  where: { summary: '上海 · 书房', source: '常用地点', pinned: false },
  what: { summary: '完成 UI 动线重构', source: '当前焦点', pinned: true },
  localTime: '2026-12-09 10:30',
  pin: {
    identitySummary: '',
    locationPin: '',
    focusPin: '完成 UI 动线重构',
    updatedAt: '2026-12-09T02:30:00Z',
  },
  cache: {
    stablePrefixRatio: 86.4,
    l1: { tier: 'L1', label: '身份与规则', approxTokens: 820, hash: '11223344', stability: '按周稳定' },
    l2: { tier: 'L2', label: '项目摘要', approxTokens: 640, hash: '55667788', stability: '按版本冻结' },
    l3: { tier: 'L3', label: '此刻时间与位置', approxTokens: 120, hash: '99aabbcc', stability: '每轮动态' },
  },
}

test('situation sheet hides L1/L2/L3 cache layout inside a collapsed technical fold and saves pins', async ({ page }) => {
  const st = baseState()
  let savedLocation = ''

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
    if (p === '/v1/workspace/situation') {
      if (route.request().method() === 'PUT') {
        const body = route.request().postDataJSON() as { locationPin?: string }
        savedLocation = body.locationPin ?? ''
        return route.fulfill({ json: { ok: true } })
      }
      return route.fulfill({ json: mockSituation })
    }
    return route.fulfill({ json: {} })
  })

  await page.goto('/')
  await page.getByRole('button', { name: /上海 · 书房/ }).click()

  const sheet = page.getByRole('dialog')
  await expect(sheet).toBeVisible()
  await expect(sheet.getByLabel('我是谁（身份与长期风格偏好）')).toBeVisible()
  await expect(sheet.getByLabel('我在哪（此刻所在地点）')).toBeVisible()
  await expect(sheet.getByText('写入 L1')).toHaveCount(0)
  await expect(sheet.getByText('写入 L3')).toHaveCount(0)

  // Cache layers are folded by default
  await expect(sheet.getByText('~820 tok')).toHaveCount(0)

  // Expanding reveals L1/L2/L3 details
  await sheet.getByRole('button', { name: /技术详情：三层上下文缓存布局/ }).click()
  await expect(sheet.getByText(/~820 tok/)).toBeVisible()
  await expect(sheet.getByText('按周稳定')).toBeVisible()

  await page.setViewportSize({ width: 390, height: 844 })
  await noSidewaysScroll(page)

  // Saving updates location pin
  await sheet.getByLabel('我在哪（此刻所在地点）').fill('咖啡馆二楼')
  await sheet.getByRole('button', { name: '同步给全团队' }).click()
  await expect.poll(() => savedLocation).toBe('咖啡馆二楼')
})
