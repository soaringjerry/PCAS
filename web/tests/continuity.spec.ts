import { test, expect, request } from '@playwright/test'
import { evidence } from './support/real'

test('generic connector persists, scoped webhook cannot read memory, archive upload queues parsing', async ({ page }, info) => {
  const errors: string[] = []
  page.on('pageerror', e => errors.push(e.message))
  await page.addInitScript(() => localStorage.setItem('pcas_dev_mode', '1'))
  await page.goto('/inputs')
  await page.getByLabel('访问令牌').fill(process.env.PCAS_TEST_API_TOKEN ?? 'pcas-browser-check-secret-123456789012')
  await page.getByRole('button', { name: '登录', exact: true }).click()
  // Add a Webhook connector via the Inputs connector modal.
  await page.getByRole('button', { name: '添加连接器' }).click()
  const modal = page.getByRole('dialog', { name: '新增持续接入通道' })
  await modal.getByRole('button', { name: '接入方式' }).click()
  await page.getByRole('option', { name: '外部应用推送（Webhook）' }).click()
  const name = `聊天连接-${Date.now()}`
  await modal.getByLabel('通道名称').fill(name)
  const response = page.waitForResponse(r => r.url().endsWith('/v1/connectors') && r.request().method() === 'POST')
  await modal.getByRole('button', { name: '添加' }).click()
  const configured = await (await response).json() as { connection: { id: string }; webhook_token: string }
  await expect(page.getByText(name, { exact: true })).toBeVisible()
  const external = await request.newContext({ baseURL: process.env.PCAS_TEST_BASE_URL ?? 'http://127.0.0.1:18090', extraHTTPHeaders: { Authorization: `Bearer ${configured.webhook_token}` } })
  const imported = await external.post(`/v1/connectors/${configured.connection.id}/records`, { data: { records: [{ id: 'chat-1', text: '我只是考虑去书店，还没有决定时间。', role: 'user', conversation_id: 'visit' }] } })
  expect(imported.status()).toBe(200)
  expect((await external.get('/v1/workspace')).status()).toBe(401)
  await external.dispose()
  await page.getByRole('button', { name: '已保存，隐藏密钥' }).click()
  await page.reload()
  await expect(page.getByText(name, { exact: true })).toBeVisible()
  await page.getByRole('button', { name: '导入文件' }).click()
  const archiveResponse = page.waitForResponse(r => r.url().endsWith('/v1/connectors/archive') && r.request().method() === 'POST')
  await page.locator('.in-card-featured input[type="file"]').first().setInputFiles({ name: 'chat.json', mimeType: 'application/json', buffer: Buffer.from(JSON.stringify({ records: [{ id: 'archive-1', text: '保留我的原始表达。', role: 'user' }] })) })
  expect((await archiveResponse).status()).toBe(202)
  await expect(page.getByRole('status').filter({ hasText: /原文已保存|原始归档已保留/ })).toBeVisible()
  expect(errors).toEqual([])
  await evidence(page, info)
})
