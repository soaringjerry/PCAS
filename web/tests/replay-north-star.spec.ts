import { expect, test } from '@playwright/test'
import { roundReplay } from './support/observe-replay'
import { CALL_ID, cacheReport, mockApi, payload, USAGE_ID, usageCall } from './support/observe-trace'

test('Observe v4 defaults to North Star flow, toggles cleanly to star map, and fits 390px mobile', async ({ page }) => {
  await mockApi(page, (p, route, url) => {
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}`) return route.fulfill({ json: usageCall })
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}/trace`) {
      return route.fulfill({ json: { call: usageCall, invocation: null, chain: [], planGroups: [], turn: null, run: null, actions: [] } })
    }
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}/replay`) return route.fulfill({ json: roundReplay() })
    if (p === `/v1/workspace/model-calls/${CALL_ID}/payload`) return route.fulfill({ json: payload })
    if (p === `/v1/workspace/model-calls/${CALL_ID}/cache-xray`) {
      return route.fulfill({ json: cacheReport(url.searchParams.get('compareTo')) })
    }
    return undefined
  })
  await page.goto(`/observe/trace/${USAGE_ID}?tab=replay`)

  const stage = page.getByRole('region', { name: /慢动作回放/ })
  await expect(stage).toBeVisible()

  // Default mode is North Star Architecture Flow
  const flowBtn = stage.getByRole('button', { name: '架构流', exact: true })
  const mapBtn = stage.getByRole('button', { name: '星图', exact: true })
  await expect(flowBtn).toHaveAttribute('aria-pressed', 'true')
  await expect(mapBtn).toHaveAttribute('aria-pressed', 'false')

  const flow = stage.getByRole('region', { name: '记忆检索与多轮推理北极星视图' })
  await expect(flow).toBeVisible()
  await expect(flow.getByText('混合检索（向量 + 全文）')).toBeVisible()
  await expect(flow.getByText('联想 Core')).toBeVisible()
  await expect(flow.getByText('仅限首轮')).toBeVisible()
  await expect(flow.getByText('首轮推理 Inference')).toBeVisible()
  await expect(flow.getByText('第 N 轮推理')).toBeVisible()
  await expect(flow.getByText('二次查询')).toBeVisible()
  await expect(flow.getByText('最终答案 Final Answer')).toBeVisible()
  expect(await flow.locator('.ns-wire path').count()).toBeGreaterThanOrEqual(10)

  // Clicking a retrieval chip opens ReplayInspector
  const chip = flow.locator('.ns-num-chip').first()
  await expect(chip).toBeVisible()
  await chip.click()
  await expect(stage.locator('.rp-inspector')).toBeVisible()
  await page.keyboard.press('Escape')

  // Switching to legacy star map works and switches back cleanly
  await mapBtn.click()
  await expect(mapBtn).toHaveAttribute('aria-pressed', 'true')
  await expect(stage.getByRole('group', { name: '记忆星图' })).toBeVisible()

  await flowBtn.click()
  await expect(flow).toBeVisible()

  // Mobile 390px zero horizontal overflow check
  await page.setViewportSize({ width: 390, height: 844 })
  await expect(flow).toBeVisible()
  const overflow = await flow.evaluate((el) => {
    const scroll = el.querySelector('.ns-scroll')
    return scroll ? scroll.scrollWidth - scroll.clientWidth : 0
  })
  expect(overflow).toBeLessThanOrEqual(1)
})
