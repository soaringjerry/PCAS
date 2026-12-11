import { expect, test } from '@playwright/test'
import type { State } from '../src/domain/types'

test('Secretary shows live first-round tool progress, multi-bubble replies, and collapsible team summary', async ({ page }) => {
  const state: State = {
    version: 1,
    revision: 1,
    budgetUsage: 0,
    memoryTotal: 0,
    notices: [],
    settings: { timezone: 'Australia/Sydney', city: 'Sydney', dailyBudget: 20, autoAccept: false, wakeIdeas: true, followUps: true, dailyReviewAt: '21:00' },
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

  let releaseTurn: (() => void) | null = null
  const turnGate = new Promise<void>((resolve) => {
    releaseTurn = resolve
  })
  let progressPolled = false

  await page.route('**/v1/**', async (route) => {
    const url = new URL(route.request().url())
    const p = url.pathname
    if (p === '/v1/workspace') return route.fulfill({ json: state })
    if (p === '/v1/workspace/schedule') return route.fulfill({ json: { from: '2026-12-10', to: '2026-12-14', timezone: 'Australia/Sydney', days: [], overdue: [], unclear: [], conflicts: [] } })
    if (p === '/v1/workspace/in-progress') return route.fulfill({ json: { items: [], total: 0, remaining: 0 } })
    if (p === '/v1/workspace/suggestions') return route.fulfill({ json: { items: [] } })
    if (p === '/v1/workspace/shops') return route.fulfill({ json: { areas: [], totalShops: 0 } })
    if (p === '/v1/workspace/roles' || p === '/v1/workspace/situation') return route.fulfill({ status: 404, json: {} })

    if (p.startsWith('/v1/desk/progress/')) {
      progressPolled = true
      return route.fulfill({
        json: {
          active: true,
          requestId: p.split('/').pop(),
          round: 1,
          status: '🔍 我先让司卷翻看原始邮件、让驿使去查 Gmail，稍等我几秒～',
          steps: [{ round: 1, role: 'archivist', tool: 'archivist_read_evidence', summary: '翻看 1 份原文' }],
        },
      })
    }

    if (p === '/v1/desk/turn') {
      const body = route.request().postDataJSON() as { conversationId: string; text: string }
      await turnGate
      return route.fulfill({
        json: {
          conversationId: body.conversationId,
          state,
          turn: {
            id: 'turn-agentic-1',
            text: body.text,
            reply: '刚帮你查到了！你的键盘键帽套装昨天已发出。\n\n承运商是 FastShip，运单号 TRACK-88001。',
            bubbles: ['刚帮你查到了！你的键盘键帽套装昨天已发出。', '承运商是 FastShip，运单号 TRACK-88001。'],
            teamSummary: '🤝 本轮协作：司卷翻看了 2 份原文 · 驿使实时查了 Gmail（新入库 1 封）',
            teamSteps: [
              { round: 1, role: 'archivist', roleName: '司卷', tool: 'archivist_read_evidence', reason: '核对原始订单邮件里的商品明细与运单号', summary: '翻看 2 份原文', durationMs: 92 },
              { round: 1, role: 'scout', roleName: '驿使', tool: 'scout_check_gmail', reason: '本地未命中新邮件，实时只读查近14天Gmail', summary: '实时查了 Gmail（新入库 1 封）', durationMs: 410 },
            ],
            cards: [],
            receipts: [],
            ask: null,
            agent: 'secretary',
            createdAt: '2026-12-10T09:20:00Z',
          },
        },
      })
    }

    return route.fulfill({ json: {} })
  })

  await page.goto('/')
  const textbox = page.getByRole('textbox', { name: '跟秘书说' })
  await textbox.fill('我买的键帽啥时候能发货啊，帮我看看邮箱')
  await page.getByRole('button', { name: '发送' }).click()

  // Live first-round progress shows immediately while /v1/desk/turn is still running.
  await expect(page.getByText('🔍 我先让司卷翻看原始邮件、让驿使去查 Gmail，稍等我几秒～')).toBeVisible({ timeout: 5000 })
  await expect(page.getByText('已完成 1 步查证')).toBeVisible()
  expect(progressPolled).toBe(true)

  // Release the turn response and verify multi-bubble reply + collapsible team summary.
  releaseTurn!()
  const bubbles = page.locator('.sec-bubble')
  await expect(bubbles).toHaveCount(2)
  await expect(bubbles.nth(0)).toContainText('刚帮你查到了！你的键盘键帽套装昨天已发出。')
  await expect(bubbles.nth(1)).toContainText('承运商是 FastShip，运单号 TRACK-88001。')

  const summary = page.locator('.sec-team-summary')
  await expect(summary).toContainText('🤝 本轮协作：司卷翻看了 2 份原文 · 驿使实时查了 Gmail（新入库 1 封）')
  // Collapsed by default; expands on click to show per-round steps and link to /observe.
  await expect(page.locator('.sec-team-steps')).toBeHidden()
  await summary.click()
  await expect(page.locator('.sec-team-steps')).toBeVisible()
  await expect(page.locator('.sec-team-steps')).toContainText('司卷')
  await expect(page.locator('.sec-team-steps')).toContainText('原因：核对原始订单邮件里的商品明细与运单号')
  await expect(page.locator('.sec-team-steps')).toContainText('驿使')
  await expect(page.locator('.sec-team-steps')).toContainText('原因：本地未命中新邮件，实时只读查近14天Gmail')
  await expect(page.getByRole('link', { name: /去观测台查看完整调用轨迹/ })).toBeVisible()
})
