import { expect, test, type Page } from '@playwright/test'
import type { SelfSettings, SelfStateCard, SkinSelection } from '../src/domain/self'
import type { State } from '../src/domain/types'
import { noSidewaysScroll } from './support/layout'

const projectId = '11111111-1111-4111-8111-111111111111'
const now = '2031-01-10T10:00:00.000Z'
const question = '周五的讨论需要改到下周吗？'
const shareLine = '有一份新的公开观星指南。'
const sourceUrl = 'https://example.org/guide'
const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true })

async function workspace(page: Page) {
  const state: State = {
    version: 1, revision: 1, budgetUsage: 0, memoryTotal: 0, notices: [],
    settings: { timezone: 'UTC', dailyBudget: 20, autoAccept: false, wakeIdeas: true, followUps: true, dailyReviewAt: '21:00' },
    projects: [{ id: projectId, name: '资料整理', goal: '整理图表', status: 'active', createdAt: now, updatedAt: now }],
    tasks: [], ideas: [], docs: [], runs: [], candidates: [], memories: [], sources: [],
    jobs: [], activity: [], excludedMemories: {}, agents: [], samples: [],
  }
  const skins = [
    { id: 'default-minimal', name: '克制默认皮肤', companionName: '助手', builtIn: true, accentColor: '#2563eb', worldlinePresets: [] },
    { id: 'paper', name: '纸页', companionName: '书签', builtIn: false, accentColor: '#047857', avatar: 'cover.png',
      worldlinePresets: [{ key: 'reading', label: '研读线', title: '研读', accentColor: '#047857', personaNote: '留意出处。' }] },
  ].map((pack) => ({ ...pack, version: 1, companionTitle: '日常陪伴', description: '简洁清晰。' }))
  let selection: SkinSelection = { skinId: skins[0].id, worldlineSkins: {} }
  let settings: SelfSettings = {
    moodTailEnabled: false, dreamEnabled: true, dreamHour: 3, curiosityEnabled: false,
    curiosityDailyBudget: 0.05, curiosityMaxRuns: 2, activeSkinId: selection.skinId, worldlineSkins: {},
  }
  let card: SelfStateCard = {
    mood: '平静', recentSpark: '用图表整理材料', concerns: [{ text: '周五的安排', projectId }],
    activeOpinions: [{ topic: '排期', stance: '留出余量' }], bucketSummary: '最近在整理资料', bucketFrozenAt: now, updatedAt: now,
  }
  const memories = [
    { kind: 'shared_experience', text: '一起整理了书目' },
    { kind: 'feedback_taste', text: '修改了开场白', draftExcerpt: '谨此通知', ownerRevision: '提醒一下', lesson: '开门见山' },
    { kind: 'independent_view', text: '我倾向保留原文' },
    { kind: 'dream_journal', text: '我重新核对了安排' },
    { kind: 'curiosity_note', text: '我读了观星指南', sanitized: true, sourceTitle: '指南原文', sourceUrl },
    { kind: 'curiosity_note', text: '链接已隔离', sanitized: true, sourceTitle: '不安全来源', sourceUrl: 'javascript:void(0)' },
  ].map((m, i) => ({ id: String(i), version: 1, sanitized: false, createdAt: now, updatedAt: now, ...m }))
  let entries = memories
  let resolved = false
  let liked = false
  let reviews = 0
  let runs = 0
  let head = 2
  const writes: { path: string; method: string; body: unknown }[] = []
  const queries: URLSearchParams[] = []
  await page.clock.setFixedTime(new Date(now))
  await page.route('**/v1/**', (route) => {
    const request = route.request()
    const url = new URL(request.url())
    const path = url.pathname.replace(/^\/v1\/workspace/, '')
    const method = request.method()
    const body = method === 'GET' ? null : request.postDataJSON()
    if (method !== 'GET') writes.push({ path, method, body })
    const send = (json: unknown) => route.fulfill({ json })
    if (!path) return send(state)
    if (path === '/skins') return send({ skins, ...selection })
    if (path === '/skins/active' && method === 'PUT') {
      selection = body
      settings = { ...settings, activeSkinId: selection.skinId, worldlineSkins: selection.worldlineSkins }
      return send(selection)
    }
    if (path === '/skins/paper/assets/cover.png') return route.fulfill({
      contentType: 'image/png', body: Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=', 'base64'),
    })
    if (path === '/roles') {
      const activeSkin = skins.find((s) => s.id === selection.skinId)!
      const frontDoor = {
        key: 'secretary', executionMode: 'worldline', worldlineLabel: '日常陪伴线', name: activeSkin.companionName,
        isFrontDoor: true, category: 'core', title: '陪伴', badgeColor: activeSkin.accentColor, workspaceLabel: '大厅',
        avatarUrl: activeSkin.avatar && '/v1/workspace/skins/paper/assets/cover.png',
        responsibilities: [], guardrails: [], contextRecipe: [], standingRules: [], prompts: [], stats7d: {},
      }
      const project = {
        ...frontDoor, key: 'shop:' + projectId, category: 'shopkeeper', targetId: projectId, workspaceLabel: '资料整理',
        name: '项目别称', isFrontDoor: false, worldlineLabel: selection.worldlineSkins[projectId] === 'reading' ? '研读线' : '项目专职线',
      }
      const worker = { ...frontDoor, key: 'archivist', name: '档案检索', isFrontDoor: false, executionMode: 'silent_subthread', worldlineLabel: '' }
      return send({ frontDoor, activeSkin, core: [frontDoor, worker], shopkeepers: [project], areas: [] })
    }
    if (path === '/self/settings') {
      if (method === 'PUT') settings = body
      return send(settings)
    }
    if (path === '/self/state') {
      if (method === 'PUT') card = { ...card, ...body }
      return send(card)
    }
    if (path === '/versions/self_state/self') return send({ items: Array.from({ length: head }, (_, i) =>
      ({ version: head - i, actor: 'user', createdAt: now, added: 1, deleted: 0, changed: 1 })) })
    if (path === '/versions/self_state/self/diff') return send({ changes: [] })
    if (path === '/versions/self_state/self/restore') {
      card = { ...card, mood: '专注' }
      return send({ version: ++head })
    }
    if (path === '/self/memories') {
      if (method === 'POST') {
        const item = { ...memories[0], ...body, id: 'manual' }
        entries = [item, ...entries]
        return send(item)
      }
      queries.push(url.searchParams)
      const kind = url.searchParams.get('kind')
      return send({ items: entries.filter((m) => (!kind || m.kind === kind) && m.text.includes(url.searchParams.get('q') || '')) })
    }
    if (path === '/self/reset') {
      const withdrawn = entries.length
      entries = []
      card = { ...card, mood: body.mode === 'since' ? '放松' : '' }
      return send({ withdrawn, restoredVersion: body.mode === 'since' ? 1 : 0 })
    }
    if (path === '/self/dream/status') return send({
      latestReview: { reviewDate: '2031-01-09', status: 'done', diaryCount: reviews + 1, contradictionCount: 1 },
      reviews: [], settings, clarifications: [
        { id: 'old', question: '已处理', state: 'resolved' },
        ...(resolved ? [] : [{ id: 'check', question, earlierFact: '原定周五', todayStatement: '可能延期', state: 'open' }]),
      ],
    })
    if (path === '/self/dream/run') return send({ queued: ++reviews })
    if (path === '/self/dream/clarifications/check') {
      resolved = true
      return send(body)
    }
    if (path === '/self/curiosity/status') return send({
      enabled: settings.curiosityEnabled, dailyBudget: settings.curiosityDailyBudget, spentToday: 0.0123, runsToday: runs,
      maxRuns: settings.curiosityMaxRuns, recentRuns: [], pendingNudges: liked ? [] : [
        { id: 'guide', state: 'pending', title: '观星', sourceUrl, shareLine },
      ],
    })
    if (path === '/self/curiosity/run') return send({ queued: ++runs })
    if (path === '/self/curiosity/nudges/guide') {
      liked = true
      return send(body)
    }
    if (path === '/v1/desk/turns') return send({ conversationId: '', turns: [] })
    if (path === '/shops') return send({ areas: [], totalShops: 0 })
    return send({ items: [], total: 0 })
  })
  return { writes, queries }
}

test('skin selection binds a project preset and retains one speaker across workspaces', async ({ page }) => {
  const { writes } = await workspace(page)
  await page.goto('/settings?tab=team')
  await expect(page.getByText('克制默认皮肤')).toBeVisible()
  await page.getByRole('article').filter({ hasText: '纸页' }).getByRole('button', { name: '启用', exact: true }).click()
  await page.getByLabel('资料整理 世界线预设').selectOption('reading')
  await expect(page.getByLabel('资料整理 世界线预设')).toHaveValue('reading')
  expect(writes).toEqual([
    { method: 'PUT', path: '/skins/active', body: { skinId: 'paper', worldlineSkins: {} } },
    { method: 'PUT', path: '/skins/active', body: { skinId: 'paper', worldlineSkins: { [projectId]: 'reading' } } },
  ])
  await expect(page.getByText('档案检索')).toHaveCount(0)
  await page.getByRole('button', { name: /后台静默子线程/ }).click()
  await expect(page.getByText('档案检索')).toBeVisible()
  await page.getByRole('link', { name: '自我意识' }).click()
  await page.getByRole('switch', { name: /近期心境/ }).click()
  await expect(page.getByRole('switch', { name: /近期心境/ })).toBeChecked()
  expect(writes.at(-1)?.body).toMatchObject({ activeSkinId: 'paper', worldlineSkins: { [projectId]: 'reading' } })
  await page.goto('/')
  const speaker = page.locator('.sec-speaker-row')
  await expect(speaker).toContainText('书签')
  await expect(speaker).toContainText('日常陪伴线')
  await expect(speaker.locator('img')).toHaveAttribute('src', '/v1/workspace/skins/paper/assets/cover.png')
  await page.goto('/t/' + projectId)
  await expect(speaker).toContainText('研读线')
  await expect(speaker).toContainText('书签')
  await expect(speaker).not.toContainText('项目别称')
  await expect(page.getByText('快捷协助')).toBeVisible()
})

test('edit and restore the state card, filter memories and confirm a 48-hour rollback', async ({ page }) => {
  const { writes, queries } = await workspace(page)
  await page.goto('/settings?tab=self')
  await expect(page.getByText('平静')).toBeVisible()
  await expect(page.getByText('最近在整理资料')).toBeVisible()
  await button(page, '编辑小卡').click()
  await page.getByLabel('心情', { exact: true }).fill('期待')
  await button(page, '保存小卡').click()
  await expect(page.getByText('期待')).toBeVisible()
  expect(writes.at(-1)).toMatchObject({ path: '/self/state', method: 'PUT', body: {
    mood: '期待', concerns: [{ text: '周五的安排', projectId }], activeOpinions: [{ topic: '排期', stance: '留出余量' }],
  } })
  await button(page, '历史版本').click()
  const dialog = page.getByRole('dialog')
  await dialog.getByRole('button', { name: /第 1 版/ }).click()
  await button(page, '退回此版本').click()
  await expect(dialog.getByText('第 3 版 · 当前')).toBeVisible()
  await dialog.getByLabel('关闭').click()
  await expect(page.getByText('专注', { exact: true })).toBeVisible()
  const tail = page.getByRole('switch', { name: /每 6 小时/ })
  await tail.click()
  await expect(tail).toBeChecked()
  expect(writes.at(-1)).toMatchObject({ method: 'PUT', path: '/self/settings', body: { moodTailEnabled: true, dreamHour: 3 } })
  for (const [label, kind, text] of [
    ['共同经历', 'shared_experience', '一起整理了书目'], ['独立观点', 'independent_view', '我倾向保留原文'],
    ['夜间自省', 'dream_journal', '我重新核对了安排'], ['逛街见闻', 'curiosity_note', '我读了观星指南'],
    ['改稿口味', 'feedback_taste', '修改了开场白'],
  ]) {
    await button(page, label).click()
    await expect(page.getByText(text, { exact: true })).toBeVisible()
    expect(queries.at(-1)?.get('kind')).toBe(kind)
    if (kind === 'curiosity_note') {
      await expect(page.getByText('已净化')).toHaveCount(2)
      await expect(page.getByRole('link', { name: /指南原文/ })).toHaveAttribute('href', sourceUrl)
      await expect(page.getByRole('link', { name: /不安全来源/ })).toHaveCount(0)
    }
  }
  for (const text of ['起草', '谨此通知', '你改成了', '提醒一下', '学到的分寸', '开门见山']) {
    await expect(page.getByText(text, { exact: true })).toBeVisible()
  }
  await button(page, '全部').click()
  await expect(page.locator('.self-entries article')).toHaveCount(6)
  await page.getByRole('searchbox').fill('书目')
  await expect(page.locator('.self-entries article')).toHaveCount(1)
  await expect(page.getByText('一起整理了书目')).toBeVisible()
  await expect.poll(() => queries.at(-1)?.get('q')).toBe('书目')
  await button(page, '清空全部自我记忆').click()
  await expect(page.getByRole('alert')).toContainText('事实档案和外部资料完全不受影响')
  await button(page, '取消').click()
  await button(page, '撤回最近 2 天').click()
  expect(writes.filter((w) => w.path === '/self/reset')).toHaveLength(0)
  await button(page, '确认撤回').click()
  await expect(page.getByText('放松')).toBeVisible()
  expect(writes.at(-1)).toEqual({ method: 'POST', path: '/self/reset', body: { mode: 'since', since: '2031-01-08T10:00:00.000Z' } })
  await expect(page.getByText('暂无匹配的记忆。')).toBeVisible()
  await button(page, '手动添加记忆').click()
  await page.getByLabel('第一人称记忆', { exact: true }).fill('我记下了会议安排')
  await button(page, '保存记忆').click()
  await expect(page.getByText('我记下了会议安排')).toBeVisible()
  await button(page, '清空全部自我记忆').click()
  await button(page, '确认清空').click()
  await expect(page.getByText('暂无匹配的记忆。')).toBeVisible()
  await expect(page.getByText('我记下了会议安排')).toHaveCount(0)
  expect(writes.at(-1)).toEqual({ method: 'POST', path: '/self/reset', body: { mode: 'all' } })
})

test('review, resolve a contradiction, and run a topic within a cent budget', async ({ page }) => {
  const { writes } = await workspace(page)
  await page.goto('/settings?tab=self')
  await page.getByLabel('复盘时间', { exact: true }).selectOption('23')
  await expect(page.getByLabel('复盘时间', { exact: true })).toHaveValue('23')
  await button(page, '现在跑一次复盘').click()
  await expect(page.getByText('日记 2 条 · 矛盾 1 处')).toBeVisible()
  await expect(page.getByText('原定周五')).toBeVisible()
  await expect(page.getByText('可能延期')).toBeVisible()
  await button(page, '已确认').click()
  await expect(page.getByText(question)).toHaveCount(0)
  await page.getByRole('switch', { name: '启用好奇心' }).click()
  await page.getByLabel('每日额度（美元）').fill('0.18')
  await page.getByLabel('每日最多次数').fill('4')
  await button(page, '保存额度与次数').click()
  await expect(page.getByText('今日已花 $0.0123 / 额度 $0.18')).toBeVisible()
  await page.getByLabel('探索主题').fill(' 星图 ')
  await button(page, '只读逛一次').click()
  await expect(page.getByText('今日已逛 1 / 4 次')).toBeVisible()
  expect(writes).toContainEqual({ method: 'POST', path: '/self/dream/run', body: {} })
  expect(writes).toContainEqual({ method: 'POST', path: '/self/dream/clarifications/check', body: { state: 'resolved' } })
  expect(writes).toContainEqual(expect.objectContaining({ method: 'PUT', path: '/self/settings', body: expect.objectContaining({
    dreamHour: 23, curiosityDailyBudget: 0.18, curiosityEnabled: true, curiosityMaxRuns: 4,
  }) }))
  expect(writes.at(-1)).toEqual({ method: 'POST', path: '/self/curiosity/run', body: { topic: '星图' } })
})

test('home keeps both prompts quiet and clears them after feedback', async ({ page }) => {
  const { writes } = await workspace(page)
  await page.goto('/')
  const strip = page.getByRole('region', { name: '待确认与见闻' })
  await expect(strip).toContainText(question)
  await expect(strip).toContainText(shareLine)
  await expect(strip.getByRole('link')).toHaveAttribute('rel', 'noopener noreferrer')
  await expect(strip.getByRole('link')).toHaveAttribute('href', sourceUrl)
  await button(page, '去跟她细聊').click()
  await expect(page.getByLabel('跟秘书说')).toHaveValue(/周五的讨论/)
  await button(page, '喜欢').click()
  await expect(strip).not.toContainText(shareLine)
  await button(page, '确认过啦').click()
  await expect(strip).toHaveCount(0)
  expect(writes).toEqual([
    { method: 'POST', path: '/self/curiosity/nudges/guide', body: { state: 'liked' } },
    { method: 'POST', path: '/self/dream/clarifications/check', body: { state: 'resolved' } },
  ])
})

test('phone fits project presets, silent threads, memory cards and confirmation controls', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  await workspace(page)
  await page.goto('/settings?tab=team')
  await button(page, '启用').click()
  await expect(page.getByLabel('资料整理 世界线预设')).toBeVisible()
  await page.getByRole('button', { name: /后台静默子线程/ }).click()
  await expect(page.getByText('档案检索')).toBeVisible()
  await noSidewaysScroll(page, '皮肤与世界线')
  await page.getByRole('link', { name: '自我意识' }).click()
  await expect(page.getByText(shareLine)).toBeVisible()
  await button(page, '编辑小卡').click()
  await button(page, '撤回最近 2 天').click()
  await expect(button(page, '确认撤回')).toBeVisible()
  await noSidewaysScroll(page, '自我意识')
  expect(await page.pageErrors()).toEqual([])
})

test('flat review and nudge responses keep only pending items on Home and show recent ones in settings', async ({ page }) => {
  await workspace(page)
  await page.route('**/self/dream/status', (route) => route.fulfill({ json: {
    reviewDate: '2031-01-09', status: 'skipped', errorCode: '', dailySummary: '',
    clarifications: ['第一处', '第二处'].map((question, i) => ({ id: String(i), question, state: 'open' })),
  } }))
  await page.route('**/self/curiosity/status', (route) => route.fulfill({ json: {
    enabled: false, dailyBudget: 0.05, maxRuns: 2, runsToday: 0, spentToday: 0, status: '', errorCode: '',
    nudges: ['shown', 'pending', 'pending'].map((state, i) => ({
      id: String(i), state, title: '资料', shareLine: '见闻 ' + i, sourceUrl: 'javascript:void(0)', relevance: 0.8,
    })),
  } }))
  await page.goto('/')
  const strip = page.getByRole('region', { name: '待确认与见闻' })
  await expect(strip).toContainText('第一处')
  await expect(strip).toContainText('见闻 1')
  await expect(strip).not.toContainText('第二处')
  await expect(strip).not.toContainText('见闻 2')
  await expect(strip.getByRole('link')).toHaveCount(0)
  await page.goto('/settings?tab=self')
  await expect(page.getByText('已跳过')).toBeVisible()
  await expect(page.getByText('见闻 0')).toBeVisible()
  await expect(button(page, '只读逛一次')).toBeDisabled()
})

test('missing optional feeds leave home and legacy playbooks usable', async ({ page }) => {
  await workspace(page)
  await page.route('**/self/dream/status', (route) => route.fulfill({ status: 404, json: {} }))
  await page.route('**/self/curiosity/status', (route) => route.fulfill({ status: 204 }))
  await page.route('**/workspace/skins', (route) => route.abort())
  await page.goto('/')
  await expect(page.getByLabel('跟秘书说')).toBeVisible()
  await expect(page.getByRole('region', { name: '待确认与见闻' })).toHaveCount(0)
  expect(await page.pageErrors()).toEqual([])
  await page.goto('/settings?tab=team')
  await expect(button(page, '岗位说明书').first()).toBeVisible()
  expect(await page.pageErrors()).toEqual([])
})

test('a worldline presents the background trace only when expanded', async ({ page }) => {
  await workspace(page)
  await page.addInitScript(() => {
    localStorage.setItem('pcas.secretary.desk', JSON.stringify({ conversationId: 'desk', unanswered: [] }))
  })
  await page.route('**/v1/desk/turns?*', (route) => route.fulfill({ json: {
    conversationId: 'desk',
    turns: [{
      id: 'turn', text: '核对一下资料', reply: '已经核对。', createdAt: now, receipts: [], cards: [], ask: null,
      teamSummary: '检索了两份资料', teamSteps: [{ round: 1, summary: '核对原文', roleName: '检索线程' }],
    }],
  } }))
  await page.goto('/')
  await expect(page.getByText('已经核对。')).toBeVisible()
  const summary = page.getByText('查看后台处理经过')
  await expect(summary).toBeVisible()
  await expect(page.getByText('检索了两份资料')).toBeHidden()
  await summary.click()
  await expect(page.getByText('检索了两份资料')).toBeVisible()
  await expect(page.getByText('核对原文')).toBeVisible()
})
