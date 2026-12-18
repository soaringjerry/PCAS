import { expect, test } from '@playwright/test'
import type { State } from '../src/domain/types'
import { noSidewaysScroll, singleMainLandmark } from './support/layout'

test.beforeEach(async ({ page }) => {
  const state: State = {
    version: 1,
    revision: 1,
    budgetUsage: 0,
    memoryTotal: 0,
    notices: [],
    settings: { timezone: 'Asia/Shanghai', city: '上海', dailyBudget: 20, autoAccept: false, wakeIdeas: true, followUps: true, dailyReviewAt: '21:00' },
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

  await page.route('**/v1/**', async (route) => {
    const url = new URL(route.request().url())
    const p = url.pathname
    if (p === '/v1/workspace') return route.fulfill({ json: state })
    if (p === '/v1/connectors') {
      return route.fulfill({
        json: [
          { id: 'c1', name: 'UNSW 课表', kind: 'calendar_ics', url: 'https://cal.example/u.ics', enabled: true, version: 1, interval_seconds: 1800, status: 'idle', imported: 12, gaps: [] },
        ],
      })
    }
    if (p === '/v1/connectors/google/status') {
      return route.fulfill({
        json: {
          configured: true,
          connected: true,
          email: 'me@gmail.example',
          accounts: [{ email: 'me@gmail.example', primary: true, lastSyncImported: 18, lastSyncFetched: 20, lastSyncDuplicates: 2, lastSyncFailed: 0 }],
          gmailQuery: 'newer_than:30d',
          maxResults: 100,
          autoSync: true,
          syncIntervalMinutes: 15,
          syncAttachments: true,
          syncCalendar: true,
          autoCreateStudio: true,
          redirectUri: 'http://127.0.0.1/v1/connectors/google/callback',
        },
      })
    }
    if (p === '/v1/connectors/google/messages') {
      return route.fulfill({
        json: {
          total: 1,
          extractedCount: 1,
          processingCount: 0,
          failedCount: 0,
          items: [
            { id: 'src-1', version: 1, title: 'CS101 作业通知', from: 'prof@uni.edu', excerpt: '周五前提交', expressedAt: '2026-12-09T01:00:00Z', memoryCount: 2, jobState: 'done', attachments: [], derivedCount: 0, gaps: [] },
          ],
        },
      })
    }
    if (p === '/v1/connectors/google/calendars') {
      return route.fulfill({ json: { items: [{ id: 'primary', summary: '主日历', primary: true, selected: true }] } })
    }
    if (p === '/v1/workspace/calendar') {
      return route.fulfill({ json: { events: [{ id: 'e1', uid: 'u1', title: '组会', startsAt: '2026-12-10T02:00:00Z', endsAt: '2026-12-10T03:00:00Z', allDay: false, status: 'confirmed' }], conflicts: [] } })
    }
    if (p === '/v1/places/geofences') {
      return route.fulfill({ json: { items: [{ entityId: 'geo-1', name: '主图书馆', lat: -33.91, lng: 151.23, radiusM: 180 }] } })
    }
    if (p === '/v1/signals') return route.fulfill({ json: { counts: {}, total: 0, items: [] } })
    if (p === '/v1/workspace/roles' || p === '/v1/workspace/situation') return route.fulfill({ status: 404, json: {} })
    return route.fulfill({ json: {} })
  })
})

test('inputs shows clean channel status cards and opens single-purpose drawers for Gmail, calendar, sensors and connectors', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('pcas_dev_mode', '1'))
  await page.goto('/inputs')
  await singleMainLandmark(page)

  // Clean channel cards (no duplicate KPI strip, no tablist)
  await expect(page.getByRole('tablist')).toHaveCount(0)
  await expect(page.getByRole('heading', { name: 'Gmail' })).toBeVisible()
  await expect(page.getByRole('heading', { name: '日历与日程' })).toBeVisible()
  await expect(page.getByRole('heading', { name: '随身感知与常用地点' })).toBeVisible()

  // Gmail inbox drawer opens cleanly
  await page.getByRole('button', { name: /查看邮件/ }).click()
  await expect(page.getByRole('dialog')).toContainText('CS101 作业通知')
  await page.keyboard.press('Escape')

  // Gmail settings drawer opens cleanly
  await page.getByRole('button', { name: '同步设置' }).click()
  await expect(page.getByRole('dialog')).toContainText('同步范围与过滤规则')
  await page.keyboard.press('Escape')

  // Calendar drawer opens with multi-calendar picker and events
  await page.getByRole('button', { name: '查看日历与选择' }).click()
  await expect(page.getByRole('dialog')).toContainText('主日历')
  await expect(page.getByRole('dialog')).toContainText('组会')
  await page.keyboard.press('Escape')

  // Sensors drawer opens with geofences (no voice memo button inside sensors)
  await page.getByRole('button', { name: '管理地点与信号' }).click()
  await expect(page.getByRole('dialog')).toContainText('主图书馆')
  await expect(page.getByRole('dialog')).not.toContainText('语音备忘')
  await page.keyboard.press('Escape')

  await page.setViewportSize({ width: 390, height: 844 })
  await noSidewaysScroll(page, 'inputs channel cards 390px')
})

test('Gmail links to independent sender setup and OAuth returns directly to Butler', async ({ page }) => {
  let sender = { configured: false, connected: false, email: '', redirectUri: 'https://pcas.example/v1/connectors/google-sender/callback' }
  await page.route('**/v1/connectors/google-sender/**', async (route) => {
    const request = route.request()
    const path = new URL(request.url()).pathname
    if (path.endsWith('/config')) {
      expect(request.method()).toBe('PUT')
      expect(request.postDataJSON()).toEqual({ clientId: 'sender-id', clientSecret: 'sender-secret' })
      sender.configured = true
    } else if (path.endsWith('/auth-url')) {
      expect(request.method()).toBe('POST')
      sender = { ...sender, connected: true, email: 'outgoing@example.org' }
      return route.fulfill({ json: { authUrl: '/inputs?googleSender=connected', redirectUri: sender.redirectUri } })
    } else if (path.endsWith('/disconnect')) {
      expect(request.method()).toBe('POST')
      sender = { ...sender, connected: false, email: '' }
    } else {
      expect(path).toBe('/v1/connectors/google-sender/status')
      expect(request.method()).toBe('GET')
    }
    return route.fulfill({ json: sender })
  })
  await page.goto('/inputs?panel=gmail-settings')
  const dialog = page.getByRole('dialog')
  await dialog.getByRole('button', { name: /设置独立发信授权/ }).click()
  await expect(page).toHaveURL(/\/inputs\?panel=butler$/)
  await expect(dialog).toContainText(sender.redirectUri)
  await dialog.getByLabel('Client ID').fill('sender-id')
  await dialog.getByLabel('Client Secret').fill('sender-secret')
  await dialog.getByRole('button', { name: '保存发信配置' }).click()
  await dialog.getByRole('button', { name: '授权 Gmail 发信' }).click()
  await expect(dialog).toContainText('outgoing@example.org')
  await expect(page).toHaveURL(/\/inputs\?panel=butler$/)
  await dialog.getByRole('button', { name: '断开发信授权' }).click()
  await page.getByRole('button', { name: '确认断开' }).click()
  await expect(dialog.getByRole('button', { name: '授权 Gmail 发信' })).toBeEnabled()
  await page.keyboard.press('Escape')
  await expect(page.getByRole('button', { name: /查看邮件/ })).toBeVisible()
})

test('Butler patrol and approvals use the latest reviewed revision and do not replay uncertain sends', async ({ page }) => {
  const base = '/v1/workspace/butler/actions'
  const email = {
    id: 'mail', kind: 'email_reply_draft', state: 'awaiting_approval', revision: 1, callbackToken: 'a'.repeat(32),
    subject: '回复报价', recipient: 'sales@example.org', from: 'Sales <sales@example.org>', rationale: '对方需要确认', draftBody: '原稿',
  }
  const bills = ['task', 'handled', 'ignore'].map((id) => ({
    ...email, id, kind: 'bill_expiry_alert', subject: '续费 ' + id, draftBody: '', callbackToken: id[0].repeat(32),
  }))
  const actions = [email, ...bills, { ...email, id: 'failed', subject: '未送达', state: 'failed' }]
  let approvals = 0
  let patrols = 0
  const sender = { configured: true, connected: false, email: '' }
  await page.route('**/v1/connectors/google-sender/status', (route) => route.fulfill({ json: sender }))
  await page.route(/\/v1\/workspace\/butler\/actions(\/.*)?$/, async (route) => {
    const request = route.request()
    const path = new URL(request.url()).pathname
    if (path === base) return route.fulfill({ json: { actions } })
    expect(request.method()).toBe('POST')
    if (path === base + '/patrol') {
      patrols++
      return route.fulfill({ status: 202, json: { queued: 2 } })
    }
    const [id, op] = path.slice(base.length + 1).split('/')
    const action = actions.find((a) => a.id === id)!
    expect(request.postDataJSON()).toEqual({
      revision: action.revision, callbackToken: action.callbackToken, ...(op === 'edit' && { draftBody: '核对后的正文' }),
    })
    if (op === 'edit') {
      Object.assign(action, { revision: 2, callbackToken: 'b'.repeat(32), draftBody: '核对后的正文' })
    } else if (op === 'approve') {
      approvals++
      if (approvals === 1) return route.fulfill({ status: 409, json: { error: 'gmail_send_authorization_required' } })
      action.state = 'uncertain'
      return route.fulfill({ status: 502, json: { error: 'send_uncertain' } })
    } else {
      expect(op).toBe(id)
      action.state = op === 'ignore' ? 'ignored' : 'approved'
    }
    return route.fulfill({ json: action })
  })
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/inputs')
  const channel = page.getByRole('article').filter({ hasText: 'Gmail' })
  await expect(channel).toContainText('4 项待审批')
  await channel.getByRole('button', { name: '立即巡检' }).click()
  await expect.poll(() => patrols).toBe(1)
  await channel.getByRole('button', { name: '审批与发信设置' }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByRole('button', { name: '修改草稿' }).click()
  await dialog.getByRole('textbox').fill('核对后的正文')
  await dialog.getByRole('button', { name: '保存草稿' }).click()
  await expect(dialog).toContainText('待批准回复 · 第 2 版')
  await expect(dialog).toContainText('核对后的正文')
  await dialog.getByRole('button', { name: '批准发送' }).click()
  await expect(dialog).toContainText('请先在上方授权 Gmail 发信')
  sender.connected = true
  sender.email = 'approved@example.org'
  await dialog.getByRole('button', { name: '刷新' }).click()
  await expect(dialog).toContainText(sender.email)
  await dialog.getByRole('button', { name: '批准发送' }).click()
  await expect(dialog).toContainText('发送结果未知')
  for (const [id, name] of [['task', '建待办跟进'], ['handled', '已处理'], ['ignore', '忽略']]) {
    await dialog.getByRole('article', { name: '续费 ' + id }).getByRole('button', { name }).click()
  }
  await expect(dialog).toContainText('暂无待处理')
  await dialog.getByRole('button', { name: /历史记录/ }).click()
  await expect(dialog).toContainText('发送结果未知，请先核对已发送邮件，系统不会自动重发')
  await expect(dialog).toContainText('发送失败')
  await expect(dialog.getByRole('button', { name: '批准发送' })).toHaveCount(0)
  expect(approvals).toBe(2)
  await noSidewaysScroll(page, 'Butler history 390px')
})

test('Gmail requires confirmation before enabling or starting bounded history and turns off immediately', async ({ page }) => {
  const writes: unknown[] = []
  await page.route('**/v1/connectors/google/{config,sync}', (route) => {
    const body = route.request().postDataJSON()
    writes.push(body)
    const status = { connected: true, email: body.account, ...body }
    return route.fulfill({ json: body.backfill ? { status, backfill: true, fetched: 0, imported: 0, duplicates: 0 } : status })
  })
  await page.goto('/inputs?panel=gmail-settings')
  const toggle = page.getByRole('switch', { name: /历史补捞/ })
  const modal = page.getByRole('dialog', { name: '确认历史补捞？' })
  await toggle.click()
  await expect(modal).toContainText('近 1 年')
  await expect(modal).toContainText('累计入库满 300 封')
  await expect(modal).toContainText('$4.50–$6.00')
  await expect(modal).toContainText('跳过老邮件附件下载')
  await expect(modal).toContainText('不会自动创建待办')
  await modal.getByRole('button', { name: '取消' }).click()
  await expect(toggle).not.toBeChecked()
  await page.getByRole('button', { name: '开始补捞' }).click()
  await modal.getByRole('button', { name: '取消' }).click()
  await expect(toggle).not.toBeChecked()
  expect(writes).toEqual([])

  await toggle.click()
  await modal.getByRole('button', { name: '确认开启' }).click()
  await expect(toggle).toBeChecked()
  expect(writes).toEqual([{
    account: 'me@gmail.example', fullBackfill: true, backfillWindowDays: 365, backfillMaxImports: 300, backfillAttachments: false,
  }])
  await toggle.click()
  await expect(toggle).not.toBeChecked()
  await expect(modal).toHaveCount(0)
  expect(writes[1]).toEqual({ account: 'me@gmail.example', fullBackfill: false })

  await page.getByRole('button', { name: /补捞时间范围/ }).click()
  await page.getByRole('option', { name: /不限年份/ }).click()
  await page.getByRole('button', { name: /补捞入库上限/ }).click()
  await page.getByRole('option', { name: '最多入库 100 封', exact: true }).click()
  await page.getByRole('switch', { name: /老邮件附件/ }).click()
  await page.getByRole('button', { name: '开始补捞' }).click()
  await expect(modal).toContainText('不限年份（高消耗')
  await expect(modal).toContainText('将下载老邮件附件')
  await expect(modal).toContainText('$1.50–$2.00')
  expect(writes).toHaveLength(2)
  await modal.getByRole('button', { name: '确认补捞' }).click()
  await expect.poll(() => writes.length).toBe(3)
  expect(writes[2]).toMatchObject({ account: 'me@gmail.example', backfill: true, backfillWindowDays: -1, backfillMaxImports: 100, backfillAttachments: true })
})

test('Gmail confirms a cap increase before resuming and a reset before restarting', async ({ page }) => {
  const paused = {
    connected: true, email: 'me@gmail.example', fullBackfill: true, backfillCapReached: true,
    backfillWindowDays: 90, backfillMaxImports: 300, backfillImported: 300, backfillPageToken: 'saved',
  }
  const writes: unknown[] = []
  await page.route('**/v1/connectors/google/status', route => route.fulfill({ json: paused }))
  await page.route('**/v1/connectors/google/{config,sync}', route => {
    writes.push(route.request().postDataJSON())
    const status = { ...paused, backfillCapReached: false, backfillMaxImports: 600, backfillCompletedAt: '2026-12-14T12:00:00Z', backfillPageToken: '' }
    return route.fulfill({ json: { status, backfill: true, fetched: 1, imported: 1, duplicates: 0 } })
  })
  await page.goto('/inputs?panel=gmail-settings')
  await expect(page.getByText('已达安全上限暂停（已入库 300 / 300 封）')).toBeVisible()
  const resume = page.getByRole('button', { name: '继续下一批 (+300 封)' })
  const modal = page.getByRole('dialog', { name: '确认历史补捞？' })
  await resume.click()
  await expect(modal).toContainText('近 90 天')
  await expect(modal).toContainText('累计入库满 600 封')
  await modal.getByRole('button', { name: '取消' }).click()
  expect(writes).toEqual([])
  await resume.click()
  await modal.getByRole('button', { name: '确认补捞' }).click()
  await page.getByRole('button', { name: '重新补捞' }).click()
  await expect(modal).toContainText('将从头扫描')
  expect(writes).toHaveLength(1)
  expect(writes[0]).toMatchObject({ account: paused.email, backfill: true, backfillMaxImports: 600, resetBackfill: false })
  await modal.getByRole('button', { name: '确认补捞' }).click()
  await expect.poll(() => writes.length).toBe(2)
  expect(writes[1]).toMatchObject({ backfill: true, resetBackfill: true })
})

test('X settings default to manual cost-saving mode and let the owner configure auto-sync interval', async ({ page }) => {
  let xStatus = {
    configured: true,
    clientConfigured: true,
    tokenConfigured: true,
    envToken: false,
    connected: true,
    redirectUri: 'https://pcas.example/v1/connectors/x/callback',
    syncPosts: true,
    syncBookmarks: true,
    syncLikes: true,
    autoSync: false,
    syncIntervalMinutes: 1440,
    maxResults: 100,
    accounts: [{ userId: '7', username: 'alice', mode: 'oauth', streams: ['posts', 'bookmarks', 'likes'], imported: 12, lastSyncAt: '2026-12-16T08:00:00Z' }],
  }
  const patches: Record<string, unknown>[] = []
  await page.route('**/v1/connectors/x/{status,config}', async (route) => {
    const req = route.request()
    if (req.method() === 'PUT') {
      const body = req.postDataJSON() as Record<string, unknown>
      patches.push(body)
      xStatus = { ...xStatus, ...body }
    }
    return route.fulfill({ json: xStatus })
  })

  await page.goto('/inputs')
  const xCard = page.getByRole('article').filter({ hasText: 'X (Twitter)' })
  await expect(xCard).toContainText('手动/按需同步（省费）')
  await xCard.getByRole('button', { name: '管理 X 账号' }).click()

  const dialog = page.getByRole('dialog')
  await expect(dialog).toContainText('手动或按需同步（省费）')
  await expect(dialog).toContainText('$0.030')
  const autoToggle = dialog.getByRole('switch', { name: '后台定时自动同步' })
  await expect(autoToggle).not.toBeChecked()

  await autoToggle.click()
  await expect(autoToggle).toBeChecked()
  await expect(dialog).toContainText('每 1 天 增量同步')

  await dialog.getByRole('button', { name: /自动同步周期/ }).click()
  await page.getByRole('option', { name: '每 6 小时', exact: true }).click()
  await expect(dialog).toContainText('每 6 小时 增量同步')
  expect(patches).toEqual([{ autoSync: true }, { syncIntervalMinutes: 360 }])
})

test('production Inputs limits channels and ignores a direct sensor link', async ({ page }) => {
  const paths: string[] = []
  page.on('request', (request) => paths.push(new URL(request.url()).pathname))
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/inputs?panel=sensors')
  const grid = page.getByRole('region', { name: '主要接入通道' })
  await expect(grid.getByRole('heading', { name: 'Gmail' })).toBeVisible()
  if (await page.locator('script[src*="@vite/client"]').count()) {
    await expect(page.getByRole('dialog')).toBeVisible()
    return
  }
  await expect(grid.getByRole('heading')).toHaveText(['Gmail', 'X (Twitter)', '日历与日程', '文件与聊天导入'])
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await expect(page.getByRole('button', { name: '添加连接器' })).toHaveCount(0)
  expect(paths).not.toContain('/v1/places/geofences')
  expect(paths).not.toContain('/v1/signals')
  await noSidewaysScroll(page)
})
