import { expect, test, type Page } from '@playwright/test'
import type { PersonaView } from '../src/domain/persona'
import type { State } from '../src/domain/types'
import { noSidewaysScroll } from './support/layout'

const builtAt = '2031-03-01T01:30:00Z'
const headline = '你常用小规模试做，给自己留出选择的余地。'
const excerpt = '先烤十二个。\n  留两个，明天再试口感。'
const claim = '我每周末都在试面包配方。'
const handover = '## 怎么跟他配合\n先给试做清单。'
const stats = { totalCount: 8, claims: 5, sources: 3, byConnector: { note: 5, gmail: 3 }, workItems: 0, undoCount: 0, locationStays: 0 }
const persona = {
  ready: true, stale: false, builtAt, model: 'test-model', stats,
  mirror: {
    headline,
    coreMotifs: [{ title: '给试错留空间', insight: '从配方到合作，都先用小样验证。', evidence: ['E7'] }],
    personaVsCore: { publicMask: '对外强调效率', innerCore: '独处时享受打磨', protectiveLogic: '小步验证让变化可控', evidence: ['E1'] },
    statedVsRevealed: [
      { kind: 'implicit_love', title: '周末烘焙', statedSide: '只是随手做做', revealedSide: '每周测试配方', psychologicalRead: '享受手艺的积累', evidence: ['E1'] },
      { kind: 'resistance_gap', title: '市集报名', statedSide: '想去出摊', revealedSide: '还没报名', psychologicalRead: '担心一次投入过多', evidence: ['E7'] },
    ],
    relationalGravity: { statedIdeal: '彼此独立', actualAttraction: '愿意一起试做的伙伴', boundaryRules: '保留独处时间', keyPeoplePatterns: '老搭档负责试吃', evidence: ['E7'] },
    recentArc: { rising: ['面包配方'], cooling: ['周末市集'], currentMoodAndMomentum: '从观望转向实践', evidence: ['E1'] },
    workingAdviceForTeam: ['列出最小试做量', '说明成本', '留出反馈时间'],
  },
  evidence: [
    { alias: 'E7', ref: { id: 'recipe', version: 3, kind: 'source' }, kind: 'source', title: '试做邮件', connector: 'gmail', at: builtAt, excerpt, current: true },
    { alias: 'E1', ref: { id: 'bake', version: 1, kind: 'claim' }, kind: 'claim', title: '周末计划', connector: 'note', at: builtAt, excerpt: claim, current: true },
  ],
} satisfies PersonaView

async function library(page: Page, view: unknown, body = handover) {
  const state: State = {
    version: 1, revision: 1, budgetUsage: 0, memoryTotal: 0, notices: [],
    settings: { timezone: 'Asia/Shanghai', dailyBudget: 20, autoAccept: false, wakeIdeas: true, followUps: true, dailyReviewAt: '21:00' },
    projects: [], tasks: [], ideas: [], docs: [], runs: [], candidates: [], memories: [], sources: [],
    jobs: [], activity: [], excludedMemories: {}, agents: [], samples: [],
  }
  const routes: Record<string, unknown> = {
    '/v1/workspace': state,
    '/v1/workspace/persona': view,
    '/v1/workspace/handover': { body, builtAt, stale: false },
    '/v1/workspace/memory-groups': { items: [] },
    '/v1/workspace/memory-facets': { groups: [], people: [], places: [] },
    '/v1/workspace/memories': { items: [], total: 0, next: '' },
    '/v1/workspace/memories/bake': { id: 'bake', text: claim, kind: 'fact', epistemic: 'confirmed', visibleTo: [], exposure: 1, lastUsedAt: builtAt, versions: [], sources: [] },
    '/v1/memory/sources/recipe': {
      source: { id: 'recipe', version: 3, title: '试做邮件全文', text: '给搭档：' + excerpt, recorded_at: builtAt, representation: 'original' },
      derived: [], processing: [],
    },
  }
  await page.route('**/v1/**', (route) => {
    const path = new URL(route.request().url()).pathname
    if (path === '/v1/workspace/roles' || path === '/v1/workspace/situation') return route.fulfill({ status: 404, json: {} })
    return route.fulfill({ json: routes[path] ?? {} })
  })
  return page.getByRole('region', { name: '我的记忆总结' })
}

test.afterEach(async ({ page }) => {
  expect(await page.pageErrors()).toEqual([])
})

test('the grounded profile opens first and its citations open the exact source version or memory', async ({ page }) => {
  const card = await library(page, persona)
  await page.goto('/library')
  await expect(card.getByRole('radio', { name: '深层画像' })).toBeChecked()
  for (const name of ['反复出现的驱动力', '外显气场与内在底色', '言行反差与真实投入', '重要关系与相处边界', '近期重心与变化']) {
    await expect(card.getByRole('heading', { name, exact: true })).toBeVisible()
  }
  for (const detail of [
    headline, '09:30', '5 条记忆 · 3 份来源 · 2 个渠道', '给试错留空间', '从配方到合作，都先用小样验证。',
    '对外强调效率', '独处时享受打磨', '小步验证让变化可控', '藏不住的偏爱', '卡住的一步',
    '只是随手做做', '每周测试配方', '享受手艺的积累', '彼此独立', '愿意一起试做的伙伴', '保留独处时间',
    '从观望转向实践', '升温面包配方', '降温周末市集',
  ]) await expect(card).toContainText(detail)
  await card.getByRole('button', { name: /双脑协作建议/ }).click()
  await expect(card).toContainText('列出最小试做量')
  await card.getByRole('radio', { name: '交接底本' }).click()
  await expect(card.getByRole('heading', { name: '怎么跟他配合' })).toBeVisible()
  await expect(card).toContainText('先给试做清单。')
  await expect(card).not.toContainText(headline)
  await card.getByRole('radio', { name: '深层画像' }).click()

  await page.setViewportSize({ width: 390, height: 844 })
  await expect(card).toContainText(headline)
  await noSidewaysScroll(page, 'profile')
  const drawer = page.getByRole('dialog')
  await card.getByRole('button', { name: 'E7', exact: true }).first().click()
  await expect(drawer).toContainText('试做邮件')
  await expect(drawer).toContainText('gmail')
  await expect(drawer).toContainText('09:30')
  expect(await drawer.locator('blockquote').textContent()).toBe(excerpt)
  await noSidewaysScroll(page, 'citation')
  const source = page.waitForRequest('**/v1/memory/sources/recipe?version=3')
  await drawer.getByRole('button', { name: '打开来源' }).click()
  await source
  await expect(drawer).toContainText('试做邮件全文')
  await page.keyboard.press('Escape')
  await card.getByRole('button', { name: '查看原文依据' }).click()
  await expect(drawer.locator('blockquote')).toHaveCount(2)
  await page.keyboard.press('Escape')
  await card.getByRole('button', { name: 'E1', exact: true }).first().click()
  await expect(drawer.locator('blockquote')).toHaveText(claim)
  await drawer.getByRole('button', { name: '打开记忆' }).click()
  await expect(drawer.getByRole('textbox', { name: '内容' })).toHaveValue(claim)
})

test('refresh keeps the current profile visible until the POST returns its replacement', async ({ page }) => {
  const card = await library(page, persona)
  const gate = Promise.withResolvers<void>()
  await page.route('**/v1/workspace/persona/refresh', async (route) => {
    expect(route.request().method()).toBe('POST')
    await gate.promise
    await route.fulfill({ json: { ...persona, mirror: { ...persona.mirror, headline: '你开始和老搭档分工。' } } })
  })
  await page.goto('/library')
  await card.getByRole('button', { name: '立即重算' }).click()
  await expect(card.getByRole('button', { name: '生成中…' })).toBeDisabled()
  await expect(card).toContainText(headline)
  gate.resolve()
  await expect(card).toContainText('你开始和老搭档分工。')
  await expect(card).not.toContainText(headline)
})

test('cold start works without a handover and safely renders a sparse profile', async ({ page }) => {
  const card = await library(page, { ready: false, stats: { totalCount: 1 } }, '')
  await page.route('**/v1/workspace/persona/refresh', (route) => {
    expect(route.request().method()).toBe('POST')
    return route.fulfill({ json: {
      ready: true, builtAt: 'invalid', evidence: [null, {}], stats: { byConnector: null },
      mirror: { headline, coreMotifs: [null, { title: '试做' }], statedVsRevealed: {}, recentArc: { rising: [null, 'long'.repeat(25)] }, workingAdviceForTeam: null },
    } })
  })
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/library')
  await card.getByRole('button', { name: '生成深层画像' }).click()
  await expect(card).toContainText(headline)
  await expect(card).not.toContainText('外显气场')
  await expect(card).not.toContainText('言行反差')
  await noSidewaysScroll(page)
  expect(await card.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
})

test('a stale profile falls back to the handover and explains refresh refusals', async ({ page }) => {
  const card = await library(page, { ready: false, stale: true, stats, builtAt })
  let status = 409
  await page.route('**/v1/workspace/persona/refresh', (route) => route.fulfill({ status, json: {} }))
  await page.goto('/library')
  await expect(card.getByRole('radio', { name: '交接底本' })).toBeChecked()
  await card.getByRole('radio', { name: '深层画像' }).click()
  await expect(card).toContainText('记忆已变化')
  for (const [code, message] of [[409, '画像正在生成中'], [429, '画像生成已达频率上限'], [503, '暂无可用模型']] as const) {
    status = code
    await card.getByRole('button', { name: '立即重算' }).click()
    await expect(page.getByText(message)).toBeVisible()
  }
})

test('only the current memory tab reads the profile and a failed read leaves the handover usable', async ({ page }) => {
  const card = await library(page, {})
  let reads = 0
  await page.route('**/v1/workspace/persona', (route) => {
    reads++
    return route.fulfill({ status: 404, json: { error: 'not_found' } })
  })
  await page.goto('/library?tab=sources')
  await expect(page.getByRole('radio', { name: '来源' })).toBeChecked()
  expect(reads).toBe(0)
  const failed = page.waitForResponse('**/v1/workspace/persona')
  await page.getByRole('radio', { name: /^记忆/ }).click()
  await failed
  await expect(card).toContainText('先给试做清单。')
  await expect(card.getByRole('radio', { name: '深层画像' })).toHaveCount(0)
})

test('an empty legacy response and an empty handover leave the memory list uncluttered', async ({ page }) => {
  const card = await library(page, {}, '')
  const reads = ['handover', 'persona'].map((path) => page.waitForResponse('**/v1/workspace/' + path))
  await page.goto('/library')
  await Promise.all(reads)
  await expect(page.getByRole('textbox', { name: '搜索记忆' })).toBeVisible()
  await expect(card).toHaveCount(0)
})
