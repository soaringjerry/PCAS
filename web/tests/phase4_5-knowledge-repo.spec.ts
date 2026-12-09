import { test, expect } from '@playwright/test'
import type { Memory, State } from '../src/domain/types'

const at = '2026-10-12T08:00:00Z'

const demoMemories: Memory[] = [
  {
    id: 'mem-sem-1',
    recordVersion: 1,
    kind: 'preference',
    category: 'rule',
    trust: 'stated',
    text: '修改报告时以最小必要改动为主，不直接生成最终提交稿',
    epistemic: 'sourced',
    confirmation: 'adopted',
    acquisition: 'direct',
    sources: [{ sourceId: 'src-1', version: 1, label: '秘书原话', excerpt: '修改报告以最小改动为主', at }],
    versions: [{ text: '修改报告时以最小必要改动为主，不直接生成最终提交稿', by: 'user', at }],
    visibleTo: ['model'],
    exposure: 0.9,
    lastUsedAt: at,
    pinned: true,
    mentions: [{ entityId: 'e-person-1', name: '林栖', role: 'person' }],
    groups: [{ entityId: 'e-proj-1', name: '画册工作室', type: 'project' }],
  },
  {
    id: 'mem-epi-1',
    recordVersion: 1,
    kind: 'fact',
    category: 'event',
    trust: 'stated',
    text: '在中央图书馆和林栖核对了画册印刷纸样与预算',
    epistemic: 'sourced',
    confirmation: 'adopted',
    acquisition: 'direct',
    sources: [{ sourceId: 'src-1', version: 1, label: '秘书原话', excerpt: '在中央图书馆核对纸样', at }],
    versions: [{ text: '在中央图书馆和林栖核对了画册印刷纸样与预算', by: 'user', at }],
    visibleTo: ['model'],
    exposure: 0.8,
    lastUsedAt: at,
    pinned: false,
    mentions: [
      { entityId: 'e-person-1', name: '林栖', role: 'person' },
      { entityId: 'e-place-1', name: '中央图书馆', role: 'place' },
    ],
    groups: [{ entityId: 'e-proj-1', name: '画册工作室', type: 'project' }],
  },
]

function workspace(): State {
  return {
    version: 1,
    revision: 1,
    budgetUsage: 0,
    settings: { dailyBudget: 10, autoAccept: false, wakeIdeas: false, followUps: false, dailyReviewAt: '09:00', timezone: 'Asia/Shanghai' },
    tasks: [],
    ideas: [],
    projects: [{ id: 'proj-work-1', name: '画册工作室', goal: '按期交付第一批画册', status: 'active', updatedAt: at }],
    memories: [],
    memoryTotal: demoMemories.length,
    candidates: [],
    docs: [],
    runs: [],
    samples: [],
    sources: [],
    jobs: [],
    notices: [],
    activity: [],
    excludedMemories: {},
    agents: [{ id: 'model', name: 'GPT', enabled: true, available: true, default: true, channel: 'api', note: '', inputPrice: 0, outputPrice: 0, maxOutput: 100, memoryKinds: ['fact'], includeInferred: false }],
  }
}

const treeFixture = {
  stats: {
    totalMemories: 12,
    semanticCount: 7,
    episodicCount: 4,
    referenceCount: 1,
    entityCount: 5,
    projectCount: 1,
    peopleCount: 1,
    placeCount: 1,
    areaCount: 1,
    topicCount: 1,
    sourceCount: 30,
    deadlineCount: 2,
    requirementCount: 3,
    signalCount: 4,
    patternCount: 1,
  },
  me: [{ key: 'self:rule', kind: 'self', name: '对助手的要求', path: 'me/rule.md', count: 3 }],
  projects: [{ key: 'entity:e-proj-1', kind: 'project', name: '画册工作室', path: 'projects/画册工作室.md', entityId: 'e-proj-1', projectId: 'proj-work-1', count: 2, openTasks: 2, docCount: 1 }],
  people: [{ key: 'entity:e-person-1', kind: 'person', name: '林栖', path: 'people/林栖.md', entityId: 'e-person-1', count: 2, aliases: ['Lin'] }],
  areas: [
    {
      key: 'entity:e-area-1',
      kind: 'area',
      name: '设计',
      path: 'areas/设计/README.md',
      entityId: 'e-area-1',
      count: 2,
      children: [{ key: 'entity:e-topic-1', kind: 'topic', name: '纸张印刷', path: 'areas/设计/纸张印刷.md', entityId: 'e-topic-1', count: 2 }],
    },
  ],
  places: [{ key: 'place:e-place-1', kind: 'place', name: '中央图书馆', path: 'places/中央图书馆.md', entityId: 'e-place-1', count: 1, geo: { lat: -37.81, lng: 144.96, radiusM: 120 } }],
  topics: [{ key: 'entity:e-topic-1', kind: 'topic', name: '纸张印刷', path: 'topics/纸张印刷.md', entityId: 'e-topic-1', count: 2 }],
}

const dossiers: Record<string, unknown> = {
  'entity:e-proj-1': {
    node: treeFixture.projects[0],
    earliestAt: '2026-08-01T00:00:00Z',
    latestAt: at,
    layerBreakdown: { semantic: 1, episodic: 1, reference: 0 },
    categoryBreakdown: [{ category: 'rule', count: 1 }, { category: 'event', count: 1 }],
    monthlyActivity: [{ month: '2026-08', count: 1 }, { month: '2026-10', count: 1 }],
    relatedNodes: [
      { key: 'entity:e-person-1', kind: 'person', name: '林栖', sharedCount: 2 },
      { key: 'place:e-place-1', kind: 'place', name: '中央图书馆', sharedCount: 1 },
    ],
    deadlines: [],
    memories: [
      { id: 'mem-sem-1', text: demoMemories[0].text, kind: 'preference', category: 'rule', memoryLayer: 'semantic', trust: 'stated', exposure: 0.9, expressedAt: at, sourceCount: 1, pinned: true, mentions: ['林栖'] },
      { id: 'mem-epi-1', text: demoMemories[1].text, kind: 'fact', category: 'event', memoryLayer: 'episodic', trust: 'stated', exposure: 0.8, expressedAt: at, sourceCount: 1, pinned: false, mentions: ['林栖', '中央图书馆'] },
    ],
    totalMemories: 2,
    hasMore: false,
  },
  'entity:e-person-1': {
    node: treeFixture.people[0],
    earliestAt: '2026-08-01T00:00:00Z',
    latestAt: at,
    layerBreakdown: { semantic: 1, episodic: 1, reference: 0 },
    categoryBreakdown: [{ category: 'event', count: 1 }],
    monthlyActivity: [{ month: '2026-10', count: 2 }],
    relatedNodes: [{ key: 'entity:e-proj-1', kind: 'project', name: '画册工作室', sharedCount: 2 }],
    deadlines: [],
    memories: [
      { id: 'mem-epi-1', text: demoMemories[1].text, kind: 'fact', category: 'event', memoryLayer: 'episodic', trust: 'stated', exposure: 0.8, expressedAt: at, sourceCount: 1, pinned: false, mentions: ['林栖', '中央图书馆'] },
    ],
    totalMemories: 1,
    hasMore: false,
  },
}

test('知识仓库视图支持树状目录、网状图谱跳转、分层筛选、记忆抽屉和移动端零溢出', async ({ page }) => {
  const errors: string[] = []
  let exported = false
  page.on('pageerror', (e) => errors.push(e.message))

  await page.route('**/v1/**', (route) => route.fulfill({ status: 500, json: { error: 'unexpected_request' } }))
  await page.route((url) => url.pathname === '/v1/workspace', (route) => route.fulfill({ json: workspace() }))
  await page.route((url) => url.pathname === '/v1/desk/turns', (route) => route.fulfill({ json: { conversationId: '', turns: [] } }))
  await page.route((url) => url.pathname === '/v1/workspace/handover', (route) => route.fulfill({ json: { body: '', builtAt: '', stale: false } }))
  await page.route((url) => url.pathname === '/v1/workspace/deadlines', (route) => route.fulfill({ json: { items: [] } }))
  await page.route((url) => url.pathname === '/v1/workspace/assistant-requirements', (route) => route.fulfill({ json: { items: [] } }))
  await page.route((url) => url.pathname === '/v1/workspace/memory-groups', (route) => route.fulfill({ json: { items: [] } }))
  await page.route((url) => url.pathname === '/v1/workspace/memory-facets', (route) => route.fulfill({ json: { groups: [], people: [], places: [] } }))
  await page.route((url) => url.pathname === '/v1/workspace/memories', (route) => route.fulfill({ json: { items: demoMemories, next: '', total: demoMemories.length } }))
  await page.route((url) => /^\/v1\/workspace\/memories\/[^/]+$/.test(url.pathname), (route) => {
    const id = new URL(route.request().url()).pathname.split('/').at(-1)
    const found = demoMemories.find((m) => m.id === id)
    return route.fulfill({ status: found ? 200 : 404, json: found ?? { error: 'not_found' } })
  })
  await page.route((url) => url.pathname === '/v1/workspace/knowledge/tree', (route) => route.fulfill({ json: treeFixture }))
  await page.route((url) => url.pathname === '/v1/workspace/knowledge/graph', (route) =>
    route.fulfill({
      json: {
        stats: treeFixture.stats,
        nodes: [
          { key: 'entity:e-proj-1', kind: 'project', name: '画册工作室', count: 2, degree: 2, entityId: 'e-proj-1', projectId: 'proj-work-1', openTasks: 2 },
          { key: 'entity:e-person-1', kind: 'person', name: '林栖', count: 1, degree: 2, entityId: 'e-person-1' },
          { key: 'entity:e-area-1', kind: 'area', name: '设计', count: 1, degree: 1, entityId: 'e-area-1' },
          { key: 'place:e-place-1', kind: 'place', name: '中央图书馆', count: 1, degree: 1, entityId: 'e-place-1' },
        ],
        edges: [
          { source: 'entity:e-proj-1', target: 'entity:e-person-1', weight: 2 },
          { source: 'entity:e-proj-1', target: 'entity:e-area-1', weight: 1 },
          { source: 'entity:e-person-1', target: 'place:e-place-1', weight: 1 },
        ],
        totalNodes: 4,
        totalEdges: 3,
        maxWeight: 2,
        truncated: false,
        pendingProposalCount: 1,
        hierarchyEdgeCount: 1,
      },
    }),
  )
  let proposalState: 'pending' | 'applied' | 'undone' = 'pending'
  const mockProposal = () => ({
    id: 'prop-split-1',
    action: 'split_by_source',
    sourceEntityId: 'e-a1',
    sourceName: 'A1',
    sourceKind: 'project',
    sourceCount: 8,
    payload: {
      splitTargets: [
        { targetEntityId: 'e-psy', targetName: 'PSY2041', targetKind: 'project', claimCount: 5 },
        { targetEntityId: 'e-sci', targetName: 'SCI1000', targetKind: 'project', claimCount: 3 },
      ],
    },
    reason: '「A1」混杂了多门课程的记忆，可按原始对话精准拆分归位',
    confidence: 0.93,
    origin: 'auto_audit',
    state: proposalState,
    createdAt: at,
    appliedAt: proposalState === 'applied' ? at : undefined,
  })
  await page.route((url) => url.pathname === '/v1/workspace/knowledge/audit', (route) =>
    route.fulfill({
      json: {
        metrics: {
          score: proposalState === 'applied' ? 92 : 76,
          totalEntities: 4,
          connectedEntities: 4,
          orphanEntities: 0,
          hierarchyLinks: 1,
          crossTypeDuplicates: 0,
          genericLabels: proposalState === 'applied' ? 0 : 1,
          hiddenEntities: 0,
        },
        pending: proposalState === 'pending' ? [mockProposal()] : [],
        applied: proposalState === 'applied' ? [mockProposal()] : [],
        dismissed: 0,
      },
    }),
  )
  const governanceCalls: { path: string; method: string; body: unknown }[] = []
  await page.route((url) => url.pathname === '/v1/workspace/knowledge/proposals/prop-split-1/apply', (route) => {
    governanceCalls.push({ path: '/apply', method: route.request().method(), body: route.request().postDataJSON() })
    proposalState = 'applied'
    return route.fulfill({ json: mockProposal() })
  })
  await page.route((url) => url.pathname === '/v1/workspace/knowledge/proposals/prop-split-1/undo', (route) => {
    governanceCalls.push({ path: '/undo', method: route.request().method(), body: route.request().postDataJSON() })
    proposalState = 'undone'
    return route.fulfill({ json: mockProposal() })
  })
  await page.route((url) => url.pathname === '/v1/workspace/knowledge/entities/e-proj-1/visibility', (route) => {
    governanceCalls.push({ path: '/visibility', method: route.request().method(), body: route.request().postDataJSON() })
    return route.fulfill({ json: { ok: true } })
  })
  await page.route((url) => url.pathname === '/v1/workspace/knowledge/audit/ai', (route) =>
    route.fulfill({
      json: {
        report: {
          metrics: {
            score: 84,
            totalEntities: 4,
            connectedEntities: 4,
            orphanEntities: 0,
            hierarchyLinks: 1,
            crossTypeDuplicates: 0,
            genericLabels: 1,
            hiddenEntities: 0,
          },
          pending: [
            mockProposal(),
            {
              id: 'prop-ai-1',
              action: 'reparent',
              sourceEntityId: 'e-person-1',
              sourceName: '林栖',
              sourceKind: 'person',
              sourceCount: 2,
              targetEntityId: 'e-proj-1',
              targetName: '画册工作室',
              targetKind: 'project',
              targetCount: 2,
              payload: { relationType: 'works_on' },
              reason: '林栖与画册工作室的核心记忆高度绑定，建议建立项目协作归属',
              confidence: 0.91,
              origin: 'llm_curator',
              state: 'pending',
              createdAt: at,
            },
          ],
          applied: [],
          dismissed: 0,
        },
        added: 1,
        provider: 'fast-model',
        model: 'gpt-test-mini',
        inputTokens: 1800,
        outputTokens: 190,
        cost: 0.0021,
        durationMs: 920,
      },
    }),
  )
  await page.route((url) => url.pathname === '/v1/workspace/knowledge/node', (route) => {
    const key = new URL(route.request().url()).searchParams.get('key') ?? ''
    const data = dossiers[key]
    return route.fulfill({ status: data ? 200 : 404, json: data ?? { error: 'not_found' } })
  })
  await page.route((url) => url.pathname === '/v1/workspace/knowledge/export.zip', (route) => {
    exported = true
    return route.fulfill({ status: 200, contentType: 'application/zip', body: Buffer.from('PK\x05\x06' + '\x00'.repeat(18)) })
  })

  await page.setViewportSize({ width: 1440, height: 900 })

  // 1. Clicking top-nav 资料库 opens the Big Global Knowledge Graph (/library?tab=graph) as the main view!
  await page.goto('/library?tab=graph')
  await expect(page.getByRole('img', { name: '全景交互知识图谱' })).toBeVisible()
  await expect(page.locator('.gkg-node')).toHaveCount(4)

  // Open Ontology Governance Console -> trigger AI Deep Audit -> apply split-by-source proposal -> undo cleanly!
  await page.getByRole('button', { name: /智能整理/ }).click()
  const modal = page.getByRole('dialog', { name: '图谱智能整理台' })
  await expect(modal).toBeVisible()
  await expect(modal).toContainText('PSY2041')
  await expect(modal).toContainText('SCI1000')
  await modal.getByRole('button', { name: /AI 深度巡检/ }).click()
  await expect(modal).toContainText('AI 深度发现')
  await modal.getByRole('button', { name: '应用', exact: true }).first().click()
  await modal.getByRole('button', { name: /已执行/ }).click()
  await expect(modal.getByRole('button', { name: '一键撤销' })).toBeVisible()
  await modal.getByRole('button', { name: '一键撤销' }).click()
  await modal.getByRole('button', { name: '关闭整理台' }).click()

  // Search node & fly-to -> opens slide-over dossier drawer with studio link, inline governance editor, & memories
  await page.getByLabel('搜索图谱节点').fill('画册')
  await page.locator('.gkg-search-hit').first().click()
  await expect(page.getByRole('complementary', { name: '节点知识档案' })).toBeVisible()
  await expect(page.locator('.gkg-drawer').getByRole('link', { name: /打开工作室/ })).toHaveAttribute('href', '/t/proj-work-1')
  await page.locator('.gkg-drawer').getByRole('button', { name: '整理此节点' }).click()
  await expect(page.locator('#gkg-reparent-sel')).toBeVisible()
  await expect(page.locator('#gkg-merge-sel')).toBeVisible()
  // Verify inline governance sends real JSON body (not `{ method, body }`).
  await page.locator('.gkg-drawer').getByRole('button', { name: /从图谱隐藏/ }).click()
  await expect.poll(() => governanceCalls.find((c) => c.path === '/visibility')).toEqual({
    path: '/visibility',
    method: 'POST',
    body: { hidden: true },
  })
  expect(governanceCalls.find((c) => c.path === '/apply')?.method).toBe('POST')
  expect(governanceCalls.find((c) => c.path === '/undo')?.method).toBe('POST')

  // Fullscreen toggle works cleanly
  await page.getByRole('button', { name: '沉浸全屏' }).click()
  await expect(page.locator('.gkg-shell.fullscreen')).toBeVisible()
  await page.getByRole('button', { name: '退出全屏' }).click()

  // Mobile 390px zero horizontal overflow on graph main view
  await page.setViewportSize({ width: 390, height: 844 })
  await page.waitForTimeout(200)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)

  // 2. Switch from Graph to Directory List view on desktop and verify all tree & dossier flows
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.getByRole('radiogroup', { name: '目录呈现方式' }).getByRole('radio', { name: '列表' }).click()

  // Verify visual overview + tree + default project dossier + studio link
  await expect(page.getByRole('region', { name: '知识仓库概览' })).toBeVisible()
  await expect(page.locator('.kr-doc-path')).toContainText('pcas-repo / projects/画册工作室.md')
  await expect(page.getByRole('link', { name: '打开工作室' })).toHaveAttribute('href', '/t/proj-work-1')

  // Verify nested topic inside area folder
  await page.getByRole('button', { name: '展开 设计 的子主题' }).click()
  await expect(page.locator('.kr-subtree').getByRole('button', { name: /纸张印刷/ })).toBeVisible()

  // Filter memory cards by layer
  await expect(page.locator('.kr-mem-card')).toHaveCount(2)
  await page.getByRole('group', { name: '按记忆层级筛选' }).getByRole('button', { name: /语义状态/ }).click()
  await expect(page.locator('.kr-mem-card')).toHaveCount(1)

  // Click a neighbor in the interactive SVG graph -> jumps to person dossier
  await page.locator('.kr-graph-node').filter({ hasText: '林栖' }).click()
  await expect(page.locator('.kr-doc-path')).toContainText('pcas-repo / people/林栖.md')
  await expect(page.locator('.kr-aliases')).toContainText('Lin')

  // Clicking a memory card opens MemorySheet side drawer
  await page.locator('.kr-mem-card').first().click()
  await expect(page.getByRole('dialog').getByRole('textbox', { name: '内容' })).toHaveValue(demoMemories[1].text)
  await page.keyboard.press('Escape')

  // Export Markdown repo zip
  await page.getByRole('button', { name: '导出 Markdown 仓库' }).click()
  await expect.poll(() => exported).toBe(true)

  // Mobile 390px zero horizontal overflow
  await page.setViewportSize({ width: 390, height: 844 })
  await page.waitForTimeout(200)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
  expect(errors).toEqual([])
})
