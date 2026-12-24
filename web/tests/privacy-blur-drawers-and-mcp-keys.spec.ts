import { test, expect } from '@playwright/test'
import type { State } from '../src/domain/types'

test('anti-shoulder-surf blur toggle, 4-drawer privacy switcher, and /inputs MCP keys DApp card & drawer work cleanly', async ({ page }) => {
  const commands: Array<Record<string, unknown>> = []
  const mcpKeys: Array<Record<string, unknown>> = []

  const state: State = {
    version: 1,
    revision: 1,
    budgetUsage: 0,
    memoryTotal: 2,
    notices: [],
    settings: { timezone: 'UTC', dailyBudget: 20, autoAccept: false, wakeIdeas: true, followUps: true, dailyReviewAt: '21:00' },
    projects: [],
    tasks: [],
    ideas: [],
    docs: [],
    runs: [],
    candidates: [],
    memories: [
      {
        id: 'mem-work',
        kind: 'fact',
        text: '项目采用 Postgres halfvec(3072) 影子索引。',
        recordVersion: 1,
        pinned: false,
        exposure: 1,
        lastUsedAt: '2026-12-24T01:00:00Z',
        visibleTo: [],
        sources: [],
        versions: [{ at: '2026-12-24T01:00:00Z', by: 'user', text: '项目采用 Postgres halfvec(3072) 影子索引。' }],
        privacyDrawer: 'work',
        sensitivityScore: 0.35,
      },
      {
        id: 'mem-vault',
        kind: 'fact',
        text: '主库恢复助记词已存入离线冷备。',
        recordVersion: 1,
        pinned: true,
        exposure: 1,
        lastUsedAt: '2026-12-24T01:00:00Z',
        visibleTo: [],
        sources: [],
        versions: [{ at: '2026-12-24T01:00:00Z', by: 'user', text: '主库恢复助记词已存入离线冷备。' }],
        privacyDrawer: 'vault',
        sensitivityScore: 0.96,
        privacyManual: true,
      },
    ],
    sources: [],
    jobs: [],
    activity: [],
    excludedMemories: {},
    agents: [],
    samples: [],
  }

  await page.route((url) => url.pathname.startsWith('/v1/'), (route) => {
    const u = new URL(route.request().url())
    const p = u.pathname
    const method = route.request().method()

    if (p === '/v1/workspace') return route.fulfill({ json: state })
    if (p === '/v1/workspace/commands' && method === 'POST') {
      const body = route.request().postDataJSON() as Record<string, unknown>
      commands.push(body)
      if (body.type === 'setMemoryPrivacyDrawer') {
        const target = state.memories.find((m) => m.id === body.id)
        if (target) {
          target.privacyDrawer = body.drawer as 'public' | 'work' | 'private' | 'vault'
          target.privacyManual = true
          state.revision += 1
        }
      }
      return route.fulfill({ json: state })
    }
    if (p === '/v1/workspace/memories') {
      const drawer = u.searchParams.get('drawer')
      const items = drawer ? state.memories.filter((m) => (m.privacyDrawer ?? 'work') === drawer) : state.memories
      return route.fulfill({ json: { items, total: items.length, next: '' } })
    }
    if (p.startsWith('/v1/workspace/memories/')) {
      const id = decodeURIComponent(p.replace('/v1/workspace/memories/', ''))
      const found = state.memories.find((m) => m.id === id)
      return found ? route.fulfill({ json: found }) : route.fulfill({ status: 404, json: { error: 'not_found' } })
    }
    if (p === '/v1/workspace/mcp-keys') {
      if (method === 'POST') {
        const body = route.request().postDataJSON() as { name: string; allowedDrawers: string[]; allowWrite: boolean }
        const created = {
          id: 'key-1',
          name: body.name,
          allowedDrawers: body.allowedDrawers,
          allowWrite: body.allowWrite,
          keyPrefix: 'pcas_mcp_ab12',
          createdAt: '2026-12-24T02:00:00Z',
        }
        mcpKeys.push(created)
        return route.fulfill({ status: 201, json: { key: created, token: 'pcas_mcp_ab12_secret_token_demo' } })
      }
      return route.fulfill({ json: { keys: mcpKeys } })
    }
    if (p.startsWith('/v1/workspace/mcp-keys/') && method === 'DELETE') {
      mcpKeys.length = 0
      return route.fulfill({ status: 204, body: '' })
    }
    if (p === '/v1/connectors') return route.fulfill({ json: [] })
    return route.fulfill({ json: { items: [] } })
  })

  // 1. Top nav keeps exact 4 items while top-right privacy blur toggle works.
  await page.goto('/library')
  const topNav = page.getByRole('navigation', { name: '导航' })
  await expect(topNav.locator('a, button')).toHaveCount(4)

  const blurBtn = page.getByRole('button', { name: '防社死隐私模糊' })
  await expect(blurBtn).toHaveAttribute('aria-pressed', 'false')
  await blurBtn.click()
  await expect(blurBtn).toHaveAttribute('aria-pressed', 'true')
  await expect(page.locator('html')).toHaveAttribute('data-privacy-blur', 'on')

  // 2. Vault badge shows on vault memory and MemorySheet switches privacy drawer cleanly.
  const vaultRow = page.locator('.mem-entry').filter({ hasText: '主库恢复助记词' })
  await expect(vaultRow).toContainText('保险箱')
  await blurBtn.click()

  const workRow = page.locator('.mem-entry').filter({ hasText: 'halfvec(3072)' })
  await workRow.click()
  const memSheet = page.getByRole('dialog')
  await expect(memSheet.getByText('敏感分 0.35')).toBeVisible()
  await memSheet.getByRole('radio', { name: '私人' }).click()
  await expect.poll(() => commands.length).toBe(1)
  expect(commands[0]).toMatchObject({ type: 'setMemoryPrivacyDrawer', id: 'mem-work', drawer: 'private' })
  await page.keyboard.press('Escape')

  // 3. /inputs DApp card opens MCP Keys SideSheet, creates a public+work key, and revokes it.
  await page.goto('/inputs')
  await expect(page.getByRole('heading', { name: '写代码工具 (MCP)' })).toBeVisible()
  await page.getByRole('button', { name: '管理 MCP 钥匙' }).click()
  const mcpSheet = page.getByRole('dialog')
  await expect(mcpSheet.getByRole('heading', { name: '写代码工具接入 (MCP)' })).toBeVisible()
  await mcpSheet.getByLabel('MCP 钥匙名称').fill('Claude Code · 本地终端')
  await mcpSheet.getByRole('button', { name: '签发 MCP 钥匙' }).click()
  await expect(mcpSheet.getByText('pcas_mcp_ab12_secret_token_demo', { exact: true })).toBeVisible()
  await expect(mcpSheet.getByText('Claude Code · 本地终端').first()).toBeVisible()
  await mcpSheet.getByRole('button', { name: '吊销 Claude Code · 本地终端' }).click()
  await expect(mcpSheet.getByText('尚未签发 MCP 钥匙')).toBeVisible()
})
