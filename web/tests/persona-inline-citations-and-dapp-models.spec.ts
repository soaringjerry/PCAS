import { test, expect } from '@playwright/test'
import type { State } from '../src/domain/types'

test('persona mirror inline [E17][E15] citations render as clickable evidence pills and open the matching evidence drawer', async ({ page }) => {
  const state: State = {
    version: 1,
    revision: 1,
    budgetUsage: 0,
    memoryTotal: 0,
    notices: [],
    settings: { timezone: 'UTC', dailyBudget: 20, autoAccept: false, wakeIdeas: true, followUps: true, dailyReviewAt: '21:00' },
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
  const routes: Record<string, unknown> = {
    '/v1/workspace': state,
    '/v1/workspace/handover': { body: '## 交接\n推进核心架构。', builtAt: '2026-12-24T00:50:00Z', stale: false },
    '/v1/workspace/memory-groups': { items: [] },
    '/v1/workspace/memory-facets': { groups: [], people: [], places: [] },
    '/v1/workspace/memories': { items: [], total: 0, next: '' },
    '/v1/workspace/persona': {
      ready: true,
      stale: false,
      builtAt: '2026-12-24T00:53:00Z',
      model: 'gpt-6.1-sol',
      stats: {
        claims: 120,
        sources: 45,
        totalCount: 165,
        workItems: 0,
        undoCount: 0,
        locationStays: 0,
        omittedRows: 0,
        byConnector: { chat: 100, x: 65 },
      },
      evidence: [
        {
          alias: 'E17',
          kind: 'claim',
          title: '系统架构笔记',
          connector: 'chat',
          at: '2026-12-20T10:00:00Z',
          excerpt: '对系统的结构边界、可控性与顺手程度有极高要求。',
          ref: { kind: 'claim', id: 'claim-17', version: 1 },
          current: true,
        },
        {
          alias: 'E15',
          kind: 'source',
          title: '深夜设计随笔',
          connector: 'x',
          at: '2026-12-21T14:00:00Z',
          excerpt: '宁可多花半天拆清抽象，也不接受凑合堆叠的面板。',
          ref: { kind: 'source', id: 'src-15', version: 1 },
          current: true,
        },
      ],
      mirror: {
        headline: '他是个想把世界调成自己手感的造物者：对系统要清楚、顺手、可控。[E17][E15][E999]',
        coreMotifs: [
          {
            title: '不是追技术热闹，是想造一套真正听使唤的系统',
            insight: '体验与底层架构在他身上是同一股驱动力。[E15]',
            evidence: ['E17'],
          },
        ],
        personaVsCore: { publicMask: '', innerCore: '', protectiveLogic: '', evidence: [] },
        statedVsRevealed: [],
        relationalGravity: { statedIdeal: '', actualAttraction: '', boundaryRules: '', keyPeoplePatterns: '', evidence: [] },
        recentArc: { rising: [], cooling: [], currentMoodAndMomentum: '', evidence: [] },
        workingAdviceForTeam: ['先给结论和取舍，不要堆砌官样套话。[E17, E15]'],
      },
    },
  }

  await page.route((url) => url.pathname.startsWith('/v1/'), (route) => {
    const p = new URL(route.request().url()).pathname
    return route.fulfill({ json: routes[p] ?? { items: [] } })
  })

  await page.goto('/library')
  const headline = page.locator('.persona-headline')
  await expect(headline).toContainText('他是个想把世界调成自己手感的造物者')
  await expect(headline).not.toContainText('[E17]')
  await expect(headline).not.toContainText('E999')
  const e17Btn = headline.getByRole('button', { name: 'E17', exact: true })
  const e15Btn = headline.getByRole('button', { name: 'E15', exact: true })
  await expect(e17Btn).toBeVisible()
  await expect(e15Btn).toBeVisible()

  await e17Btn.click()
  const sheet = page.getByRole('dialog')
  await expect(sheet.getByRole('heading', { name: '原文依据' })).toBeVisible()
  await expect(sheet).toContainText('对系统的结构边界、可控性与顺手程度有极高要求。')
})
