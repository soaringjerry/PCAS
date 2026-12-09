import { expect, test } from '@playwright/test'
import type { State } from '../src/domain/types'
import { noSidewaysScroll } from './support/layout'

const PROJ_ID = '11111111-1111-4111-8111-111111111111'
const TASK_ID = '22222222-2222-4222-8222-222222222222'
const CALL_ID = '44444444-4444-4444-8444-444444444444'
const ACT_OLD = '55555555-5555-4555-8555-555555555551'
const ACT_LATEST = '55555555-5555-4555-8555-555555555552'

function baseState(): State {
  const now = '2026-12-09T09:00:00Z'
  return {
    version: 1,
    revision: 2,
    budgetUsage: 0.1,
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
    projects: [{ id: PROJ_ID, name: 'CS101 编译器', goal: '按时交付', status: 'active', createdAt: now, updatedAt: now }],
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

test('observe delegation view shows routing, cache breakdown, payload sheet, and undoes the latest undoable action', async ({ page }) => {
  const st = baseState()
  let undoneActionId = ''

  await page.route('**/v1/**', async (route) => {
    const url = new URL(route.request().url())
    const p = url.pathname
    if (p === '/v1/workspace') return route.fulfill({ json: st })
    if (p === '/v1/workspace/roles') return route.fulfill({ status: 404, json: { error: 'not_found' } })
    if (p === '/v1/workspace/situation') return route.fulfill({ status: 404, json: { error: 'not_found' } })
    if (p === '/v1/workspace/orders') {
      return route.fulfill({
        json: {
          orders: [
            {
              id: 'ord-1',
              orderCode: 'ORD-A1B2C3',
              kind: 'deputy_run',
              status: 'delivered',
              statusLabel: '已完成',
              title: '拆解 CS101 实验报告步骤',
              summary: '已生成大纲并创建待办。',
              createdAt: '2026-12-09T09:10:00Z',
              updatedAt: '2026-12-09T09:10:08Z',
              shopId: PROJ_ID,
              shopName: 'CS101 编译器',
              areaName: '学业',
              frontDoor: { key: 'secretary', name: '阿序', title: '前台总管', color: '#2563eb' },
              roles: [{ key: 'secretary', name: '阿序', title: '前台总管', color: '#2563eb' }],
              stepper: [
                { key: 'accepted', label: '已接收', state: 'done' },
                { key: 'delivered', label: '已完成', state: 'done' },
              ],
              hops: [
                {
                  at: '2026-12-09T09:10:01Z',
                  role: { key: 'secretary', name: '阿序', title: '前台总管', color: '#2563eb' },
                  label: '分析并交办给项目掌门人',
                  stage: 'answer',
                  provider: 'openai-api',
                  model: 'gpt-5',
                  outcome: 'returned',
                  durationMs: 1120,
                  inputTokens: 12000,
                  cachedInputTokens: 9600,
                  outputTokens: 280,
                  cost: 0.05,
                  cacheSavings: 0.072,
                  callId: CALL_ID,
                  usageId: 'usage-1',
                  hasPayload: true,
                  routingTier: 'balanced',
                  routingReason: '按角色档位（balanced）保持缓存粘性',
                  routingSticky: true,
                },
              ],
              receipt: {
                calls: 1,
                totalInputTokens: 12000,
                cachedInputTokens: 9600,
                cacheHitRatePct: 80,
                outputTokens: 280,
                grossCost: 0.122,
                cacheSavings: 0.072,
                netCost: 0.05,
              },
              actions: [
                { id: ACT_OLD, summary: '步骤 1', undone: false, undoable: true, itemIds: [TASK_ID] },
                { id: ACT_LATEST, summary: '步骤 2（最新）', undone: false, undoable: true, itemIds: [TASK_ID] },
              ],
              itemIds: [TASK_ID],
            },
          ],
          summary: {
            totalOrders: 1,
            activeOrders: 0,
            deliveredOrders: 1,
            failedOrders: 0,
            undoneOrders: 0,
            totalNetCost: 0.05,
            totalCacheSavings: 0.072,
            overallCacheHitRatePct: 80,
          },
        },
      })
    }
    if (p === `/v1/workspace/model-calls/${CALL_ID}/payload`) {
      return route.fulfill({
        json: {
          callId: CALL_ID,
          function: 'secretary',
          stage: 'answer',
          provider: 'openai-api',
          model: 'gpt-5',
          promptName: 'secretary',
          outcome: 'returned',
          accountingState: 'settled',
          hasPayload: true,
          instructions: '你是用户的前台总管。',
          modelInput: '用户请求：拆解 CS101 实验报告步骤',
          rawOutput: '{"reply":"已生成大纲"}',
          createdAt: '2026-12-09T09:10:01Z',
        },
      })
    }
    if (p === '/v1/workspace/commands' && route.request().method() === 'POST') {
      const cmd = route.request().postDataJSON() as { type?: string; id?: string }
      if (cmd.type === 'undoAction' && cmd.id) undoneActionId = cmd.id
      return route.fulfill({ json: { ...st, revision: st.revision + 1 } })
    }
    return route.fulfill({ json: {} })
  })

  // Legacy /observe?tab=orders redirects cleanly to /observe?view=orders
  await page.goto('/observe?tab=orders')
  await expect(page).toHaveURL(/\/observe\?view=orders/)

  await expect(page.getByText('费用与缓存明细')).toBeVisible()
  await expect(page.getByText('balanced · 缓存粘性')).toBeVisible()
  await expect(page.getByText(/路由决策：按角色档位/)).toBeVisible()
  await expect(page.getByText('-¥0.07')).toBeVisible()

  // Inspect payload sheet via 看调用内容
  await page.getByRole('button', { name: '看调用内容' }).click()
  await expect(page.getByText('用户请求：拆解 CS101 实验报告步骤')).toBeVisible()
  await page.getByText('System Prompt').click()
  await expect(page.getByText('你是用户的前台总管。').first()).toBeVisible()
  await page.getByRole('button', { name: '关闭', exact: true }).click()

  // Undo fires against the latest undoable action (not the first)
  await page.getByRole('button', { name: '撤销这一步' }).click()
  await expect.poll(() => undoneActionId).toBe(ACT_LATEST)

  await page.setViewportSize({ width: 390, height: 844 })
  await noSidewaysScroll(page)
})
