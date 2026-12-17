import { expect, test } from '@playwright/test'
import type { State } from '../src/domain/types'
import { noSidewaysScroll } from './support/layout'

function baseState(): State {
  return {
    version: 1,
    revision: 1,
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
    agents: [
      {
        id: 'codex',
        name: 'Codex',
        channel: 'api',
        protocol: 'openai',
        default: true,
        enabled: true,
        available: true,
        memoryKinds: ['fact'],
        includeInferred: false,
      },
    ],
    samples: [],
  }
}

const mockRoster = {
  frontDoor: {
    key: 'secretary',
    category: 'core',
    defaultName: '阿序',
    name: '阿序',
    defaultTitle: '前台总管',
    title: '前台总管',
    badgeColor: '#2563eb',
    isFrontDoor: true,
    authorityLabel: '可改事项',
    charter: '统一接待日常指令、协调团队成员并汇报结果。',
    responsibilities: ['接手每日待办与日程安排', '必要时交办给专业副手'],
    guardrails: ['不擅自删除历史记录', '高风险改动前先确认'],
    contextRecipe: ['L1 角色身份与规则', 'L2 当日事项摘要', 'L3 当前现场'],
    workspaceRoute: '/',
    workspaceLabel: '首页',
    preferredTier: 'reasoning',
    standingRules: ['先给结论表格'],
    prompts: [{ name: 'secretary_system.txt', hash: 'abcdef1234567890', text: 'You are the front-door secretary.' }],
    stats7d: { calls: 42, inputTokens: 12000, cachedTokens: 9000, cacheHitRatePct: 75, cost: 1.25, cacheSavings: 0.88 },
  },
  core: [
    {
      key: 'secretary',
      category: 'core',
      defaultName: '阿序',
      name: '阿序',
      defaultTitle: '前台总管',
      title: '前台总管',
      badgeColor: '#2563eb',
      isFrontDoor: true,
      authorityLabel: '可改事项',
      charter: '统一接待日常指令、协调团队成员并汇报结果。',
      responsibilities: ['接手每日待办与日程安排', '必要时交办给专业副手'],
      guardrails: ['不擅自删除历史记录', '高风险改动前先确认'],
      contextRecipe: ['L1 角色身份与规则', 'L2 当日事项摘要', 'L3 当前现场'],
      workspaceRoute: '/',
      workspaceLabel: '首页',
      preferredTier: 'reasoning',
      standingRules: ['先给结论表格'],
      prompts: [{ name: 'secretary_system.txt', hash: 'abcdef1234567890', text: 'You are the front-door secretary.' }],
      stats7d: { calls: 42, inputTokens: 12000, cachedTokens: 9000, cacheHitRatePct: 75, cost: 1.25, cacheSavings: 0.88 },
    },
  ],
  shopkeepers: [],
  areas: [],
}

test('role playbook puts people first, folds tier & prompts into advanced, and models hub surfaces override notice', async ({ page }) => {
  const st = baseState()
  let savedTier = 'reasoning'

  await page.route('**/v1/**', async (route) => {
    const url = new URL(route.request().url())
    const p = url.pathname
    if (p === '/v1/workspace') return route.fulfill({ json: st })
    if (p === '/v1/workspace/roles') return route.fulfill({ json: mockRoster })
    if (p === '/v1/workspace/roles/secretary' && route.request().method() === 'PUT') {
      const body = route.request().postDataJSON() as { preferredTier?: string }
      savedTier = body.preferredTier ?? ''
      return route.fulfill({ json: { ok: true } })
    }
    if (p === '/v1/workspace/situation') return route.fulfill({ status: 404, json: { error: 'not_found' } })
    if (p === '/v1/models/pool') {
      return route.fulfill({
        json: {
          editable: false,
          providers: [{ id: 'codex', name: 'Codex', protocol: 'openai', model: 'gpt-5', tier: 'balanced', local: false, uncensored: false, vision: true, search: false, input_usd_per_million: 10, output_usd_per_million: 20, cost_mode: 'paid', enabled: true, available: true, key_configured: true, managed: false }],
          routing: { auto_enabled: true, prefer_local_background: true, budget_downgrade_pct: 80 },
          previews: [],
        },
      })
    }
    if (p === '/v1/chatgpt/account') return route.fulfill({ json: { connected: false } })
    if (p === '/v1/chatgpt/direct/account') return route.fulfill({ json: { enabled: false, connected: false } })
    if (p === '/v1/models/openai') return route.fulfill({ json: { text: { configured: false }, embedding: { configured: false } } })
    return route.fulfill({ json: {} })
  })

  await page.goto('/settings?tab=team')
  await expect(page.getByRole('heading', { name: '平行世界线（大厅与项目工作区）' })).toBeVisible()
  await expect(page.getByText('档位：深度推理')).toBeVisible()

  // Open 阿序 playbook
  await page.getByRole('button', { name: '岗位说明书' }).first().click()
  const sheet = page.getByRole('dialog')
  await expect(sheet).toBeVisible()
  await expect(sheet.getByText('打开「首页」')).toBeVisible()
  await expect(sheet.getByText('推门进')).toHaveCount(0)
  await expect(sheet.getByText('近 7 天接单调用')).toHaveCount(0)
  await expect(sheet.getByText('缓存已省费用')).toHaveCount(0)

  // Tier select and raw prompts are hidden inside the default-collapsed advanced fold
  await expect(sheet.locator('#role-tier-select')).toHaveCount(0)
  await expect(sheet.getByText('sha256:')).toHaveCount(0)

  // Expand Advanced fold
  await sheet.getByRole('button', { name: /高级：算力档位与底层说明书/ }).click()
  await expect(sheet.locator('#role-tier-select')).toBeVisible()
  await expect(sheet.getByText(/单独设定档位时，会优先于「模型与预算」里的场景指定/)).toBeVisible()
  await expect(sheet.getByRole('link', { name: '在观察面板看 ›' })).toBeVisible()

  await sheet.locator('#role-tier-select').selectOption('fast')
  await sheet.getByRole('button', { name: '保存档位偏好' }).click()
  await expect.poll(() => savedTier).toBe('fast')

  // Jump via link to Models & Budget and verify override notice is surfaced
  await sheet.getByRole('link', { name: '去模型与预算 ›' }).click()
  await expect(page).toHaveURL(/\/settings\?tab=models/)
  await expect(page.getByRole('note')).toContainText('有 1 个角色设了自己的档位')
  await expect(page.getByRole('note').getByRole('link', { name: '查看 ›' })).toHaveAttribute('href', '/settings?tab=team')

  await page.setViewportSize({ width: 390, height: 844 })
  await noSidewaysScroll(page)
})
