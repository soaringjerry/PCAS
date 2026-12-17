import { expect, test } from '@playwright/test'
import type { State } from '../src/domain/types'
import { noSidewaysScroll } from './support/layout'

test('owner compares handovers, merges a conflict and restores an older version', async ({ page }) => {
  const state: State = {
    version: 1, revision: 1, budgetUsage: 0, memoryTotal: 0, notices: [],
    settings: { timezone: 'UTC', dailyBudget: 20, autoAccept: false, wakeIdeas: true, followUps: true, dailyReviewAt: '21:00' },
    projects: [], tasks: [], ideas: [], docs: [], runs: [], candidates: [], memories: [], sources: [],
    jobs: [], activity: [], excludedMemories: {}, agents: [], samples: [],
  }
  const createdAt = '2031-01-01T00:00:00Z'
  const entry = { actor: 'secretary', reason: '更新说明', triggerQuote: '请标出重点', added: 1, changed: 1, deleted: 0, createdAt }
  const base = '/v1/workspace/versions/global_handover/self'
  let head = 2
  let open = true
  const writes: unknown[] = []
  await page.route('**/v1/**', async (route) => {
    const request = route.request()
    const path = new URL(request.url()).pathname
    const reply = (json: unknown) => route.fulfill({ json })
    if (path === '/v1/workspace') return reply(state)
    if (path === '/v1/workspace/handover') return reply({ body: '## 当前\n合成样例', builtAt: createdAt })
    if (path === '/v1/workspace/memory-facets') return reply({ groups: [], people: [], places: [] })
    if (path === '/v1/workspace/roles' || path === '/v1/workspace/situation') return route.fulfill({ status: 404, json: {} })
    if (path === base) return reply({ items: Array.from({ length: head }, (_, i) => ({ ...entry, version: head - i })) })
    if (path === base + '/diff') return reply({ changes: [{ kind: 'change', before: '初稿', after: '新稿' }] })
    if (path === '/v1/workspace/conflicts') return reply({ items: open ? [{
      id: 'candidate', fieldPath: 'body', baseText: '初稿', baseVersion: 1,
      currentCandidate: { ...entry, text: '当前说明' }, incomingCandidate: { ...entry, actor: 'user', text: '候选说明' },
    }] : [] })
    if (path.endsWith('/resolve') || path.endsWith('/restore')) {
      writes.push(request.postDataJSON())
      open = false
      return reply({ version: ++head })
    }
    return reply({ items: [], total: 0 })
  })
  await page.goto('/library')
  await page.getByRole('button', { name: /历史版本.*待处理/ }).click()
  const sheet = page.getByRole('dialog')
  await expect(sheet.getByText('当前说明')).toBeVisible()
  await expect(sheet.getByText('候选说明')).toBeVisible()
  await expect(sheet.getByText('因这句话修改「请标出重点」').first()).toBeVisible()
  await sheet.getByText('手动合并').click()
  await sheet.getByLabel('合并内容').fill('两份说明')
  await sheet.getByText('保存合并').click()
  await expect(sheet.getByText('第 3 版 · 当前')).toBeVisible()
  await sheet.getByRole('button', { name: /第 1 版/ }).click()
  await expect(sheet.getByRole('slider')).toHaveValue('1')
  await expect(sheet.locator('del')).toHaveText('初稿')
  await sheet.getByText('退回此版本').click()
  await expect(sheet.getByText('第 4 版 · 当前')).toBeVisible()
  expect(writes).toEqual([{ choice: 'custom', customText: '两份说明' }, { version: 1, reason: '退回第 1 版' }])
  await noSidewaysScroll(page)
  expect(await page.pageErrors()).toEqual([])
})
