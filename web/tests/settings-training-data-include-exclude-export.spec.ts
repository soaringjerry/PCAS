import { expect, test } from '@playwright/test'
import type { State } from '../src/domain/types'

test('training data lives in settings data section with include/exclude controls and JSONL export', async ({ page }) => {
  const now = '2026-12-09T02:00:00Z'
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
    samples: [
      {
        id: 's1',
        kind: 'correction',
        state: 'candidate',
        epistemic: 'confirmed',
        stale: false,
        prompt: '明天几点开会？',
        response: '上午 10 点',
        version: 1,
        origin: { label: '你的纠正' },
        createdAt: now,
      },
    ],
  }

  const commands: Record<string, unknown>[] = []
  await page.route('**/v1/**', async (route) => {
    const p = new URL(route.request().url()).pathname
    if (p === '/v1/workspace') return route.fulfill({ json: state })
    if (p === '/v1/workspace/commands') {
      const body = route.request().postDataJSON() as Record<string, unknown>
      commands.push(body)
      if (body.type === 'setSampleState') {
        state.samples[0] = { ...state.samples[0], state: body.state as 'included' | 'excluded' }
        state.revision++
      }
      return route.fulfill({ json: state })
    }
    if (p === '/v1/notify/config') return route.fulfill({ json: { vapidPublicKey: '', subscribed: false, telegramConfigured: false } })
    if (p === '/v1/workspace/roles' || p === '/v1/workspace/situation') return route.fulfill({ status: 404, json: {} })
    return route.fulfill({ json: {} })
  })

  await page.goto('/library?tab=training')
  await expect(page).toHaveURL(/\/settings\?tab=data/)
  await expect(page.getByText('明天几点开会？')).toBeVisible()

  await page.getByRole('button', { name: '纳入' }).click()
  await expect.poll(() => commands.some((c) => c.type === 'setSampleState' && c.state === 'included')).toBe(true)
  await expect(page.getByRole('button', { name: '导出 JSONL' })).toBeEnabled()
})
