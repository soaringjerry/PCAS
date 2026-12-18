import { readFileSync } from 'node:fs'
import { expect, test } from '@playwright/test'
import { replayBundle, roundReplay, roundPayload, SECRET_LABEL } from './support/observe-replay'
import { NOW, USAGE_ID, CALL_ID, OLD_CALL, usageCall, payload, baseState, mockApi, mockTrace, cacheReport } from './support/observe-trace'
import { noSidewaysScroll } from './support/layout'

function memory(id: string, text: string, drawer: 'public' | 'work' | 'private' | 'vault', score: number, manual = false) {
  return {
    id, text, kind: 'fact', epistemic: 'confirmed', recordVersion: 1, pinned: false, sources: [],
    versions: [{ at: NOW, by: 'user', text }], visibleTo: [], exposure: 1, lastUsedAt: NOW,
    privacyDrawer: drawer, sensitivityScore: score, privacyManual: manual,
  }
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
  await expect(tabs.getByRole('tab')).toHaveText([/^组装\s*\d*$/, /^依据\s*\d*$/, '输入输出', '完整 JSON', '回放'])
  await expect(tabs.getByRole('tab', { name: /回放/ })).toHaveAttribute('aria-selected', 'true')

  const stage = page.getByRole('region', { name: /慢动作回放/ })
  const scrub = page.getByRole('slider', { name: '回放进度' })
  await expect(page.getByText('回放：下周安排')).toBeVisible()
  await expect(scrub).toHaveAttribute('aria-valuetext', /装配 · 第 5\/5 段/)
  await expect(page.locator('.rp-canvas')).toHaveAttribute('data-orientation', 'horizontal')
  await expect(page.locator('.rp-chapter')).toHaveCount(5)

  const canvasBox = (await page.locator('.rp-svg').boundingBox())!
  expect(canvasBox.height).toBeGreaterThanOrEqual(360)
  expect(canvasBox.height).toBeLessThanOrEqual(520)
  await expect(page.locator('[data-node-id="q"] circle.rp-star')).toBeVisible()
  await expect(page.locator('.rp-orbits circle').first()).toBeVisible()
  await expect(page.locator('[data-edge-id="x1"] .rp-edge-line')).toHaveAttribute('d', / Q /)
  await expect(page.getByRole('button', { name: '节点：BP1 系统与工具' })).toBeVisible()

  // Privacy shield burst: the vault edge stops early in red, and the raw vault label never renders.
  const vaultEdge = page.getByRole('img', { name: /保险箱拦截/ })
  await expect(vaultEdge).toHaveAttribute('data-blocked', 'vault')
  await expect(vaultEdge.locator('.rp-shield')).toHaveCount(1)
  await expect(page.locator('.rp-svg')).not.toContainText(SECRET_LABEL)
  // system_self lane: violet orbit and a perpendicular stop barrier.
  await expect(page.locator('.rp-self-band')).toContainText('system_self')
  const selfEdge = page.getByRole('img', { name: /自我泳道终止/ })
  await expect(selfEdge).toHaveAttribute('data-blocked', 'self_terminal')
  await expect(selfEdge.locator('.rp-barrier line')).toHaveCount(2)
  await page.getByRole('button', { name: /self_notes/ }).click()
  await expect(page.getByRole('list', { name: '自我泳道笔记' })).toContainText('自我泳道笔记不进入回答')

  const vault = page.getByRole('button', { name: '节点：保险箱条目' })
  await expect(vault.locator('title')).toHaveText('保险箱条目')
  expect(await page.locator('.rp-svg').evaluate((svg) => svg.outerHTML)).not.toContain(SECRET_LABEL)
  await vault.click()
  await expect(page.locator('.rp-inspector-title')).toHaveText(SECRET_LABEL)
  await expect(page.locator('.rp-svg')).not.toContainText(SECRET_LABEL)
  await page.keyboard.press('Escape')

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
  await page.getByRole('list', { name: '回放章节' }).getByRole('button', { name: /隐私检查/ }).click()
  await expect(scrub).toHaveAttribute('aria-valuetext', /守门 · 第 3\/5 段/)
  await stage.focus()
  await page.keyboard.press('3')
  await expect(page.getByRole('button', { name: '2x' })).toHaveAttribute('aria-pressed', 'true')
  await page.keyboard.press('2')
  await expect(page.getByRole('button', { name: '1x' })).toHaveAttribute('aria-pressed', 'true')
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
  await page.getByRole('list', { name: '回放章节' }).getByRole('button', { name: /提示词组装/ }).click()

  // Inspector drawer; Esc closes it without leaving the workbench.
  await page.getByRole('button', { name: '节点：组会' }).click()
  const inspector = page.getByRole('complementary', { name: '节点详情' })
  await expect(inspector).toContainText('组会')
  await expect(inspector).toContainText('保留')
  await page.keyboard.press('Escape')
  await expect(inspector).toHaveCount(0)
  await expect(page).toHaveURL(new RegExp(`/observe/trace/${USAGE_ID}`))

  // JEV sieve: verdict badges, dropped tray.
  await page.mouse.move(0, 0)
  await expect(page.locator('[data-node-id="d1"]')).toHaveCSS('opacity', '0.22')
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

test('replay star map zooms, pans, resets, spotlights neighbors and exits fullscreen one layer at a time', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 800 })
  await mockTrace(page, { replay: 0, xray: [], all: [] })
  await page.goto(`/observe/trace/${USAGE_ID}?tab=replay`)
  const camera = page.locator('.rp-camera')
  const tools = page.getByRole('group', { name: '星图缩放与全屏控制' })
  await expect(tools).toContainText('100%')
  const initial = await camera.getAttribute('transform')
  await tools.getByRole('button', { name: '放大' }).click()
  await expect(tools).toContainText('120%')
  await tools.getByRole('button', { name: '缩小' }).click()
  await expect(tools).toContainText('100%')
  const svg = page.locator('.rp-svg')
  await svg.scrollIntoViewIfNeeded()
  const box = (await svg.boundingBox())!
  await page.mouse.move(box.x + 12, box.y + 12)
  await page.mouse.wheel(0, -90)
  await expect(tools).toContainText('113%')
  const zoomed = await camera.getAttribute('transform')
  await page.mouse.down()
  await page.mouse.move(box.x + 60, box.y + 46, { steps: 5 })
  await page.mouse.up()
  await expect(camera).not.toHaveAttribute('transform', zoomed!)
  await tools.getByRole('button', { name: '适应画布' }).click()
  await expect(camera).toHaveAttribute('transform', initial!)
  await tools.getByRole('button', { name: '全屏' }).click()
  await expect(page.locator('.rp-stage')).toHaveCSS('position', 'fixed')
  const entity = page.getByRole('button', { name: '节点：组会' })
  await entity.hover()
  await expect(page.locator('[data-node-id="e2"]')).toHaveCSS('opacity', '0.16')
  await expect(page.locator('[data-node-id="q"]')).toHaveCSS('opacity', '1')
  await entity.click()
  await page.locator('.rp-links').getByRole('button', { name: /隐私守门/ }).click()
  await expect(page.locator('.rp-inspector-title')).toHaveText('隐私守门')
  await page.keyboard.press('Escape')
  await expect(page.locator('.rp-inspector')).toHaveCount(0)
  await expect(tools.getByRole('button', { name: '退出全屏' })).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(tools.getByRole('button', { name: '全屏' })).toBeVisible()
  await expect(page).toHaveURL(new RegExp(`/observe/trace/${USAGE_ID}`))
})

test('dense replay opens overflow stars without exposing a vault label in the tray', async ({ page }) => {
  await mockTrace(page, { replay: 0, xray: [], all: [] })
  const bundle = replayBundle()
  const extras = Array.from({ length: 36 }, (_, i) => ({
    id: 'extra' + i, stage: 'expand', atMs: 1100, label: i ? '条目' + i : SECRET_LABEL, drawer: i ? 'public' : 'vault',
  }))
  await page.route('**/usage/calls/*/replay', (route) => route.fulfill({ json: {
    ...bundle, nodes: [...bundle.nodes, ...extras, { ...extras[0], id: 'hidden', label: SECRET_LABEL }],
  } }))
  await page.goto(`/observe/trace/${USAGE_ID}?tab=replay`)
  await page.getByRole('button', { name: /记忆展开 .*31 更多/ }).click()
  const tray = page.locator('.rp-overflow')
  await expect(tray).not.toContainText(SECRET_LABEL)
  await tray.getByRole('button', { name: '保险箱条目' }).click()
  await expect(page.locator('.rp-inspector-title')).toHaveText(SECRET_LABEL)
})

// ---------- Observe v4: Cache X-ray ----------

test('legacy cache links open prompt assembly and focus its cache report', async ({ page }) => {
  await mockTrace(page, { replay: 0, xray: [], all: [] })
  await page.goto(`/observe/trace/${USAGE_ID}?tab=cache`)
  const section = page.getByRole('region', { name: '缓存 X 光' })
  await expect(page.getByRole('tab', { name: /组装/ })).toHaveAttribute('aria-selected', 'true')
  await expect(section).toBeFocused()
  await expect(page.locator('.obs-rounds')).toHaveCount(0)
  await expect(section.getByRole('meter')).toBeInViewport()
  await expect(page.getByRole('list', { name: 'Prompt 组装分层' })).toBeVisible()
  await page.setViewportSize({ width: 390, height: 844 })
  await expect(page.getByRole('tab', { name: /组装/ })).toHaveAttribute('aria-selected', 'true')
})

test('the replay fracture opens the cache section of prompt assembly on mobile', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  const log = { replay: 0, xray: [] as string[], all: [] as string[] }
  await mockTrace(page, log)
  await page.route('**/usage/calls/*/replay', (route) => route.fulfill({
    json: { ...replayBundle(), cacheXRay: cacheReport(null) },
  }))
  await page.goto(`/observe/trace/${USAGE_ID}?tab=replay`)
  const ruler = page.getByRole('region', { name: '回放装配标尺' })
  const fracture = ruler.getByRole('button', { name: /缓存断点：第 7342 字节/ })
  await expect(fracture).toBeVisible()
  expect(log.xray).toHaveLength(0)
  await fracture.click()
  await expect(page.getByRole('tab', { name: /组装/ })).toHaveAttribute('aria-selected', 'true')
  await expect(page.getByRole('region', { name: '缓存 X 光' })).toBeFocused()
  await expect(page.getByRole('region', { name: '缓存诊断结论' })).toBeInViewport()
  await expect(page.getByRole('region', { name: '首个分叉位置差异' })).toBeVisible()
  await noSidewaysScroll(page, 'replay fracture jump')
})

test('prompt assembly shows verdict, dual-track ruler fracture, exact diff, waterfall and switches baseline', async ({ page, context }) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write'])
  const log = { replay: 0, xray: [] as string[], all: [] as string[] }
  await mockTrace(page, log)
  await page.goto(`/observe/trace/${USAGE_ID}?tab=replay`)
  await page.getByRole('tab', { name: /组装/ }).click()

  const banner = page.getByRole('region', { name: '缓存诊断结论' })
  await expect(banner).toContainText('历史段第 9 行的时间戳变了')
  await expect(banner).toContainText('73%')
  await expect(banner.getByRole('meter')).toHaveAttribute('aria-valuenow', '73')
  await expect(banner.locator('.cx-gauge-value')).toHaveAttribute('stroke-dasharray', '73 100')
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
  const oldBar = (await ruler.getByRole('img', { name: /^上一次/ }).boundingBox())!
  expect(marker.y).toBeLessThanOrEqual(oldBar.y)
  expect(marker.y + marker.height).toBeGreaterThanOrEqual(bar.y + bar.height)
  await expect(ruler.locator('.cx-axis')).toContainText('10,000 B')
  await expect(ruler.locator('.cx-legend-seg').first()).toContainText('40.0%')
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
  await expect(waterfall.locator('tbody tr').first()).toContainText('70%')
  const widths = await waterfall.locator('.cx-wf-bar').first().evaluate((el) =>
    [...el.children].map((part) => Math.round(part.getBoundingClientRect().width * 100 / el.getBoundingClientRect().width)))
  expect(widths).toEqual([70, 20, 10])

  const layers = page.getByRole('list', { name: 'Prompt 组装分层' })
  const search = page.getByRole('searchbox', { name: '在 Prompt 组装层中搜索' })
  await expect(layers).toBeVisible()
  const waterfallBox = (await waterfall.boundingBox())!
  expect((await search.boundingBox())!.y).toBeGreaterThan(waterfallBox.y + waterfallBox.height)
  await search.fill('下周')
  await expect(layers).toContainText('命中 1')
  await page.getByRole('button', { name: '按花费' }).click()
  await expect(page.getByRole('button', { name: '按花费' })).toHaveAttribute('aria-pressed', 'true')

  const picker = page.getByRole('group', { name: '对比基线' })
  await expect(picker.getByRole('button', { name: '自动：上一轮' })).toHaveAttribute('aria-pressed', 'true')
  await picker.getByLabel('选择对比基线调用').selectOption(OLD_CALL)
  await expect(banner).toContainText('和更早一次相比')
  await expect(search).toHaveValue('下周')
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
  await page.getByRole('tablist', { name: '解剖详情页签' }).getByRole('tab', { name: /组装/ }).click()
  await expect(page.getByText('这次调用暂时没有缓存 X 光数据')).toBeVisible()
  const section = page.getByRole('region', { name: '缓存 X 光' })
  expect((await section.boundingBox())!.height).toBeLessThan(40)
  await expect(page.getByRole('searchbox', { name: '在 Prompt 组装层中搜索' })).toBeInViewport()
  await expect(page.getByRole('list', { name: 'Prompt 组装分层' })).toBeVisible()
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
  await expect(mobileTabs.getByRole('tab')).toHaveText(['经过', /^组装(?: \(\d+\))?$/, '依据', '原文', '回放'])
  await expect(mobileTabs.getByRole('tab', { name: '回放' })).toHaveAttribute('aria-selected', 'true')
  await expect(page.locator('.rp-canvas')).toHaveAttribute('data-orientation', 'vertical')
  await expect(page.getByRole('img', { name: /保险箱拦截/ })).toBeVisible()
  await noSidewaysScroll(page, 'replay tab')
  await page.getByRole('button', { name: '节点：组会' }).click()
  await expect(page.getByRole('complementary', { name: '节点详情' })).toBeVisible()
  await noSidewaysScroll(page, 'replay inspector')

  await mobileTabs.getByRole('tab', { name: /组装/ }).click()
  await expect(page.getByRole('region', { name: '缓存诊断结论' })).toBeVisible()
  await expect(page.getByRole('region', { name: '首个分叉位置差异' })).toBeVisible()
  await expect(page.getByRole('region', { name: '逐轮缓存瀑布' }).locator('thead')).toBeHidden()
  await expect(page.getByRole('list', { name: 'Prompt 组装分层' })).toBeVisible()
  await noSidewaysScroll(page, 'prompt assembly with cache X-ray')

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
  await page.getByRole('tablist', { name: '解剖详情页签' }).getByRole('tab', { name: /组装/ }).click()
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

test('round stars link to the exact appended messages in searchable prompt assembly', async ({ page, context }) => {
  const errors: string[] = []
  page.on('pageerror', (e) => errors.push(e.message))
  await context.grantPermissions(['clipboard-read', 'clipboard-write'])
  await mockTrace(page, { replay: 0, xray: [], all: [] })
  const trace = roundPayload()
  await page.route('**/usage/calls/*/replay', (route) => route.fulfill({ json: roundReplay() }))
  await page.route('**/model-calls/*/payload', (route) => route.fulfill({ json: { ...payload, ...trace } }))
  await page.goto(`/observe/trace/${USAGE_ID}?tab=replay`)
  await expect(page.locator('.rp-chapter')).toHaveCount(6)
  const boxes = await page.locator('.rp-node, .rp-more').evaluateAll((stars) => stars.map((n) => n.getBoundingClientRect().toJSON()))
  for (const [i, a] of boxes.entries()) {
    expect(boxes.slice(i + 1).some((b) => a.left < b.right && a.right > b.left && a.top < b.bottom && a.bottom > b.top)).toBe(false)
  }
  await expect(page.locator('.rp-chapter').last()).toContainText('多轮查证')
  await expect(page.locator('.rp-core')).toHaveText(['R1', 'R2', 'R3'])
  await expect(page.locator('.rp-satellite')).toHaveCount(2)
  await expect(page.locator('[data-via="append"]')).toHaveCount(2)
  await expect(page.locator('.rp-svg')).not.toContainText('唯一回传标记')
  await expect(page.locator('[data-node-id="round-2"]')).toContainText('BP+')
  const inspector = page.locator('.rp-inspector')
  await page.locator('[data-node-id="tool-2-1"]').click()
  await expect(inspector).toContainText('执行失败')
  await expect(inspector).toContainText('480 B')
  await expect(inspector).toContainText('42 ms')
  await inspector.getByRole('button', { name: '关闭节点详情' }).click()
  await page.locator('[data-node-id="round-2"]').click()
  await expect(inspector).toContainText('2000 tok')
  await expect(inspector).toContainText('80%')
  await expect(inspector).toContainText('1600 / 100 tok')
  await inspector.getByRole('button', { name: /在「组装」中查看第 2 轮/ }).click()

  await expect(page.getByRole('tab', { name: /组装/ })).toHaveAttribute('aria-selected', 'true')
  await expect(page.getByRole('region', { name: '缓存诊断结论' })).toBeVisible()
  const timeline = page.getByRole('region', { name: '多轮过程与每轮组装' })
  await expect(timeline.locator('.obs-round-card > summary strong')).toHaveText(['第 1 轮', '第 2 轮', '第 3 轮'])
  const second = timeline.locator('#obs-round-2')
  await expect(second.locator(':scope > summary')).toBeInViewport()
  await expect(second).toHaveJSProperty('open', true)
  await expect(second).toContainText('移动缓存断点 ✓')
  const appendix = second.locator('.obs-round-append')
  await expect(appendix).toContainText('本轮末尾追加（来自第 1 轮）')
  await expect(appendix).toContainText('先查已有记录')
  const call = trace.requestMeta.roundTranscripts![0].toolCalls[0]
  await expect(appendix.locator('pre')).toHaveText(['先查已有记录', call.arguments, call.output])
  await expect(appendix).toContainText('已截断')
  await appendix.getByRole('button', { name: /role: tool/ }).click()
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(call.output)
  await expect(second).toContainText('示例读取错误')
  await expect(page.getByRole('list', { name: 'Prompt 组装分层' })).toBeVisible()
  await page.getByRole('searchbox', { name: '在 Prompt 组装层中搜索' }).fill('唯一回传标记')
  await expect(page.locator('.obs-prompt-toolbar .obs-search-hits')).toHaveText('1 处')
  await expect(second.locator('mark')).toHaveText('唯一回传标记')
  await page.setViewportSize({ width: 390, height: 844 })
  await noSidewaysScroll(page, 'round messages and tool output')
  expect(await second.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
  await page.getByRole('button', { name: '清空搜索' }).click()
  await timeline.getByRole('button', { name: /对话历史/ }).click()
  await expect(page.locator('.obs-acc-card.open').filter({ hasText: '约定时间' })).toBeInViewport()
  expect(errors).toEqual([])
})

test('legacy rounds show recorded usage and summaries without invented tool messages', async ({ page }) => {
  await mockTrace(page, { replay: 0, xray: [], all: [] })
  await page.route('**/model-calls/*/payload', (route) => route.fulfill({ json: { ...payload, ...roundPayload(true) } }))
  await page.goto(`/observe/trace/${USAGE_ID}?tab=prompt`)
  await expect(page.locator('.obs-round-card')).toHaveCount(3)
  await expect(page.locator('#obs-round-1')).toContainText('找到两条记录')
  await page.locator('#obs-round-2 > summary').click()
  await expect(page.locator('#obs-round-2')).toContainText('未保存上一轮的追加原文')
  await expect(page.locator('#obs-round-2')).toContainText('命中率 80%')
  await expect(page.locator('.obs-round-append')).toHaveCount(0)
})
