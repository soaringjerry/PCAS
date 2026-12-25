import { expect, test } from '@playwright/test'
import type { AccountView, PoolProviderView, PoolStatus } from '../src/domain/inputs'
import type { State } from '../src/domain/types'

function baseState(): State {
  return {
    version: 1,
    revision: 1,
    budgetUsage: 0.4,
    memoryTotal: 120,
    notices: [],
    settings: {
      timezone: 'Asia/Shanghai',
      city: '上海',
      dailyBudget: 10,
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
        id: 'chatgpt',
        name: 'ChatGPT 订阅',
        channel: 'api',
        protocol: 'codex',
        note: 'ChatGPT 订阅',
        enabled: true,
        available: true,
        memoryKinds: ['fact', 'preference'],
        includeInferred: false,
      },
      {
        id: 'chatgpt-direct',
        name: 'ChatGPT · 套餐授权',
        channel: 'api',
        protocol: 'siwc',
        note: 'ChatGPT · 套餐授权',
        enabled: true,
        available: true,
        memoryKinds: ['fact', 'preference'],
        includeInferred: false,
      },
    ],
    samples: [],
  }
}

test('3-tier Model Hub separates assignment, multimodal catalog, and suppliers, guards embedding switches, and hosts search on /inputs', async ({
  page,
}) => {
  const errors: string[] = []
  page.on('pageerror', (e) => errors.push(e.message))

  const state = baseState()
  let accounts: AccountView[] = [
    {
      id: 'codex',
      name: 'ChatGPT 订阅（Codex）',
      kind: 'codex',
      default_protocol: 'codex',
      local: false,
      default_trust_tier: 'trusted_cloud',
      enabled: true,
      available: true,
      key_configured: true,
      built_in: true,
      managed: false,
      models_count: 1,
      supports_discovery: true,
    },
    {
      id: 'siwc',
      name: 'ChatGPT 订阅（官方授权）',
      kind: 'siwc',
      default_protocol: 'siwc',
      local: false,
      default_trust_tier: 'trusted_cloud',
      enabled: true,
      available: true,
      key_configured: true,
      built_in: true,
      managed: false,
      models_count: 0,
      supports_discovery: true,
    },
    {
      id: 'openrouter',
      name: 'OpenRouter',
      kind: 'openrouter',
      default_protocol: 'openai',
      base_url: 'https://openrouter.ai/api/v1',
      local: false,
      default_trust_tier: 'trusted_cloud',
      enabled: true,
      available: true,
      key_configured: true,
      built_in: true,
      managed: true,
      models_count: 1,
      supports_discovery: true,
    },
    {
      id: 'openai',
      name: 'OpenAI 官方',
      kind: 'openai_compat',
      default_protocol: 'openai',
      base_url: 'https://api.openai.com/v1',
      local: false,
      default_trust_tier: 'trusted_cloud',
      enabled: true,
      available: true,
      key_configured: true,
      built_in: false,
      managed: true,
      models_count: 1,
      supports_discovery: true,
    },
  ]

  let catalog: PoolProviderView[] = [
    {
      id: 'chatgpt',
      account_id: 'codex',
      account_name: 'ChatGPT 订阅（Codex）',
      modality: 'chat',
      name: 'ChatGPT 订阅',
      protocol: 'codex',
      model: 'gpt-6.1-sol',
      tier: 'balanced',
      local: false,
      uncensored: false,
      vision: true,
      search: true,
      input_usd_per_million: 3,
      output_usd_per_million: 12,
      cost_mode: 'subscription',
      enabled: true,
      available: true,
      key_configured: true,
      managed: false,
      built_in: true,
    },
    {
      id: 'chatgpt-direct',
      account_id: 'siwc',
      account_name: 'ChatGPT 订阅（官方授权）',
      modality: 'chat',
      name: 'ChatGPT · 套餐授权',
      protocol: 'siwc',
      model: 'gpt-6.1-sol',
      tier: 'balanced',
      local: false,
      uncensored: false,
      vision: true,
      search: false,
      input_usd_per_million: 0,
      output_usd_per_million: 0,
      cost_mode: 'subscription',
      enabled: true,
      available: true,
      key_configured: true,
      managed: false,
      built_in: true,
    },
    {
      id: 'openai-embedding',
      account_id: 'openrouter',
      account_name: 'OpenRouter',
      modality: 'embedding',
      name: 'OpenAI 向量索引',
      protocol: 'openai',
      base_url: 'https://openrouter.ai/api/v1',
      model: 'openai/text-embedding-3-small',
      tier: 'balanced',
      local: false,
      uncensored: false,
      vision: false,
      search: false,
      input_usd_per_million: 0.02,
      output_usd_per_million: 0,
      cost_mode: 'paid',
      enabled: true,
      available: true,
      key_configured: true,
      managed: false,
    },
  ]

  let routing: PoolStatus['routing'] = {
    auto_enabled: false,
    budget_downgrade_pct: 80,
    prefer_local_background: true,
    allow_codex_credits: false,
    secretary_provider: 'auto',
    deputy_provider: 'auto',
    background_provider: 'auto',
    private_provider: 'auto',
    vision_provider: '',
    embedding_provider: 'openai-embedding',
    transcription_provider: '',
    decision_provider: '',
  }

  const buildPool = (): PoolStatus => ({
    editable: true,
    providers: catalog.filter((m) => (m.modality || 'chat') === 'chat'),
    catalog,
    accounts: accounts.map((a) => ({
      ...a,
      models_count: catalog.filter((m) => m.account_id === a.id).length,
    })),
    routing,
    active_slots: {
      vision_provider: routing.vision_provider || 'chatgpt',
      embedding_provider: routing.embedding_provider || 'openai-embedding',
      transcription_provider: routing.transcription_provider || '',
      decision_provider: routing.decision_provider || '',
    },
    previews: [
      {
        role: 'secretary',
        provider_id: 'chatgpt',
        provider_name: 'ChatGPT 订阅',
        model: 'gpt-6.1-sol',
        tier: 'balanced',
        local: false,
        reason: '默认',
        fallback_used: false,
        candidates_count: 1,
      },
    ],
  })

  const posted: Array<{ method: string; path: string; body?: unknown }> = []

  await page.route('**/v1/**', async (route) => {
    const req = route.request()
    const url = new URL(req.url())
    const path = url.pathname
    const method = req.method()

    if (path === '/v1/auth/session') return route.fulfill({ json: { authenticated: true } })
    if (path === '/v1/workspace') return route.fulfill({ json: state })
    if (path === '/v1/workspace/roles') return route.fulfill({ json: { core: [], shopkeepers: [], areas: [] } })
    if (path === '/v1/workspace/situation') return route.fulfill({ json: null })
    if (path === '/v1/models') return route.fulfill({ json: { chatgptEnabled: true, chatgptDirectEnabled: true } })
    if (path === '/v1/chatgpt/direct/account') {
      return route.fulfill({ json: { accounts: [{ client_id: 'default', email: 'owner@example.com', connected: true, plan_enabled: true, verified: true, paused: false }], active_client_id: 'default', pending: false, default_ready: true } })
    }
    if (path === '/v1/chatgpt/direct/models') {
      return route.fulfill({ json: { models: [{ slug: 'gpt-6.1-sol', display_name: 'GPT-6.1 Sol' }] } })
    }
    if (path === '/v1/models/openai') {
      return route.fulfill({
        json: {
          editable: true,
          text: { base_url: '', model: '', input_usd_per_million: 0, output_usd_per_million: 0, default: false, key_configured: false },
          embedding: { base_url: '', model: '', input_usd_per_million: 0.02, output_usd_per_million: 0, default: false, key_configured: false },
        },
      })
    }
    if (path === '/v1/models/decision') {
      return route.fulfill({
        json: { editable: true, automatic: true, enabled: false, available: false, base_url: 'https://openrouter.ai/api/v1', model: 'typesafe/jev-1.14', input_usd_per_million: 0.042, key_configured: false, openrouter_key_available: true, using_shared_key: true },
      })
    }
    if (path === '/v1/models/transcription') {
      return route.fulfill({
        json: { editable: true, configured: false, available: false, managed: false, provider: 'openrouter', name: '', base_url: 'https://openrouter.ai/api/v1', model: '', audio_usd_per_minute: 0.0015, cost_mode: 'paid', local: false, enabled: false, key_configured: false, openrouter_key_available: true },
      })
    }
    if (path === '/v1/chatgpt/account') {
      return route.fulfill({ json: { account: { type: 'chatgpt', email: 'owner@example.com', planType: 'pro' } } })
    }
    if (path === '/v1/chatgpt/limits') {
      return route.fulfill({
        json: {
          rateLimits: {
            primary: { usedPercent: 45, resetsAt: Math.floor(Date.now() / 1000) + 3600 },
            credits: { hasCredits: true, unlimited: false, balance: '1250' },
          },
        },
      })
    }
    if (path === '/v1/models/pool' && method === 'GET') {
      return route.fulfill({ json: buildPool() })
    }
    if (path === '/v1/models/pool' && method === 'POST') {
      const body = req.postDataJSON() as Record<string, unknown>
      posted.push({ method, path, body })
      const acc = accounts.find((a) => a.id === body.account_id)
      const entry: PoolProviderView = {
        id: String(body.id),
        account_id: String(body.account_id || ''),
        account_name: acc?.name,
        modality: String(body.modality || 'chat'),
        name: String(body.name || body.model),
        protocol: String(body.protocol || acc?.default_protocol || 'openai'),
        base_url: String(body.base_url || acc?.base_url || ''),
        model: String(body.model),
        tier: String(body.tier || 'balanced'),
        local: Boolean(body.local || acc?.local),
        uncensored: Boolean(body.uncensored),
        vision: Boolean(body.vision),
        search: Boolean(body.search),
        input_usd_per_million: Number(body.input_usd_per_million || 0),
        output_usd_per_million: Number(body.output_usd_per_million || 0),
        audio_usd_per_minute: Number(body.audio_usd_per_minute || 0),
        dimensions: Number(body.dimensions || 0),
        cost_mode: String(body.cost_mode || 'paid'),
        enabled: true,
        available: true,
        key_configured: true,
        managed: true,
        built_in: body.id === 'chatgpt' || body.id === 'chatgpt-direct',
      }
      catalog = [...catalog.filter((m) => m.id !== entry.id), entry]
      return route.fulfill({ json: buildPool() })
    }
    if (path.startsWith('/v1/models/pool/') && method === 'DELETE') {
      const id = decodeURIComponent(path.slice('/v1/models/pool/'.length))
      catalog = catalog.filter((m) => m.id !== id)
      return route.fulfill({ json: buildPool() })
    }
    if (path === '/v1/models/routing' && method === 'PUT') {
      const next = req.postDataJSON() as PoolStatus['routing']
      posted.push({ method, path, body: next })
      routing = next
      return route.fulfill({ json: buildPool() })
    }
    if (path === '/v1/models/accounts' && method === 'POST') {
      const body = req.postDataJSON() as Record<string, unknown>
      posted.push({ method, path, body })
      const acc: AccountView = {
        id: String(body.id),
        name: String(body.name),
        kind: String(body.kind),
        default_protocol: String(body.default_protocol || 'openai'),
        base_url: String(body.base_url || ''),
        local: Boolean(body.local),
        default_trust_tier: String(body.default_trust_tier || 'trusted_cloud'),
        enabled: true,
        available: true,
        key_configured: true,
        built_in: false,
        managed: true,
        models_count: 0,
        supports_discovery: true,
      }
      accounts = [...accounts.filter((a) => a.id !== acc.id), acc]
      return route.fulfill({ json: { editable: true, accounts } })
    }
    if (path.startsWith('/v1/models/accounts/') && path.endsWith('/models') && method === 'GET') {
      const accId = decodeURIComponent(path.slice('/v1/models/accounts/'.length, -'/models'.length))
      if (accId === 'codex') {
        return route.fulfill({
          json: {
            account_id: 'codex',
            source: 'live',
            models: [
              { id: 'gpt-6.1-sol', name: 'GPT-6.1 Sol', modality: 'chat', protocol: 'codex', tier: 'balanced', vision: true, recommended: true },
              { id: 'gpt-5.4-mini', name: 'GPT-5.4 Mini', modality: 'chat', protocol: 'codex', tier: 'fast', vision: true },
            ],
          },
        })
      }
      if (accId === 'siwc') {
        return route.fulfill({
          json: {
            account_id: 'siwc',
            source: 'live',
            models: [
              { id: 'gpt-6.3-astra', name: 'GPT-6.3-Astra', modality: 'chat', protocol: 'siwc', tier: 'reasoning', vision: true, recommended: true },
              { id: 'gpt-6.1-sol', name: 'GPT-6.1-Sol', modality: 'chat', protocol: 'siwc', tier: 'balanced', vision: true },
            ],
          },
        })
      }
      if (accId === 'google-gemini') {
        return route.fulfill({
          json: {
            account_id: 'google-gemini',
            source: 'live',
            models: [
              { id: 'gemini-embedding-2-preview', name: 'Gemini Embedding 2（3072 维）', modality: 'embedding', protocol: 'gemini', dimensions: 3072, input_usd_per_million: 0.15, recommended: true },
              { id: 'gemini-2.5-flash', name: 'Gemini 2.5 Flash', modality: 'chat', protocol: 'openai', tier: 'fast', vision: true, input_usd_per_million: 0.15, output_usd_per_million: 0.6 },
            ],
          },
        })
      }
      return route.fulfill({ json: { account_id: accId, source: 'curated', models: [] } })
    }
    if (path.startsWith('/v1/models/accounts/') && method === 'DELETE') {
      const accId = decodeURIComponent(path.slice('/v1/models/accounts/'.length))
      posted.push({ method, path: `${path}${url.search}` })
      accounts = accounts.filter((a) => a.id !== accId)
      catalog = catalog.filter((m) => m.account_id !== accId)
      return route.fulfill({ json: { editable: true, accounts } })
    }
    if (path === '/v1/models/embeddings/shadow') {
      return route.fulfill({ json: { activeVectorStore: 'legacy', legacyCount: 120, halfvec3072Count: 0, totalRecords: 0, completedRecords: 0, ready: false } })
    }
    if (path === '/v1/models/openrouter') {
      return route.fulfill({ json: { editable: true, configured: true, base_url: 'https://openrouter.ai/api/v1', site_url: '', app_name: 'PCAS', chat_models_count: 0, embedding_using_openrouter: true, decision_using_openrouter: false, transcription_using_openrouter: false } })
    }
    if (path === '/v1/models/search') {
      return route.fulfill({ json: { editable: true, configured: false, enabled: false, providers: [] } })
    }
    if (path === '/v1/connectors') return route.fulfill({ json: [] })
    if (path === '/v1/workspace/calendar') return route.fulfill({ json: { from: '', to: '', events: [], conflicts: [] } })
    if (path === '/v1/places/geofences') return route.fulfill({ json: { items: [] } })
    if (path === '/v1/signals') return route.fulfill({ json: { counts: {}, total: 0, items: [] } })
    if (path === '/v1/workspace/mcp-keys') return route.fulfill({ json: { keys: [] } })
    if (path === '/v1/connectors/google/status') return route.fulfill({ json: { configured: false, envConfigured: false, secretConfigured: false, connected: false, gmailQuery: '', syncCalendar: false, autoCreateStudio: false, lastSyncImported: 0, lastSyncDuplicates: 0, lastSyncFailed: 0, lastSyncDurationMs: 0, redirectUri: '' } })
    if (path === '/v1/connectors/x/status') return route.fulfill({ json: { configured: false, connected: false, enabled: false } })
    if (path === '/v1/workspace/butler/actions') return route.fulfill({ json: { items: [] } })
    return route.fulfill({ json: {} })
  })

  await page.goto('/settings?tab=models')

  // 1. All three tiers render clearly, legacy fold is gone, Codex & SIWC & legacy OpenAI appear as separate Tier-3 cards, and web search is NOT on the Models page.
  await expect(page.getByRole('region', { name: '一级：用什么模型' })).toBeVisible()
  await expect(page.getByRole('region', { name: '二级：我的模型库' })).toBeVisible()
  const tier3 = page.getByRole('region', { name: '三级：供应商与订阅' })
  await expect(tier3).toBeVisible()
  await expect(tier3.getByRole('heading', { name: 'ChatGPT 订阅（Codex）' })).toBeVisible()
  await expect(tier3.getByRole('heading', { name: 'ChatGPT 套餐授权' })).toBeVisible()
  await expect(tier3.getByRole('heading', { name: 'OpenAI 官方' })).toBeVisible()
  await expect(page.getByRole('button', { name: /旧版专项高级设置/ })).toHaveCount(0)
  await expect(page.getByRole('button', { name: /^联网搜索供应商/ })).toHaveCount(0)

  // 2. Add a Google Gemini Tier-3 supplier and quick-add its 3072d multimodal embedding model.
  await page.getByRole('button', { name: '添加供应商' }).click()
  const accDialog = page.getByRole('dialog')
  await accDialog.getByLabel('供应商 API Key').fill('gem-secret-key')
  await accDialog.getByRole('button', { name: '保存供应商' }).click()
  await expect(accDialog.getByText(/已保存/)).toBeVisible()
  await accDialog.getByRole('button', { name: '加入选中的模型' }).click()
  await expect(accDialog).toHaveCount(0)

  // Filter Tier 2 to Embedding and verify Gemini Embedding 2 appears with 3072d badge.
  await page.getByRole('group', { name: '按模态筛选模型库' }).getByRole('button', { name: /^向量/ }).click()
  await expect(page.locator('.custom-provider-row').filter({ hasText: 'Gemini Embedding 2' })).toContainText('3072d')

  // 3. Tier 1 Embedding slot is locked and requires explicit risk acknowledgement before switching.
  await page.getByRole('button', { name: '切换 / 迁移' }).click()
  const guardDialog = page.getByRole('dialog')
  await expect(guardDialog.getByText('向量模型请勿频繁更换')).toBeVisible()
  await guardDialog.getByLabel('选择目标主力向量模型').selectOption('google-gemini-gemini-embedding-2-preview')
  const confirmBtn = guardDialog.getByRole('button', { name: '确认更换主力向量模型' })
  await expect(confirmBtn).toBeDisabled()
  await guardDialog.getByRole('checkbox').check()
  await expect(confirmBtn).toBeEnabled()
  await confirmBtn.click()
  await expect.poll(() => posted.find((p) => p.path === '/v1/models/routing')).toMatchObject({
    body: { embedding_provider: 'google-gemini-gemini-embedding-2-preview' },
  })
  await page.keyboard.press('Escape')

  // 4. Edit built-in SIWC & Codex cards directly in Tier 2 to upgrade gpt-6.1-sol -> gpt-6.3-astra, and add a second Codex model.
  await page.getByRole('group', { name: '按模态筛选模型库' }).getByRole('button', { name: /^全部/ }).click()
  const siwcCard = page.locator('.agent-row').filter({ hasText: 'ChatGPT · 套餐授权' })
  await expect(siwcCard.getByRole('button', { name: /移除/ })).toHaveCount(0)
  await siwcCard.getByRole('button', { name: '编辑 ChatGPT · 套餐授权' }).click()
  const editSiwc = page.getByRole('dialog')
  await expect(editSiwc.getByRole('button', { name: /gpt-6\.3-astra/ })).toBeVisible()
  await editSiwc.getByRole('button', { name: /gpt-6\.3-astra/ }).click()
  await editSiwc.getByRole('button', { name: '保存修改' }).click()
  await expect(editSiwc).toHaveCount(0)
  await expect(siwcCard).toContainText('gpt-6.3-astra')

  const codexCard = page.locator('.agent-row').filter({ hasText: 'ChatGPT 订阅（Codex）' })
  await expect(codexCard.getByRole('button', { name: /移除/ })).toHaveCount(0)
  await codexCard.getByRole('button', { name: '编辑 ChatGPT 订阅' }).click()
  const editCodex = page.getByRole('dialog')
  await editCodex.getByLabel('模型名称').fill('gpt-6.3-astra')
  await editCodex.getByRole('button', { name: '保存修改' }).click()
  await expect(editCodex).toHaveCount(0)
  await expect(codexCard).toContainText('gpt-6.3-astra')
  await expect(codexCard).toContainText('折算 $3/$12 /1M')

  await page.getByRole('region', { name: '三级：供应商与订阅' }).locator('.in-channel-card').first().getByRole('button', { name: '添加模型' }).click()
  const modelDialog = page.getByRole('dialog')
  await expect(modelDialog.getByText('gpt-5.4-mini')).toBeVisible()
  await modelDialog.getByRole('button', { name: /gpt-5\.4-mini/ }).click()
  await modelDialog.getByRole('button', { name: '加入模型库' }).click()
  await expect(modelDialog).toHaveCount(0)
  await expect(page.locator('.custom-provider-row').filter({ hasText: 'GPT-5.4 Mini' })).toContainText('订阅')

  // 5. Cascade-delete the Gemini supplier and confirm its models are listed before removal.
  await page.getByRole('button', { name: '移除供应商 Google Gemini' }).click()
  const delDialog = page.getByRole('dialog')
  await expect(delDialog.getByText(/还有 2 个模型/)).toBeVisible()
  await delDialog.getByRole('button', { name: '确认一并移除' }).click()
  await expect(delDialog).toHaveCount(0)
  expect(posted.at(-1)?.path).toBe('/v1/models/accounts/google-gemini?cascade=1')

  // 6. Verify 390px mobile zero-overflow on Models page.
  await page.setViewportSize({ width: 390, height: 844 })
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1)).toBe(true)

  // 7. Verify Web Search Pool now lives on /inputs.
  await page.setViewportSize({ width: 1280, height: 800 })
  await page.goto('/inputs')
  await expect(page.getByRole('button', { name: /^联网搜索供应商/ })).toBeVisible()
  expect(errors).toEqual([])
})
