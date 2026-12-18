import { expect, test } from '@playwright/test'
import { readFile } from 'node:fs/promises'
import { unzipSync, strFromU8 } from 'fflate'
import type { TaskDossier } from '../src/domain/team'
import type { State } from '../src/domain/types'
import { noSidewaysScroll, singleMainLandmark } from './support/layout'

const PROJ_ID = '11111111-1111-4111-8111-111111111111'
const TASK_ID = '22222222-2222-4222-8222-222222222222'

test('thing page exports workspace documents and links to traces with zero cost clutter, and fits 390px mobile', async ({ page }) => {
  const now = '2026-12-09T02:00:00Z'
  const state: State = {
    version: 1,
    revision: 2,
    budgetUsage: 0,
    memoryTotal: 0,
    notices: [],
    settings: {
      timezone: 'Asia/Shanghai',
      city: '上海',
      dailyBudget: 20,
      autoAccept: false,
      wakeIdeas: true,
      followUps: true,
      dailyReviewAt: '21:00',
    },
    projects: [{ id: PROJ_ID, name: 'CS101 编译器', goal: '交付词法分析器', status: 'active', createdAt: now, updatedAt: now }],
    tasks: [
      {
        id: TASK_ID,
        title: '提交实验报告',
        notes: '补齐性能图',
        status: 'doing',
        projectId: PROJ_ID,
        due: '2026-12-10T10:00:00Z',
        urgent: true,
        dependsOn: [],
        checklist: [{ id: 'c1', text: '跑通单测', done: false }],
        triggers: [],
        sources: [],
        history: [],
        createdAt: now,
        updatedAt: now,
      },
    ],
    ideas: [],
    docs: [{ id: 'doc', thingId: TASK_ID, title: '报告', body: '# 报告', by: 'user', createdAt: now, updatedAt: now }],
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

  const dossier: TaskDossier = {
    itemId: TASK_ID,
    kind: 'task',
    title: '提交实验报告',
    shopkeeper: { key: `shop:${PROJ_ID}`, name: 'CS101 掌门', title: '项目掌门人', color: '#7c3aed' },
    when: { createdAt: now, urgent: true, overdue: false, summary: '明天 18:00 截止' },
    where: { shopId: PROJ_ID, shopName: 'CS101 编译器', areaName: '学业', places: ['图书馆'], summary: '项目：CS101 编译器' },
    who: {
      realPeople: [{ name: '王教授', relation: '授课老师' }],
      aiTeam: [{ key: 'secretary', name: '阿序', title: '前台总管', color: '#2563eb' }],
      summary: '王教授',
    },
    origin: { turnQuestion: '记得周五前交 CS101 报告', summary: '来自你的口头交代' },
    journey: [
      {
        at: now,
        kind: 'call',
        title: '整理大纲',
        status: 'done',
        inputTokens: 2000,
        cachedInputTokens: 1600,
        cost: 0.08,
        cacheSavings: 0.04,
        callId: 'call-1',
        usageId: 'usage-1',
        hasPayload: true,
      },
    ],
    outcome: { status: 'doing', statusLabel: '进行中', summary: '已完成 0/1 步', checklistDone: 0, checklistTotal: 1, undoableActionId: 'act-undo-1', documents: [] },
  }

  let undoneId = ''
  await page.route('**/v1/**', async (route) => {
    const p = new URL(route.request().url()).pathname
    if (p === '/v1/workspace') return route.fulfill({ json: state })
    if (p === `/v1/workspace/items/${TASK_ID}/dossier`) {
      return route.fulfill({
        json: undoneId ? { ...dossier, outcome: { ...dossier.outcome, undoableActionId: '' } } : dossier,
      })
    }
    if (p === '/v1/workspace/commands') {
      const body = route.request().postDataJSON() as { type?: string; id?: string }
      if (body?.type === 'undoAction') {
        undoneId = body.id || ''
      }
      return route.fulfill({ json: { ...state, revision: state.revision + 1 } })
    }
    if (p === '/v1/workspace/roles') return route.fulfill({ status: 404, json: {} })
    if (p === '/v1/workspace/situation') return route.fulfill({ status: 404, json: {} })
    if (p === '/v1/desk/turns') return route.fulfill({ json: { conversationId: '', turns: [] } })
    return route.fulfill({ json: {} })
  })

  await page.goto(`/t/${TASK_ID}`)
  await singleMainLandmark(page)

  // Compact origin line visible in header; full dossier is NOT sprawled across page by default
  await expect(page.locator('.origin-line')).toContainText('记得周五前交 CS101 报告')
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await expect(page.locator('.thing-page')).not.toContainText('缓存')
  await expect(page.locator('.thing-page')).not.toContainText('¥')
  await expect(page.locator('.thing-page')).not.toContainText('$')

  const archive = page.getByRole('region', { name: '工作区成果 / 归档' })
  await expect(archive.getByRole('link', { name: /调用追踪/ })).toHaveAttribute('href', '/observe/trace/usage-1?from=%2Ft%2F' + TASK_ID + '&call=call-1')
  for (const name of [/Markdown/, /导出 ZIP/]) {
    const [download] = await Promise.all([page.waitForEvent('download'), archive.getByRole('button', { name }).click()])
    const data = await readFile(await download.path())
    expect(download.suggestedFilename().endsWith('.zip') ? strFromU8(unzipSync(data)['1-报告.md']) : data.toString()).toBe('# 报告')
  }
  const undoBtn = archive.getByRole('button', { name: /撤销最近改动/ })
  await undoBtn.click()
  await expect.poll(() => undoneId).toBe('act-undo-1')
  await expect(undoBtn).toHaveCount(0)

  // Mobile 390px: property pill opens bottom drawer with zero horizontal overflow
  await page.setViewportSize({ width: 390, height: 844 })
  await noSidewaysScroll(page, 'thing 390px')
  await page.locator('.info-line').getByRole('button', { name: '正在做' }).click()
  await expect(page.locator('.fact-sheet')).toBeVisible()
  await noSidewaysScroll(page, 'thing mobile property sheet 390px')
})
