import { readFileSync } from 'node:fs'
import { expect, test, type Page, type Route } from '@playwright/test'
import type { State } from '../src/domain/types'
import { noSidewaysScroll } from './support/layout'

// Synthetic fixtures only: no real names, handles or records.
const NOW = '2031-03-04T09:00:00.000Z'
const USAGE_ID = 'usage-replay-1'
const CALL_ID = '44444444-4444-4444-8444-444444444441'
const PREV_CALL = '44444444-4444-4444-8444-444444444440'
const OLD_CALL = '44444444-4444-4444-8444-44444444443f'
const SECRET_LABEL = '保险箱条目原文-synthetic'

function baseState(): State {
  return {
    version: 1, revision: 3, budgetUsage: 0, memoryTotal: 3, notices: [],
    settings: { timezone: 'UTC', dailyBudget: 20, autoAccept: false, wakeIdeas: true, followUps: true, dailyReviewAt: '21:00' },
    projects: [], tasks: [], ideas: [], docs: [], runs: [], candidates: [], memories: [], sources: [],
    jobs: [], activity: [], excludedMemories: {}, agents: [], samples: [],
  }
}

function memory(id: string, text: string, drawer: 'public' | 'work' | 'private' | 'vault', score: number, manual = false) {
  return {
    id, text, kind: 'fact', epistemic: 'confirmed', recordVersion: 1, pinned: false, sources: [],
    versions: [{ at: NOW, by: 'user', text }], visibleTo: [], exposure: 1, lastUsedAt: NOW,
    privacyDrawer: drawer, sensitivityScore: score, privacyManual: manual,
  }
}

/** Returns the fulfil promise when it answered the call, undefined to fall through. */
type Handler = (path: string, route: Route, url: URL) => Promise<void> | undefined

/** One mock for every `/v1` call; `extra` answers first, unknown paths get an empty object. */
async function mockApi(page: Page, extra: Handler) {
  const state = baseState()
  await page.route('**/v1/**', async (route) => {
    const url = new URL(route.request().url())
    const p = url.pathname
    const handled = extra(p, route, url)
    if (handled !== undefined) return handled
    if (p === '/v1/workspace') return route.fulfill({ json: state })
    if (p === '/v1/workspace/roles' || p === '/v1/workspace/situation') return route.fulfill({ status: 404, json: { error: 'not_found' } })
    if (p === '/v1/workspace/commands') return route.fulfill({ json: { ...state, revision: state.revision + 1 } })
    return route.fulfill({ json: {} })
  })
}

// ---------- Observe v4 fixtures ----------

const usageCall = {
  id: USAGE_ID, callId: CALL_ID, hasPayload: true, at: NOW, purpose: 'secretary.answer', agentId: null, model: 'synthetic-model',
  inputTokens: 10000, cachedInputTokens: 7000, outputTokens: 200, cost: 0.02, turnId: null, runId: null, jobId: null, refs: [],
  tier: 'balanced', inputEstimated: false, outputEstimated: false, costEstimated: false, durationMs: 3800,
}

const payload = {
  callId: CALL_ID, executionId: 'exec-1', rootExecutionId: 'exec-1', usageId: USAGE_ID, function: 'secretary.answer', stage: 'answer',
  provider: 'synthetic', model: 'synthetic-model', promptName: 'secretary', instructionHash: 'h', schemaName: '', outcome: 'returned',
  errorCode: '', accountingState: 'settled', attempt: 1, attemptLimit: 1, createdAt: NOW, startedAt: NOW, finishedAt: NOW,
  durationMs: 3800, inputTokens: 10000, cachedInputTokens: 7000, outputTokens: 200, cost: 0.02, hasPayload: true, truncated: false,
  instructions: '示例系统说明', modelInput: '{"q":"下周的安排"}', rawOutput: '{"answer":"好的"}', errorDetail: '',
}

function replayBundle(title = '回放：下周安排') {
  return {
    schema: 'coyume.replay/v1', id: 'replay-1', createdAt: NOW, query: { text: '下周的安排？' },
    summary: { title, durationMs: 3800, model: 'synthetic-model' },
    stages: [
      { key: 'origin', label: '起点', startMs: 0, endMs: 600, summary: '收到问题' },
      { key: 'expand', label: '扩散', startMs: 600, endMs: 1400, summary: '沿图扩散' },
      { key: 'guard', label: '守门', startMs: 1400, endMs: 2200, summary: '隐私守门' },
      { key: 'sieve', label: '筛选', startMs: 2200, endMs: 3000, summary: 'JEV 筛选' },
      { key: 'assemble', label: '装配', startMs: 3000, endMs: 3800, summary: '装配提示词' },
    ],
    nodes: [
      { id: 'q', kind: 'query', label: '下周的安排', stage: 'origin', atMs: 100 },
      { id: 'e1', kind: 'entity', label: '组会', stage: 'expand', atMs: 700 },
      { id: 'e2', kind: 'memory', label: '周五交报告', stage: 'expand', atMs: 800, drawer: 'work', score: 0.35 },
      { id: 'v1', kind: 'memory', label: SECRET_LABEL, stage: 'expand', atMs: 900, drawer: 'vault', score: 0.95, attrs: { origin: 'synthetic' } },
      { id: 'd1', kind: 'memory', label: '旧的噪声', stage: 'expand', atMs: 1000 },
      { id: 'g1', kind: 'guard', label: '隐私守门', stage: 'guard', atMs: 1500 },
      { id: 's1', kind: 'self', label: '自我笔记', stage: 'guard', lane: 'self', atMs: 1600 },
      { id: 'a1', kind: 'prompt', label: '提示词', stage: 'assemble', atMs: 3200 },
    ],
    edges: [
      { id: 'x1', from: 'q', to: 'e1', stage: 'expand', atMs: 700 },
      { id: 'x2', from: 'q', to: 'e2', stage: 'expand', atMs: 800 },
      { id: 'x3', from: 'q', to: 'v1', stage: 'expand', atMs: 900, blocked: { reason: 'vault', label: '保险箱' } },
      { id: 'x4', from: 'q', to: 'd1', stage: 'expand', atMs: 1000 },
      { id: 'x5', from: 'e1', to: 'g1', stage: 'guard', atMs: 1500 },
      { id: 'x6', from: 's1', to: 'a1', stage: 'assemble', atMs: 3100, blocked: { reason: 'self_terminal', label: '自我笔记不进回答' } },
      { id: 'x7', from: 'e1', to: 'a1', stage: 'assemble', atMs: 3200 },
      { id: 'x8', from: 'e2', to: 'a1', stage: 'assemble', atMs: 3250 },
    ],
    events: [
      { atMs: 100, stage: 'origin', type: 'node', label: '收到问题', nodeId: 'q' },
      { atMs: 700, stage: 'expand', type: 'edge', label: '扩散到「组会」', edgeId: 'x1' },
      { atMs: 900, stage: 'expand', type: 'block', label: '保险箱拦截', edgeId: 'x3' },
      { atMs: 1600, stage: 'guard', type: 'node', label: '自我泳道记下一条笔记', nodeId: 's1' },
      { atMs: 2400, stage: 'sieve', type: 'jev', label: 'JEV 筛选：留 1，待定 1，弃 1' },
      { atMs: 3200, stage: 'assemble', type: 'assemble', label: '装配提示词' },
    ],
    assembly: {
      segments: [
        { id: 'b1', label: 'BP1 (System+Tools)', bp: 'bp1', bytes: 4000 },
        { id: 'b2', label: 'BP2 (Static)', bp: 'bp2', bytes: 3000 },
        { id: 'b3', label: 'BP3 (History)', bp: 'bp3', bytes: 2000 },
        { id: 't', label: 'Tail', bp: 'tail', bytes: 1000 },
      ],
      commonPrefixBytes: 7000,
    },
    privacyBlocks: [{ edgeId: 'x3', nodeId: 'v1', reason: 'vault', label: '保险箱' }],
    selfNotes: [{ id: 'n1', atMs: 1600, text: '自我泳道笔记不进入回答', terminal: true }],
    jevDecisions: [
      { nodeId: 'e1', verdict: 'keep', reason: '和问题直接相关' },
      { nodeId: 'e2', verdict: 'open', reason: '时间待确认' },
      { nodeId: 'd1', verdict: 'dropped', reason: '已过时' },
    ],
    cacheXRay: null,
    coverage: { complete: true },
  }
}

const head = Array.from({ length: 8 }, (_, i) => `历史第 ${i + 1} 行：相同的上下文`)
const tail = Array.from({ length: 6 }, (_, i) => `之后第 ${i + 1} 行：相同的结尾`)

function cacheReport(compareTo: string | null) {
  const manual = compareTo === OLD_CALL
  return {
    schema: 'pcas.cache-xray/v1', status: 'ok', baselineMode: manual ? 'manual' : 'previous_turn',
    current: { callId: CALL_ID, at: NOW, model: 'synthetic-model', inputTokens: 10000 },
    baseline: manual
      ? { callId: OLD_CALL, at: '2031-03-04T08:00:00Z', model: 'synthetic-model', label: '更早一次', inputTokens: 9000 }
      : { callId: PREV_CALL, at: '2031-03-04T08:58:00Z', model: 'synthetic-model', label: '上一轮', inputTokens: 9800 },
    candidates: [
      { callId: PREV_CALL, at: '2031-03-04T08:58:00Z', label: '上一轮', inputTokens: 9800 },
      { callId: OLD_CALL, at: '2031-03-04T08:00:00Z', label: '更早一次', inputTokens: 9000 },
    ],
    segments: {
      current: [
        { id: 'c1', bp: 'bp1', startByte: 0, endByte: 4000 },
        { id: 'c2', bp: 'bp2', startByte: 4000, endByte: 7000 },
        { id: 'c3', bp: 'bp3', startByte: 7000, endByte: 9500 },
        { id: 'c4', bp: 'tail', startByte: 9500, endByte: 10000 },
      ],
      baseline: [
        { id: 'p1', bp: 'bp1', startByte: 0, endByte: 4000 },
        { id: 'p2', bp: 'bp2', startByte: 4000, endByte: 7000 },
        { id: 'p3', bp: 'bp3', startByte: 7000, endByte: 9300 },
        { id: 'p4', bp: 'tail', startByte: 9300, endByte: 9800 },
      ],
    },
    commonPrefixBytes: 7342, rawMismatchByte: 7342, toolsEqual: true, instructionsEqual: true,
    breakpoints: [
      { id: 'bp1', label: 'BP1', byte: 4000, hit: true },
      { id: 'bp3', label: 'BP3', byte: 9500, hit: false },
    ],
    divergence: {
      byteOffset: 7342, charOffset: 6120, target: 'input', segmentId: 'c3', segmentLabel: 'BP3 (History)',
      line: 212, column: 17, sectionLine: 9,
      window: {
        prev: [...head, '当前时间：2031-03-04 08:58', ...tail].join('\n'),
        curr: [...head, '当前时间：2031-03-04 09:00', ...tail].join('\n'),
      },
    },
    causes: [{ code: 'volatile_timestamp', confidence: 0.9, label: '时间戳漂移', detail: '每轮都把当前时间写进历史段。', fixHint: '把时间戳挪到 Tail 段' }],
    verdict: {
      tone: 'warn', hitRatio: 0.73, savedUsd: 0.0123, wastedUsd: 0.0042, deltaUsd: -0.0042,
      text: manual ? '和更早一次相比，系统段之后全部重算' : '历史段第 9 行的时间戳变了，之后 2,658 B 全部重算',
    },
    rounds: [
      { round: 1, cachedReadTokens: 7000, cacheWriteTokens: 2000, uncachedTokens: 1000, costUsd: 0.012 },
      { round: 2, cachedReadTokens: 9000, cacheWriteTokens: 0, uncachedTokens: 500, costUsd: 0.004 },
    ],
  }
}

async function mockTrace(page: Page, log: { replay: number; xray: string[]; all: string[] }) {
  await mockApi(page, (p, route, url) => {
    log.all.push(p + url.search)
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}`) return route.fulfill({ json: usageCall })
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}/trace`) {
      return route.fulfill({ json: { call: usageCall, invocation: null, chain: [], planGroups: [], turn: null, run: null, actions: [] } })
    }
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}/replay`) {
      log.replay++
      return route.fulfill({ json: replayBundle() })
    }
    if (p === `/v1/workspace/model-calls/${CALL_ID}/payload`) return route.fulfill({ json: payload })
    if (p === `/v1/workspace/model-calls/${CALL_ID}/cache-xray`) {
      log.xray.push(url.search)
      return route.fulfill({ json: cacheReport(url.searchParams.get('compareTo')) })
    }
    return undefined
  })
}

// ---------- Privacy blur ----------

test('privacy blur toggle blurs memory text, follows Alt+B and survives a reload', async ({ page }) => {
  await mockApi(page, (p, route) => {
    if (p === '/v1/workspace/memories') return route.fulfill({ json: { items: [memory('m1', '一条公开的记忆', 'public', 0.1)], total: 1 } })
    if (p === '/v1/workspace/memory-groups') return route.fulfill({ json: { items: [] } })
    if (p === '/v1/workspace/memory-facets') return route.fulfill({ json: { groups: [], people: [], places: [] } })
    return undefined
  })
  await page.goto('/library')
  const shell = page.locator('.shell')
  const toggle = page.getByRole('button', { name: '防社死模糊' })
  const text = page.locator('.mem-entry .mem-text').first()
  await expect(text).toHaveText('一条公开的记忆')
  await expect(shell).toHaveAttribute('data-privacy-blur', 'off')
  await expect(toggle).toHaveAttribute('aria-pressed', 'false')

  await toggle.click()
  await expect(shell).toHaveAttribute('data-privacy-blur', 'on')
  await expect(toggle).toHaveAttribute('aria-pressed', 'true')
  await page.mouse.move(0, 0)
  await expect.poll(() => text.evaluate((el) => getComputedStyle(el).filter)).toContain('blur')

  await page.locator('body').press('Alt+b')
  await expect(shell).toHaveAttribute('data-privacy-blur', 'off')
  await expect.poll(() => text.evaluate((el) => getComputedStyle(el).filter)).toBe('none')
  await page.locator('body').press('Alt+b')
  await expect(shell).toHaveAttribute('data-privacy-blur', 'on')

  await page.reload()
  await expect(page.locator('.shell')).toHaveAttribute('data-privacy-blur', 'on')
  await expect(page.getByRole('button', { name: '防社死模糊' })).toHaveAttribute('aria-pressed', 'true')
})

// ---------- Privacy drawers ----------

test('library shows drawer badges, filters by drawer and switches a memory drawer by hand; policy shows four drawers', async ({ page }) => {
  const memories = [
    memory('m1', '一条公开的记忆', 'public', 0.1),
    memory('m2', '一条私人的记忆', 'private', 0.7),
    memory('m3', '一条保险箱记忆', 'vault', 0.92, true),
  ]
  const commands: Record<string, unknown>[] = []
  await mockApi(page, (p, route) => {
    if (p === '/v1/workspace/commands') {
      const body = route.request().postDataJSON() as Record<string, unknown>
      commands.push(body)
      if (body.type === 'setMemoryPrivacyDrawer') {
        const m = memories.find((x) => x.id === body.id)!
        m.privacyDrawer = body.drawer as typeof m.privacyDrawer
        m.privacyManual = true
      }
      return undefined
    }
    if (p === '/v1/workspace/memories') return route.fulfill({ json: { items: memories, total: memories.length } })
    const one = p.match(/^\/v1\/workspace\/memories\/(m\d)$/)
    if (one) return route.fulfill({ json: memories.find((m) => m.id === one[1]) })
    if (p === '/v1/workspace/memory-groups') return route.fulfill({ json: { items: [] } })
    if (p === '/v1/workspace/memory-facets') return route.fulfill({ json: { groups: [], people: [], places: [] } })
    if (p === '/v1/workspace/memory-policy') {
      return route.fulfill({
        json: {
          policy: {
            decay: { semanticHalfLifeDays: 180, episodicHalfLifeDays: 30, referenceHalfLifeDays: 7, reinforcementCap: 8, reinforcementStep: 1.1, groupOverrides: [] },
            trust: { chatMode: 'balanced', autoActionMode: 'strict', noiseCleanupLevel: 'standard' },
            sensitivity: {
              sensitiveGroups: [], sensitiveConnectors: [], allowTrustedCloudSensitive: false, blockSensitiveWebSearch: true,
              modelTrustTiers: {}, drawerThresholds: { workMin: 0.25, privateMin: 0.55, vaultMin: 0.8 },
            },
            updatedAt: null,
          },
          heat: { total: 3, hot: 3, fading: 0, dormant: 0, pinned: 0 }, layers: { semantic: 3, episodic: 0, reference: 0 },
          trust: { stated: 3, tentative: 0, reported: 0, inferred: 0 }, samples: [], sampleScale: 1, groups: [], connectors: [],
          excludedThings: 0, excludedMemories: 0, drawerCounts: { public: 12, work: 30, private: 7, vault: 2 },
        },
      })
    }
    return undefined
  })

  await page.goto('/library')
  const drawers = page.getByRole('group', { name: '隐私抽屉' })
  await expect(drawers.getByRole('button', { name: /保险箱\s*1/ })).toBeVisible()
  await expect(page.locator('.mem-entry[data-privacy-drawer="vault"] .pd-badge')).toContainText('保险箱')
  await expect(page.locator('.mem-entry[data-privacy-drawer="vault"] .pd-badge')).toContainText('手动')
  await expect(page.getByRole('meter', { name: '敏感度 0.92' })).toBeVisible()

  await drawers.getByRole('button', { name: /保险箱/ }).click()
  await expect(page).toHaveURL(/drawer=vault/)
  await expect(page.locator('.mem-entry')).toHaveCount(1)
  await expect(page.locator('.mem-entry .mem-text')).toHaveText('一条保险箱记忆')
  await drawers.getByRole('button', { name: /保险箱/ }).click()
  await expect(page.locator('.mem-entry')).toHaveCount(3)

  await page.locator('.mem-entry .mem-text', { hasText: '一条私人的记忆' }).click()
  const switcher = page.getByRole('radiogroup', { name: '手动调整隐私抽屉' })
  await expect(switcher.getByRole('radio', { name: '私人' })).toHaveAttribute('aria-checked', 'true')
  await switcher.getByRole('radio', { name: '保险箱' }).click()
  await expect.poll(() => commands.find((c) => c.type === 'setMemoryPrivacyDrawer')).toMatchObject({ type: 'setMemoryPrivacyDrawer', id: 'm2', drawer: 'vault' })
  await expect(switcher.getByRole('radio', { name: '保险箱' })).toHaveAttribute('aria-checked', 'true')
  await expect(page.getByText('严禁发往公网云端 API 或外发邮件，仅限本地/内网模型').first()).toBeVisible()
  await page.getByRole('button', { name: '关闭' }).click()

  await page.goto('/observe?tab=memory')
  const overview = page.getByRole('region', { name: '四层隐私抽屉' })
  await expect(overview.getByRole('note')).toContainText('保险箱严禁发往公网云端 API 或外发邮件，仅限本地/内网模型')
  for (const [name, count, range] of [['公开', 12, '0.00 – 0.25'], ['工作', 30, '0.25 – 0.55'], ['私人', 7, '0.55 – 0.80'], ['保险箱', 2, '0.80 – 1.00']] as const) {
    const card = overview.getByRole('group', { name: `${name}抽屉` })
    await expect(card).toContainText(`${count} 条`)
    await expect(card).toContainText(range)
  }
})

test('memory pin toggles in the sheet and undo restores the exact list of AI readers', async ({ page }) => {
  const readers = ['reader-a', 'reader-b']
  const record = { ...memory('m1', '合成测试记录', 'work', 0.4), visibleTo: readers }
  const state = { ...baseState(), memories: [record], memoryTotal: 1 }
  const commands: unknown[] = []
  await mockApi(page, (path, route) => {
    if (path === '/v1/workspace') return route.fulfill({ json: state })
    if (path === '/v1/workspace/memories') return route.fulfill({ json: { items: [record], total: 1 } })
    if (path === '/v1/workspace/memories/m1') return route.fulfill({ json: record })
    if (path === '/v1/workspace/commands') {
      const cmd = route.request().postDataJSON()
      commands.push(cmd)
      if (cmd.type === 'setMemoryVisibility') record.visibleTo = cmd.agentIds
      if (cmd.type === 'pinMemory') record.pinned = !record.pinned
      state.revision++
      return route.fulfill({ json: state })
    }
  })
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/library')
  const row = page.locator('.mem-entry')
  await row.getByRole('button', { name: /翻篇别再提/ }).click()
  await expect(row).toContainText('只有你能看')
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await page.getByRole('status').getByRole('button', { name: '撤销' }).click()
  await expect(row).toContainText('2 个 AI 能看')
  await row.getByRole('button', { name: /钉死不忘/ }).click()
  await expect(row.getByRole('button', { name: /取消钉住/ })).toHaveAttribute('aria-pressed', 'true')
  await row.locator('.mem-text').click()
  const sheet = page.getByRole('dialog')
  await expect(sheet.getByRole('button', { name: /翻篇别再提/ })).toBeEnabled()
  await sheet.getByRole('button', { name: /取消钉住/ }).click()
  await expect(sheet.getByRole('button', { name: /钉死不忘/ })).toHaveAttribute('aria-pressed', 'false')
  expect(commands).toMatchObject([
    { type: 'setMemoryVisibility', id: 'm1', agentIds: [] },
    { type: 'setMemoryVisibility', id: 'm1', agentIds: readers },
    { type: 'pinMemory', id: 'm1' }, { type: 'pinMemory', id: 'm1' },
  ])
  await noSidewaysScroll(page)
})

// ---------- Local MCP keys ----------

test('local MCP key is created once with drawer scope and config snippets, then an old key is revoked', async ({ page, context }) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write'])
  let keys = [{ id: 'k-old', name: '旧钥匙', allowedDrawers: ['public'], allowWrite: false, keyPrefix: 'pcas_mcp_old', createdAt: NOW, lastUsedAt: null as string | null }]
  const created: Record<string, unknown>[] = []
  const revoked: string[] = []
  await mockApi(page, (p, route) => {
    const method = route.request().method()
    if (p === '/v1/workspace/mcp-keys' && method === 'GET') return route.fulfill({ json: { keys } })
    if (p === '/v1/workspace/mcp-keys' && method === 'POST') {
      const body = route.request().postDataJSON() as Record<string, unknown>
      created.push(body)
      const key = { id: 'k-new', name: body.name, allowedDrawers: body.allowedDrawers, allowWrite: body.allowWrite, keyPrefix: 'pcas_mcp_syn', createdAt: NOW, lastUsedAt: null }
      return route.fulfill({ status: 201, json: { key, token: 'pcas_mcp_synthetic_token_123' } })
    }
    const del = p.match(/^\/v1\/workspace\/mcp-keys\/(.+)$/)
    if (del && method === 'DELETE') {
      revoked.push(del[1])
      keys = keys.filter((k) => k.id !== del[1])
      return route.fulfill({ status: 204, body: '' })
    }
    if (p === '/v1/models/embeddings/shadow') return route.fulfill({ status: 404, json: { error: 'not_found' } })
    return undefined
  })

  await page.goto('/settings?tab=data')
  const scope = page.getByRole('group', { name: '这把钥匙能读的抽屉' })
  await expect(scope.getByRole('checkbox', { name: '公开' })).toBeChecked()
  await expect(scope.getByRole('checkbox', { name: '工作' })).toBeChecked()
  await expect(scope.getByRole('checkbox', { name: '私人' })).not.toBeChecked()
  await expect(scope.getByRole('checkbox', { name: '保险箱' })).not.toBeChecked()

  await scope.getByText('保险箱').click()
  await expect(page.getByRole('alert').filter({ hasText: '严禁发往公网云端 API' })).toBeVisible()
  await scope.getByText('保险箱').click()
  await expect(page.getByRole('alert').filter({ hasText: '严禁发往公网云端 API' })).toHaveCount(0)

  await page.getByText('允许写入（全走 1.2 历史版本可撤回）').click()
  await page.getByRole('button', { name: '生成钥匙' }).click()
  const once = page.getByRole('region', { name: '新钥匙（只显示这一次）' })
  await expect(once.getByLabel('MCP 钥匙原文')).toHaveText('pcas_mcp_synthetic_token_123')
  expect(created[0]).toMatchObject({ name: 'Claude Code', allowedDrawers: ['public', 'work'], allowWrite: true })
  const snippet = once.getByLabel('MCP 客户端配置')
  await expect(snippet).toContainText('http://127.0.0.1:8090/mcp')
  await expect(snippet).toContainText('Bearer pcas_mcp_synthetic_token_123')
  await once.getByRole('radio', { name: 'Codex CLI · pcas mcp' }).click()
  await expect(snippet).toContainText('"command": "pcas"')
  await expect(snippet).toContainText('"PCAS_MCP_KEY"')
  await once.getByRole('button', { name: '复制钥匙' }).click()
  await expect(page.getByRole('status').filter({ hasText: '已复制钥匙' })).toBeVisible()

  const list = page.getByRole('list', { name: '在用的 MCP 钥匙' })
  await expect(list.getByRole('listitem')).toHaveCount(2)
  await expect(list.getByRole('listitem').first()).toContainText('可写入')
  await expect(list.getByRole('listitem').last()).toContainText('从未使用')
  await page.getByRole('button', { name: '吊销 旧钥匙' }).click()
  await page.getByRole('dialog', { name: '吊销这把钥匙？' }).getByRole('button', { name: '吊销' }).click()
  await expect(list.getByRole('listitem')).toHaveCount(1)
  expect(revoked).toEqual(['k-old'])
  await once.getByRole('button', { name: '我已保存，收起' }).click()
  await expect(once).toHaveCount(0)
})

// ---------- Observe v4: Slow-motion replay ----------

test('replay tab plays, steps, changes speed, shows privacy and self-lane stops, inspects nodes, exports redacted JSON and loads offline JSON', async ({ page }) => {
  const errors: string[] = []
  page.on('pageerror', (e) => errors.push(e.message))
  const log = { replay: 0, xray: [] as string[], all: [] as string[] }
  await mockTrace(page, log)
  await page.goto(`/observe/trace/${USAGE_ID}?tab=replay`)

  const tabs = page.getByRole('tablist', { name: '解剖详情页签' })
  for (const name of ['组装', '依据', '输入输出', '完整 JSON', '回放', '缓存 X 光']) await expect(tabs.getByRole('tab', { name: new RegExp(name) })).toBeVisible()
  await expect(tabs.getByRole('tab', { name: /回放/ })).toHaveAttribute('aria-selected', 'true')

  const stage = page.getByRole('region', { name: /慢动作回放/ })
  const scrub = page.getByRole('slider', { name: '回放进度' })
  await expect(page.getByText('回放：下周安排')).toBeVisible()
  await expect(scrub).toHaveAttribute('aria-valuetext', /装配 · 第 5\/5 段/)
  await expect(page.locator('.rp-canvas')).toHaveAttribute('data-orientation', 'horizontal')

  const canvasBox = (await page.locator('.rp-svg').boundingBox())!
  expect(canvasBox.height).toBeGreaterThanOrEqual(360)
  expect(canvasBox.height).toBeLessThanOrEqual(520)
  await expect(page.locator('[data-node-id="q"] .rp-card')).toHaveAttribute('rx', '10')

  // Privacy shield burst: the vault edge stops early in red, and the raw vault label never renders.
  const vaultEdge = page.getByRole('img', { name: /保险箱拦截/ })
  await expect(vaultEdge).toHaveAttribute('data-blocked', 'vault')
  await expect(vaultEdge.locator('.rp-shield')).toHaveCount(1)
  await expect(page.locator('.rp-svg')).not.toContainText(SECRET_LABEL)
  // system_self lane: violet band and an amber perpendicular stop barrier.
  await expect(page.locator('.rp-self-band')).toContainText('system_self')
  const selfEdge = page.getByRole('img', { name: /自我泳道终止/ })
  await expect(selfEdge).toHaveAttribute('data-blocked', 'self_terminal')
  await expect(selfEdge.locator('.rp-barrier line')).toHaveCount(2)
  await expect(page.getByRole('list', { name: '自我泳道笔记' })).toContainText('自我泳道笔记不进入回答')

  // Step back and forward through events.
  await page.getByRole('button', { name: '上一步' }).click()
  await expect(scrub).toHaveAttribute('aria-valuetext', /装配 .* 3\.20s/)
  await page.getByRole('button', { name: '上一步' }).click()
  await expect(scrub).toHaveAttribute('aria-valuetext', /筛选 · 第 4\/5 段/)
  await expect(page.locator('.rp-caption')).toHaveText('JEV 筛选：留 1，待定 1，弃 1')
  await page.getByRole('button', { name: '下一步' }).click()
  await expect(scrub).toHaveAttribute('aria-valuetext', /装配/)

  // Speed and play/pause.
  await page.getByRole('button', { name: '2x' }).click()
  await expect(page.getByRole('button', { name: '2x' })).toHaveAttribute('aria-pressed', 'true')
  await expect(page.locator('.rp-canvas')).toHaveAttribute('style', /--speed: 2/)
  await page.getByRole('button', { name: '播放' }).click()
  await expect(page.getByRole('button', { name: '暂停' })).toHaveAttribute('aria-pressed', 'true')
  await page.getByRole('button', { name: '暂停' }).click()
  await expect(page.getByRole('button', { name: '播放' })).toBeVisible()

  // Chapters and keyboard.
  await page.getByRole('list', { name: '回放章节' }).getByRole('button', { name: /守门/ }).click()
  await expect(scrub).toHaveAttribute('aria-valuetext', /守门 · 第 3\/5 段/)
  await stage.focus()
  await page.keyboard.press('1')
  await expect(page.getByRole('button', { name: '0.5x' })).toHaveAttribute('aria-pressed', 'true')
  await page.keyboard.press('ArrowRight')
  await expect(scrub).toHaveAttribute('aria-valuetext', /筛选/)
  await page.keyboard.press('ArrowLeft')
  await expect(scrub).toHaveAttribute('aria-valuetext', /守门/)
  await page.keyboard.press('Space')
  await expect(page.getByRole('button', { name: '暂停' })).toBeVisible()
  await page.keyboard.press('Space')
  await expect(page.getByRole('button', { name: '播放' })).toBeVisible()
  await page.getByRole('list', { name: '回放章节' }).getByRole('button', { name: /装配/ }).click()

  // Inspector drawer; Esc closes it without leaving the workbench.
  await page.getByRole('button', { name: '节点：组会' }).click()
  const inspector = page.getByRole('complementary', { name: '节点详情' })
  await expect(inspector).toContainText('组会')
  await expect(inspector).toContainText('保留')
  await page.keyboard.press('Escape')
  await expect(inspector).toHaveCount(0)
  await expect(page).toHaveURL(new RegExp(`/observe/trace/${USAGE_ID}`))

  // JEV sieve: verdict badges, dropped tray.
  await expect(page.locator('[data-node-id="e2"] .rp-badge')).toHaveText('翻原文')
  await expect(page.locator('[data-node-id="e1"] .rp-badge')).toHaveText('保留')
  await page.getByRole('button', { name: '已筛掉 1 条' }).click()
  await expect(page.locator('.rp-tray-list')).toContainText('旧的噪声')

  // Stage 5 shares the prompt segment ruler.
  await expect(page.getByRole('region', { name: '回放装配标尺' })).toContainText('命中缓存 7,000 B')

  // Redacted export: whitelist only, no attrs, vault label replaced.
  const [download] = await Promise.all([page.waitForEvent('download'), page.getByRole('button', { name: '导出脱敏回放 JSON' }).click()])
  const exported = readFileSync(await download.path(), 'utf8')
  const json = JSON.parse(exported)
  expect(json.schema).toBe('coyume.replay/v1')
  expect(exported).not.toContain('attrs')
  expect(exported).not.toContain(SECRET_LABEL)
  expect(exported).toContain('〔已脱敏〕')
  expect(json.cacheXRay).toBeNull()
  expect(json.nodes).toHaveLength(8)

  // Offline import: invalid paste is refused; a file loads with no network call.
  const before = log.all.length
  await page.getByRole('button', { name: '加载离线 JSON' }).click()
  const dialog = page.getByRole('dialog', { name: '加载离线回放 JSON' })
  await dialog.getByLabel('粘贴回放 JSON').fill('not json')
  await dialog.getByRole('button', { name: '载入' }).click()
  await expect(dialog.getByRole('alert')).toContainText('不是有效的 JSON')
  await dialog.getByLabel('粘贴回放 JSON').fill(JSON.stringify({ schema: 'other/v1' }))
  await dialog.getByRole('button', { name: '载入' }).click()
  await expect(dialog.getByRole('alert')).toContainText('coyume.replay/v1')
  await dialog.getByLabel('选择回放 JSON 文件').setInputFiles({
    name: 'offline-replay.json', mimeType: 'application/json', buffer: Buffer.from(JSON.stringify({ ...JSON.parse(exported), summary: { title: '离线样例', durationMs: 3800, model: '' } })),
  })
  await expect(dialog).toHaveCount(0)
  await expect(page.getByText('离线样例')).toBeVisible()
  await expect(page.locator('.rp-offline')).toContainText('离线回放：offline-replay.json')
  await expect(page.getByRole('button', { name: '节点：组会' })).toBeVisible()
  await expect(page.locator('.rp-svg')).not.toContainText(SECRET_LABEL)
  expect(log.all.length).toBe(before)
  await page.getByRole('button', { name: '回到在线数据' }).click()
  await expect(page.getByText('回放：下周安排')).toBeVisible()
  expect(errors).toEqual([])
})

// ---------- Observe v4: Cache X-ray ----------

test('cache X-ray tab shows verdict, dual-track ruler fracture, exact diff, waterfall and switches baseline', async ({ page, context }) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write'])
  const log = { replay: 0, xray: [] as string[], all: [] as string[] }
  await mockTrace(page, log)
  await page.goto(`/observe/trace/${USAGE_ID}?tab=cache`)

  const banner = page.getByRole('region', { name: '缓存诊断结论' })
  await expect(banner).toContainText('历史段第 9 行的时间戳变了')
  await expect(banner).toContainText('73%')
  await expect(banner).toContainText('$0.0123')
  await expect(banner).toContainText('$0.0042')
  await banner.getByRole('button', { name: /时间戳漂移/ }).click()
  await expect(banner.getByRole('note')).toContainText('把时间戳挪到 Tail 段')

  const ruler = page.getByRole('region', { name: '提示词分段标尺' })
  await expect(ruler.getByRole('img', { name: /^上一次/ })).toBeVisible()
  await expect(ruler.getByRole('img', { name: /^本次/ })).toBeVisible()
  await expect(ruler).toContainText('BP1 系统与工具')
  await expect(ruler).toContainText('Tail')
  const fracture = ruler.getByRole('button', { name: /缓存断点：第 7342 字节/ })
  await expect(fracture).toHaveText('✂ 7,342 B')
  const track = ruler.getByRole('img', { name: /^本次/ })
  await expect(track.locator('.cx-seg')).toHaveCount(4)
  await expect(track.locator('.cx-seg-label')).toHaveCount(3)
  const bar = (await track.boundingBox())!
  const marker = (await ruler.locator('.cx-fracture-line').boundingBox())!
  expect(Math.abs(marker.x + marker.width / 2 - (bar.x + bar.width * 0.7342))).toBeLessThan(1)
  await fracture.click()
  const diff = page.getByRole('region', { name: '首个分叉位置差异' })
  await expect(diff).toBeFocused()
  await expect(diff).toContainText('7,342')
  await expect(diff).toContainText('6,120')
  await expect(diff).toContainText('212:17')
  await expect(diff).toContainText('BP3 (History)')
  await expect(diff.locator('.cx-diff-del mark')).toHaveText('8:58')
  await expect(diff.locator('.cx-diff-add mark')).toHaveText('9:00')
  await expect(diff.locator('.cx-diff-add .cx-diff-no')).toHaveText('212')
  await expect(diff).toContainText('前面还有 5 行相同')
  await diff.getByRole('button', { name: '展开更多' }).click()
  await expect(diff).not.toContainText('前面还有')
  await expect(diff).toContainText('历史第 1 行')
  await diff.getByRole('button', { name: '收起' }).click()
  await expect(diff).toContainText('前面还有 5 行相同')
  await diff.getByRole('button', { name: '复制 diff' }).click()
  await expect(page.getByRole('status').filter({ hasText: '已复制 unified diff' })).toBeVisible()
  const copied = await page.evaluate(() => navigator.clipboard.readText())
  expect(copied).toContain('--- 上一次')
  expect(copied).toContain('-当前时间：2031-03-04 08:58')
  expect(copied).toContain('+当前时间：2031-03-04 09:00')

  const waterfall = page.getByRole('region', { name: '逐轮缓存瀑布' })
  await expect(waterfall.locator('tbody tr')).toHaveCount(2)
  await expect(waterfall).toContainText('$0.0120')

  const picker = page.getByRole('group', { name: '对比基线' })
  await expect(picker.getByRole('button', { name: '自动：上一轮' })).toHaveAttribute('aria-pressed', 'true')
  await picker.getByLabel('选择对比基线调用').selectOption(OLD_CALL)
  await expect(banner).toContainText('和更早一次相比')
  expect(log.xray).toContain(`?compareTo=${encodeURIComponent(OLD_CALL)}`)
  await expect(picker.getByRole('button', { name: /自动/ })).toHaveAttribute('aria-pressed', 'false')
  await picker.getByRole('button', { name: /自动/ }).click()
  await expect(banner).toContainText('历史段第 9 行的时间戳变了')
})

test('Observe v4 tabs degrade quietly when the server has no replay or cache X-ray yet', async ({ page }) => {
  await mockApi(page, (p, route) => {
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}`) return route.fulfill({ json: usageCall })
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}/trace`) return route.fulfill({ json: { call: usageCall, invocation: null, chain: [], planGroups: [], turn: null, run: null, actions: [] } })
    if (p === `/v1/workspace/model-calls/${CALL_ID}/payload`) return route.fulfill({ json: payload })
    if (p.endsWith('/replay') || p.endsWith('/cache-xray')) return route.fulfill({ status: 404, json: { error: 'not_found' } })
    return undefined
  })
  await page.goto(`/observe/trace/${USAGE_ID}?tab=replay`)
  await expect(page.getByText('这次调用还没有回放数据')).toBeVisible()
  await expect(page.getByRole('button', { name: '加载离线 JSON' })).toBeEnabled()
  await expect(page.getByRole('alert')).toHaveCount(0)
  await page.getByRole('tablist', { name: '解剖详情页签' }).getByRole('tab', { name: /缓存 X 光/ }).click()
  await expect(page.getByText('这次调用暂时没有缓存 X 光数据')).toBeVisible()
  await expect(page.getByRole('alert')).toHaveCount(0)
})

// ---------- 390x844 mobile ----------

test('390x844 mobile has no sideways scroll across replay, cache X-ray, privacy and MCP settings', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  const log = { replay: 0, xray: [] as string[], all: [] as string[] }
  await mockApi(page, (p, route, url) => {
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}`) return route.fulfill({ json: usageCall })
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}/trace`) return route.fulfill({ json: { call: usageCall, invocation: null, chain: [], planGroups: [], turn: null, run: null, actions: [] } })
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}/replay`) return route.fulfill({ json: replayBundle() })
    if (p === `/v1/workspace/model-calls/${CALL_ID}/payload`) return route.fulfill({ json: payload })
    if (p === `/v1/workspace/model-calls/${CALL_ID}/cache-xray`) {
      log.xray.push(url.search)
      return route.fulfill({ json: cacheReport(null) })
    }
    if (p === '/v1/workspace/memories') return route.fulfill({ json: { items: [memory('m1', '一条保险箱记忆', 'vault', 0.92, true), memory('m2', '工作记忆', 'work', 0.4)], total: 2 } })
    if (p === '/v1/workspace/memory-groups') return route.fulfill({ json: { items: [] } })
    if (p === '/v1/workspace/memory-facets') return route.fulfill({ json: { groups: [], people: [], places: [] } })
    if (p === '/v1/workspace/mcp-keys' && route.request().method() === 'GET') {
      return route.fulfill({ json: { keys: [{ id: 'k1', name: '一把很长名字的本地钥匙用于检查窄屏换行', allowedDrawers: ['public', 'work', 'private'], allowWrite: true, keyPrefix: 'pcas_mcp_abc', createdAt: NOW, lastUsedAt: NOW }] } })
    }
    if (p === '/v1/workspace/mcp-keys') return route.fulfill({ status: 201, json: { key: { id: 'k2', name: 'Claude Code', allowedDrawers: ['public', 'work'], allowWrite: false, keyPrefix: 'pcas_mcp_xxx', createdAt: NOW, lastUsedAt: null }, token: 'pcas_mcp_' + 'x'.repeat(64) } })
    return undefined
  })

  await page.goto(`/observe/trace/${USAGE_ID}?tab=replay`)
  const mobileTabs = page.getByRole('tablist', { name: '解剖视图切换' })
  await expect(mobileTabs.getByRole('tab', { name: '回放' })).toHaveAttribute('aria-selected', 'true')
  await expect(page.locator('.rp-canvas')).toHaveAttribute('data-orientation', 'vertical')
  await expect(page.getByRole('img', { name: /保险箱拦截/ })).toBeVisible()
  await noSidewaysScroll(page, 'replay tab')
  await page.getByRole('button', { name: '节点：组会' }).click()
  await expect(page.getByRole('complementary', { name: '节点详情' })).toBeVisible()
  await noSidewaysScroll(page, 'replay inspector')

  await mobileTabs.getByRole('tab', { name: '缓存 X 光' }).click()
  await expect(page.getByRole('region', { name: '缓存诊断结论' })).toBeVisible()
  await expect(page.getByRole('region', { name: '首个分叉位置差异' })).toBeVisible()
  await expect(page.getByRole('region', { name: '逐轮缓存瀑布' }).locator('thead')).toBeHidden()
  await noSidewaysScroll(page, 'cache X-ray tab')

  await page.goto('/library')
  await expect(page.getByRole('group', { name: '隐私抽屉' })).toBeVisible()
  await expect(page.locator('.pd-badge').first()).toBeVisible()
  await noSidewaysScroll(page, 'library privacy drawers')

  await page.goto('/observe?tab=memory')
  await expect(page.getByRole('region', { name: '四层隐私抽屉' })).toBeVisible()
  await noSidewaysScroll(page, 'memory privacy section')

  await page.goto('/settings?tab=data')
  await page.getByRole('button', { name: '生成钥匙' }).click()
  await expect(page.getByRole('region', { name: '新钥匙（只显示这一次）' })).toBeVisible()
  await expect(page.getByRole('list', { name: '在用的 MCP 钥匙' })).toBeVisible()
  await noSidewaysScroll(page, 'MCP settings')
})

test('Go wire payloads for Observe v4 replay/cache-xray and 3072 embedding shadow card work end-to-end', async ({ page }) => {
  const cutovers: string[] = []
  let activeStore: 'legacy' | 'halfvec3072' = 'legacy'
  await mockApi(page, (p, route) => {
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}`) return route.fulfill({ json: usageCall })
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}/trace`) {
      return route.fulfill({ json: { call: usageCall, invocation: null, chain: [], planGroups: [], turn: null, run: null, actions: [] } })
    }
    if (p === `/v1/workspace/model-calls/${CALL_ID}/payload`) return route.fulfill({ json: payload })
    if (p === `/v1/workspace/model-calls/${CALL_ID}/cache-xray`) {
      return route.fulfill({
        json: {
          schema: 'pcas.cache-xray/v1',
          status: 'complete',
          baselineMode: 'prev_turn',
          current: { id: CALL_ID, label: '本轮', provider: 'gemini', model: 'gemini-4-neon', at: NOW, role: 'secretary', stage: 'answer' },
          baseline: { id: OLD_CALL, label: '上轮', provider: 'gemini', model: 'gemini-4-neon', at: NOW, role: 'secretary', stage: 'answer' },
          candidates: [{ id: OLD_CALL, label: '上轮', provider: 'gemini', model: 'gemini-4-neon', at: NOW }],
          segments: {
            current: [
              { id: 'sys', label: '系统提示', role: 'bp1', startByte: 0, endByte: 2000, cacheable: true },
              { id: 'st', label: '稳定底本', role: 'bp2', startByte: 2000, endByte: 6000, cacheable: true },
              { id: 'tail', label: '本轮动态', role: 'tail', startByte: 6000, endByte: 8000, cacheable: false },
            ],
            baseline: [
              { id: 'sys', label: '系统提示', role: 'bp1', startByte: 0, endByte: 2000, cacheable: true },
              { id: 'st', label: '稳定底本', role: 'bp2', startByte: 2000, endByte: 6000, cacheable: true },
              { id: 'tail', label: '上轮动态', role: 'tail', startByte: 6000, endByte: 7800, cacheable: false },
            ],
          },
          commonPrefixBytes: 5800,
          rawMismatchByte: 5800,
          toolsEqual: true,
          instructionsEqual: true,
          breakpoints: {
            staticReusable: false,
            historyReusable: false,
            staticOffset: 6000,
            historyOffset: 0,
            strategy: 'gemini_implicit_parts',
            emitted: [{ key: 'static', end: 6000, role: 'bp2', offset: 6000, label: 'BP2 (Static)' }],
          },
          divergence: {
            byteOffset: 5800,
            charOffset: 4200,
            target: 'input',
            segmentId: 'st',
            segmentLabel: '稳定底本',
            line: 42,
            column: 9,
            sectionLine: 4,
            window: {
              prev: [{ n: 41, text: '固定行' }, { n: 42, text: '时间：08:00' }],
              curr: [{ n: 41, text: '固定行' }, { n: 42, text: '时间：09:00' }],
            },
          },
          causes: [{ code: 'volatile_timestamp', confidence: 'certain', label: '时间戳变化', detail: '稳定底本内时间戳改变', fixHint: '移出静态段' }],
          verdict: { tone: 'ok', hitRatio: 0.72, savedUsd: 0.01, wastedUsd: null, deltaUsd: 0, text: '静态段前 5,800 B 命中' },
          rounds: [{ index: 1, label: 'Round 1', inputTokens: 8000, cachedReadTokens: 5800, cacheWriteTokens: 0, uncachedTokens: 2200, costUsd: 0.005 }],
        },
      })
    }
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}/replay`) {
      return route.fulfill({
        json: {
          schema: 'coyume.replay/v1',
          id: 'go-wire-replay',
          createdAt: NOW,
          query: { text: '查一下组会安排', redacted: false },
          summary: { kind: 'secretary', status: 'ok', durationMs: 2400, costUsd: 0.005, inputTokens: 8000, cachedInputTokens: 5800, outputTokens: 200, currency: 'USD' },
          stages: [
            { id: 'origin', label: '起点', startMs: 0, endMs: 400, durationMs: 400, status: 'done' },
            { id: 'expand', label: '扩散', startMs: 400, endMs: 1000, durationMs: 600, status: 'done' },
            { id: 'guard', label: '守门', startMs: 1000, endMs: 1500, durationMs: 500, status: 'done' },
            { id: 'sieve', label: '筛选', startMs: 1500, endMs: 2000, durationMs: 500, status: 'done' },
            { id: 'assemble', label: '装配', startMs: 2000, endMs: 2400, durationMs: 400, status: 'done' },
          ],
          nodes: [
            { id: 'n0', label: '问题', kind: 'query', lane: 'main', stage: 'origin' },
            { id: 'n1', label: '组会纪要', kind: 'claim', lane: 'main', stage: 'sieve', privacy: 'work', sieve: 'keep' },
            { id: 'n2', label: '保险箱记录', kind: 'claim', lane: 'main', stage: 'guard', privacy: 'vault' },
            { id: 'n3', label: '自我笔记', kind: 'self_note', lane: 'self', stage: 'guard' },
          ],
          edges: [
            { id: 'e1', from: 'n0', to: 'n1', via: 'vector' },
            { id: 'e2', from: 'n0', to: 'n2', via: 'privacy', blocked: { reason: 'vault', rule: 'vault_cloud_blocked' } },
            { id: 'e3', from: 'n0', to: 'n3', via: 'self', blocked: { reason: 'self_terminal', rule: 'stop_barrier' } },
          ],
          events: [{ t: 450, kind: 'edge', edgeId: 'e1', nodeId: 'n1' }],
          assembly: { totalBytes: 8000, segments: [{ id: 'st', label: '稳定底本', role: 'bp2', startByte: 0, endByte: 6000, cacheable: true }] },
          privacyBlocks: [{ id: 'guard-vault', stageId: 'guard', drawer: 'vault', reason: 'vault_cloud_blocked', count: 2 }],
          selfNotes: [{ id: 'self-1', stageId: 'guard', round: 1, kind: 'dream_journal', hits: 2 }],
          jevDecisions: [{ alias: 'M1', decision: 'keep', label: '组会纪要' }],
          cacheXRay: null,
          coverage: { partial: false, gaps: [], omitted: {} },
        },
      })
    }
    if (p === '/v1/models/embeddings/shadow' && route.request().method() === 'GET') {
      return route.fulfill({
        json: {
          activeVectorStore: activeStore,
          activeModel: activeStore === 'halfvec3072' ? 'shadow:gemini-embedding-2' : 'legacy:text-embedding-3-small',
          shadowModel: 'shadow:gemini-embedding-2',
          legacyCount: 100,
          halfvec3072Count: 100,
          totalRecords: 100,
          completedRecords: 100,
          ready: true,
          jobs: [],
        },
      })
    }
    if (p === '/v1/models/embeddings/shadow/cutover') {
      const body = route.request().postDataJSON() as { target: 'legacy' | 'halfvec3072' }
      cutovers.push(body.target)
      activeStore = body.target
      return route.fulfill({
        json: {
          activeVectorStore: activeStore,
          activeModel: activeStore === 'halfvec3072' ? 'shadow:gemini-embedding-2' : 'legacy:text-embedding-3-small',
          shadowModel: 'shadow:gemini-embedding-2',
          legacyCount: 100,
          halfvec3072Count: 100,
          totalRecords: 100,
          completedRecords: 100,
          ready: true,
          jobs: [],
        },
      })
    }
    return undefined
  })

  await page.goto(`/observe/trace/${USAGE_ID}?tab=replay`)
  await expect(page.getByRole('img', { name: /保险箱拦截/ })).toBeVisible()
  await page.getByRole('tablist', { name: '解剖详情页签' }).getByRole('tab', { name: /缓存 X 光/ }).click()
  await expect(page.getByRole('region', { name: '缓存诊断结论' })).toContainText('静态段前 5,800 B 命中')
  await expect(page.getByRole('region', { name: '首个分叉位置差异' })).toContainText('时间：09:00')

  await page.goto('/settings?tab=models')
  const card = page.getByLabel('3072 维影子向量重算')
  await expect(card).toContainText('legacy 1536')
  await card.getByRole('button', { name: '切换至满血 3072 向量' }).click()
  await expect(card).toContainText('halfvec(3072)')
  await card.getByRole('button', { name: '回退旧向量' }).click()
  await expect(card).toContainText('legacy 1536')
  expect(cutovers).toEqual(['halfvec3072', 'legacy'])
})
