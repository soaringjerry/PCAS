import { expect, test } from '@playwright/test'
import type { State } from '../src/domain/types'

test('voice memo button in Secretary records audio and transcribes directly into the current input', async ({ page }) => {
  await page.addInitScript(() => {
    const fakeStream = { getTracks: () => [{ stop: () => undefined }] }
    Object.defineProperty(navigator, 'mediaDevices', {
      configurable: true,
      value: { getUserMedia: async () => fakeStream },
    })
    class FakeRecorder {
      state = 'inactive'
      mimeType = 'audio/webm'
      ondataavailable: ((e: { data: Blob }) => void) | null = null
      onstop: (() => void) | null = null
      start() {
        this.state = 'recording'
      }
      stop() {
        this.state = 'inactive'
        this.ondataavailable?.({ data: new Blob(['fake-audio'], { type: 'audio/webm' }) })
        this.onstop?.()
      }
    }
    ;(window as unknown as { MediaRecorder: unknown }).MediaRecorder = FakeRecorder
  })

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

  let signalLogged = false
  await page.route('**/v1/**', async (route) => {
    const p = new URL(route.request().url()).pathname
    if (p === '/v1/workspace') return route.fulfill({ json: state })
    if (p === '/v1/workspace/schedule') return route.fulfill({ json: { from: '2026-12-09', to: '2026-12-12', timezone: 'Asia/Shanghai', days: [], overdue: [], unclear: [], conflicts: [] } })
    if (p === '/v1/workspace/in-progress') return route.fulfill({ json: { items: [], total: 0, remaining: 0 } })
    if (p === '/v1/workspace/suggestions') return route.fulfill({ json: { items: [] } })
    if (p === '/v1/workspace/shops') return route.fulfill({ json: { areas: [], totalShops: 0 } })
    if (p === '/v1/workspace/roles' || p === '/v1/workspace/situation') return route.fulfill({ status: 404, json: {} })
    if (p === '/v1/signals') {
      signalLogged = true
      return route.fulfill({ json: { ok: true } })
    }
    if (p === '/v1/workspace/transcribe') {
      return route.fulfill({ json: { text: '明天上午十点准备演示文稿' } })
    }
    return route.fulfill({ json: {} })
  })

  await page.goto('/')
  await page.getByRole('button', { name: '语音输入' }).click()
  await expect(page.getByRole('button', { name: '停止录音' })).toBeVisible()
  await page.getByRole('button', { name: '停止录音' }).click()

  await expect(page.getByRole('textbox', { name: '跟秘书说' })).toHaveValue('明天上午十点准备演示文稿')
  expect(signalLogged).toBe(true)
})
