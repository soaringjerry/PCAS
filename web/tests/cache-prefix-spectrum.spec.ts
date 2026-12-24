import { expect, test, type Page } from '@playwright/test'
import { cents, readRatio, spectrum } from '../src/components/observe/cache/spectrum'
import { normalizeCacheXRay } from '../src/components/observe/cache/types'
import { roundReplay } from './support/observe-replay'
import { CALL_ID, OLD_CALL, USAGE_ID, cacheReport, mockApi, payload, usageCall } from './support/observe-trace'

async function trace(page: Page, patch: Record<string, unknown> = {}) {
  await mockApi(page, (path, route, url) => {
    const report = { ...cacheReport(url.searchParams.get('compareTo')), ...patch }
    switch (path) {
      case `/v1/workspace/usage/calls/${USAGE_ID}`: return route.fulfill({ json: usageCall })
      case `/v1/workspace/usage/calls/${USAGE_ID}/trace`:
        return route.fulfill({ json: {
          call: usageCall, invocation: { ...payload, id: CALL_ID, gaps: [] },
          chain: [], planGroups: [], turn: null, run: null, actions: [],
        } })
      case `/v1/workspace/usage/calls/${USAGE_ID}/replay`:
        return route.fulfill({ json: { ...roundReplay(), cacheXRay: report } })
      case `/v1/workspace/model-calls/${CALL_ID}/payload`: return route.fulfill({ json: payload })
      case `/v1/workspace/model-calls/${CALL_ID}/cache-xray`: return route.fulfill({ json: report })
    }
  })
  await page.goto(`/observe/trace/${USAGE_ID}`)
  return page.getByRole('region', { name: '缓存 X 光', exact: true })
}

test('prompt byte coordinates distinguish UTF-8 boundaries from the raw differing byte and a hash change', () => {
  const sample = cacheReport(null)
  const report = normalizeCacheXRay({ ...sample, rawMismatchByte: 7344 })!
  expect(spectrum(report).fracture).toBe(7344)
  expect(spectrum(report).text?.byteOffset).toBe(7342)
  expect(spectrum(report).at(7000)?.bp).toBe('bp3')
  expect(spectrum({ ...report, toolsEqual: false }).fracture).toBeNull()
  expect(spectrum({ ...report, baseline: null }).fracture).toBeNull()
  expect(spectrum({ ...report, status: 'payload_unavailable' }).fracture).toBeNull()
  expect(readRatio(report.rounds[0])).toBe(0.7)
  const legacy = normalizeCacheXRay({ rounds: [{ index: 2, inputTokens: 100, cachedInputTokens: 70, cacheWriteTokens: 20, movingBreakpoint: true }] })!
  expect(legacy.rounds[0]).toMatchObject({ round: 2, uncachedTokens: 10, movingBreakpoint: true })
  expect(readRatio(legacy.rounds[0])).toBe(0.7)
  expect(cents(0.000001)).toBe('<0.01¢')
  expect(cents(null)).toBe('未估算')
  expect(cents(0)).toBe('0.00¢')
})

test('assembly compares historical baselines, inspects a byte, and reveals cost and usage per round', async ({ page }) => {
  const cache = await trace(page)
  await expect(cache).toContainText('0.42¢')
  await expect(cache.getByRole('meter')).toHaveAttribute('aria-valuenow', '73')
  await expect(cache).toContainText('共同前缀 7,342 B')
  const probe = cache.getByRole('slider')
  await probe.press('Home')
  await probe.press('ArrowRight')
  await expect(probe).toHaveAttribute('aria-valuetext', /BP1 .* 1 B$/)
  await probe.press('End')
  await expect(probe).toHaveAttribute('aria-valuetext', /Tail .* 10,000 B$/)
  const diff = cache.getByRole('region', { name: '首个分叉位置差异' })
  await expect(diff).toBeHidden()
  await cache.getByRole('button', { name: /缓存断点.*7342/ }).click()
  await expect(diff).toBeVisible()
  await expect(diff).toContainText('212:17')
  await expect(diff).toContainText('08:58')
  await expect(diff).toContainText('09:00')
  await cache.getByRole('button', { name: '2 轮用量' }).click()
  await expect(cache.getByRole('table')).toContainText('94.7%')
  await cache.getByRole('combobox').selectOption(OLD_CALL)
  await expect(cache).toContainText('和更早一次相比')
  await cache.getByRole('button', { name: '切回自动' }).click()
  await expect(cache).toContainText('时间戳变了')
})

test('missing comparison does not invent a zero-cost estimate or a fracture', async ({ page }) => {
  const cache = await trace(page, {
    baseline: null, status: 'no_baseline', verdict: { hitRatio: 0.5, wastedUsd: null }, causes: [], divergence: null,
  })
  await expect(cache).toContainText('未估算')
  await expect(cache).toContainText('无可比基线')
  await expect(cache.getByRole('button', { name: /缓存断点/ })).toHaveCount(0)
})

test('replay shows an exact compact cache cut and links back to assembly', async ({ page }) => {
  const cache = await trace(page)
  await expect(cache).toContainText('7,342 B')
  await page.getByRole('tab', { name: '回放' }).click()
  const replay = page.getByRole('region', { name: '回放缓存 X 光' })
  await expect(replay).toContainText('BP3 · 7,342 B')
  await expect(replay).toContainText('0.42¢')
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: 900 })
    await expect(replay).toBeVisible()
    expect(await replay.evaluate(e => e.scrollWidth - e.clientWidth)).toBeLessThanOrEqual(1)
    expect(await replay.evaluate(e => e.getBoundingClientRect().height)).toBeLessThanOrEqual(width < 600 ? 76 : 66)
  }
  await replay.getByRole('button', { name: '在组装中查看缓存 X 光' }).click()
  await expect(cache).toBeVisible()
  await expect(cache).toContainText('第 212 行 17 列')
  await expect(cache.getByRole('region', { name: '首个分叉位置差异' })).toBeVisible()
})
