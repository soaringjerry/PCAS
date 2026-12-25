import { test, expect } from '@playwright/test'
import { evidence, fixtureURL, login } from './support/real'

test('real 3-tier supplier and multimodal model settings persist separate keys, redact secrets, and queue vector backfill', async ({ page }, info) => {
  const errors: string[] = []
  page.on('pageerror', e => errors.push(e.message))
  await login(page, '/settings?tab=models')

  // No legacy bottom fold remains on the pure 3-tier Models page.
  await expect(page.getByRole('button', { name: /旧版专项高级设置/ })).toHaveCount(0)

  // 1. Add a Tier-3 supplier for chat models (auto-detected as local for loopback fixtureURL).
  await page.getByRole('button', { name: '添加供应商' }).click()
  const accDialog = page.getByRole('dialog')
  await accDialog.getByLabel('供应商名称').fill('本地对话网关')
  await accDialog.getByLabel('供应商接口地址').fill(`${fixtureURL}/v1`)
  await accDialog.getByLabel('供应商 API Key').fill('fake-text-key')
  await accDialog.getByRole('button', { name: '保存供应商' }).click()
  await expect(accDialog.getByText(/已保存/)).toBeVisible()
  await accDialog.getByRole('button', { name: '稍后再加' }).click()
  await expect(accDialog).toHaveCount(0)

  // 2. Add a Tier-2 chat model under that supplier and a standalone embedding model (auto-promoted to Tier 3).
  const tier2 = page.getByRole('region', { name: '二级：我的模型库' })
  await tier2.getByRole('button', { name: '添加模型', exact: true }).click()
  const chatDialog = page.getByRole('dialog')
  await chatDialog.getByRole('button', { name: /本地对话网关/ }).click()
  await chatDialog.getByLabel('模型名称').fill('gpt-fixture-chat')
  await chatDialog.getByLabel('模型显示名称').fill('测试对话模型')
  await chatDialog.getByRole('button', { name: '加入模型库' }).click()
  await expect(chatDialog).toHaveCount(0)

  await tier2.getByRole('button', { name: '添加模型', exact: true }).click()
  const embedDialog = page.getByRole('dialog')
  await embedDialog.getByRole('button', { name: '独立配置（自定义 Key）' }).click()
  await embedDialog.getByRole('group', { name: '模型用途模态' }).getByRole('button', { name: '记忆向量' }).click()
  await embedDialog.getByLabel('模型名称').fill('text-embedding-fixture')
  await embedDialog.getByLabel('模型显示名称').fill('测试向量模型')
  await embedDialog.getByLabel('接口地址').fill(`${fixtureURL}/v1`)
  await embedDialog.getByLabel('API Key').fill('fake-vector-key')
  await embedDialog.getByRole('button', { name: '加入模型库' }).click()
  await expect(embedDialog).toHaveCount(0)

  // 3. Reload and confirm Tier-3 account and both Tier-2 models persist cleanly.
  await page.reload()
  await expect(page.getByRole('region', { name: '三级：供应商与订阅' })).toContainText('本地对话网关')
  await expect(page.getByRole('region', { name: '二级：我的模型库' })).toContainText('测试对话模型')
  await expect(page.getByRole('region', { name: '二级：我的模型库' })).toContainText('测试向量模型')

  // 4. Verify secrets are never serialized in /v1/models/accounts or /v1/models/pool.
  const accountsResp = await page.request.get('/v1/models/accounts')
  const poolResp = await page.request.get('/v1/models/pool')
  expect(accountsResp.ok()).toBeTruthy()
  expect(poolResp.ok()).toBeTruthy()
  for (const body of [await accountsResp.text(), await poolResp.text()]) {
    for (const secret of ['fake-text-key', 'fake-vector-key', 'api_key']) {
      expect(body).not.toContain(secret)
    }
  }

  // 5. Switch primary embedding via Tier-1 EmbeddingGuardSheet and trigger vector backfill.
  await page.getByRole('button', { name: '切换 / 迁移' }).click()
  const guardDialog = page.getByRole('dialog')
  await expect(guardDialog.getByText('向量模型请勿频繁更换')).toBeVisible()
  await guardDialog.getByRole('checkbox').check()
  await guardDialog.getByRole('button', { name: '确认更换主力向量模型' }).click()
  await expect(guardDialog.getByText(/已切换主力向量模型/)).toBeVisible()

  const queued = page.waitForResponse(r => r.url().endsWith('/v1/models/embeddings/rebuild') && r.request().method() === 'POST')
  await guardDialog.getByRole('button', { name: '补建缺失向量' }).click()
  const response = await queued
  expect(response.ok()).toBeTruthy()
  const count = (await response.json()).queued
  expect(count).toBeGreaterThanOrEqual(0)
  await expect(guardDialog.getByRole('status')).toBeVisible()
  expect(errors).toEqual([])
  await evidence(page, info)
})
