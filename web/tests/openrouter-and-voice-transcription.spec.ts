import { expect, test } from '@playwright/test'
import type { State } from '../src/domain/types'

function baseState(): State {
  return {
    version: 1,
    revision: 1,
    budgetUsage: 1.25,
    budgetBreakdown: {
      total: 1.25,
      settled: 1.0,
      held: 0.25,
      apiSettled: 0.85,
      subscriptionEst: 0.15,
      cacheSavings: 0.18,
    },
    memoryTotal: 0,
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
    agents: [],
    samples: [],
  }
}

test('OpenRouter hub configures master key, 1-click enables Qwen-Audio-3.1-ASR Flash, adds catalog chat/embedding models, and displays USD everywhere', async ({ page }) => {
  const errors: string[] = []
  page.on('pageerror', (e) => errors.push(e.message))

  const state = baseState()
  const requests: Array<{ path: string; method: string; body: unknown }> = []

  let openRouter = {
    editable: true,
    configured: false,
    base_url: 'https://openrouter.ai/api/v1',
    site_url: 'https://github.com/soaringjerry/PCAS',
    app_name: 'PCAS',
    chat_models_count: 0,
    decision_using_openrouter: false,
    decision_model: 'typesafe/jev-1.14',
    embedding_using_openrouter: false,
    embedding_model: '',
    transcription_using_openrouter: false,
    transcription_model: '',
  }

  let transcription = {
    editable: true,
    configured: false,
    available: false,
    managed: false,
    provider: 'openrouter',
    name: 'OpenRouter · Qwen-Audio-3.1-ASR Flash',
    base_url: 'https://openrouter.ai/api/v1',
    model: 'qwen/qwen-audio-3.1-asr-flash',
    language: '',
    audio_usd_per_minute: 0.0015,
    cost_mode: 'paid',
    local: false,
    enabled: false,
    key_configured: false,
    openrouter_key_available: false,
  }

  let poolProviders: Array<Record<string, unknown>> = []
  let decisionModel = 'typesafe/jev-1.14'
  let decisionEnabled = false
  let embeddingConn = {
    base_url: '',
    model: '',
    input_usd_per_million: 0.02,
    output_usd_per_million: 0,
    default: false,
    key_configured: false,
  }

  const buildPoolSnapshot = () => {
    const catalog: Array<Record<string, unknown>> = [...poolProviders]
    if (embeddingConn.key_configured) {
      catalog.push({
        id: 'openai-embedding',
        account_id: 'openrouter',
        account_name: 'OpenRouter',
        modality: 'embedding',
        name: 'OpenAI 向量索引',
        protocol: 'openai',
        base_url: embeddingConn.base_url,
        model: embeddingConn.model,
        tier: 'balanced',
        local: false,
        input_usd_per_million: embeddingConn.input_usd_per_million,
        output_usd_per_million: 0,
        cost_mode: embeddingConn.input_usd_per_million === 0 ? 'free' : 'paid',
        enabled: true,
        available: true,
        key_configured: true,
        managed: true,
      })
    }
    if (transcription.configured) {
      catalog.push({
        id: 'transcription-api',
        account_id: 'openrouter',
        account_name: 'OpenRouter',
        modality: 'transcription',
        name: transcription.name,
        protocol: 'openai',
        base_url: transcription.base_url,
        model: transcription.model,
        language: transcription.language,
        tier: 'balanced',
        local: transcription.local,
        audio_usd_per_minute: transcription.audio_usd_per_minute,
        cost_mode: transcription.cost_mode,
        enabled: transcription.enabled,
        available: transcription.available,
        key_configured: transcription.key_configured,
        managed: true,
      })
    }
    if (openRouter.configured && decisionEnabled) {
      catalog.push({
        id: 'openrouter-decision',
        account_id: 'openrouter',
        account_name: 'OpenRouter',
        modality: 'decision',
        name: 'OpenRouter Decisions',
        protocol: 'openrouter_decisions',
        base_url: openRouter.base_url,
        model: decisionModel,
        tier: 'balanced',
        local: false,
        input_usd_per_million: decisionModel.endsWith(':free') ? 0 : 0.042,
        output_usd_per_million: 0,
        cost_mode: decisionModel.endsWith(':free') ? 'free' : 'paid',
        enabled: decisionEnabled,
        available: decisionEnabled,
        key_configured: true,
        managed: true,
      })
    }
    return {
      editable: true,
      providers: poolProviders,
      catalog,
      accounts: [
        {
          id: 'openrouter',
          name: 'OpenRouter',
          kind: 'openrouter',
          default_protocol: 'openai',
          base_url: openRouter.base_url,
          local: false,
          default_trust_tier: 'trusted_cloud',
          enabled: true,
          available: openRouter.configured,
          key_configured: openRouter.configured,
          built_in: true,
          managed: openRouter.configured,
          models_count: catalog.length,
          supports_discovery: true,
        },
      ],
      routing: { auto_enabled: true, budget_downgrade_pct: 80, prefer_local_background: true },
      active_slots: {
        embedding_provider: embeddingConn.key_configured ? 'openai-embedding' : '',
        transcription_provider: transcription.available ? 'transcription-api' : '',
        decision_provider: decisionEnabled ? 'openrouter-decision' : 'off',
      },
      previews: [],
    }
  }

  await page.route('**/v1/**', async (route) => {
    const url = new URL(route.request().url())
    const path = url.pathname
    const method = route.request().method()

    if (path === '/v1/workspace') return route.fulfill({ json: state })
    if (path === '/v1/models') return route.fulfill({ json: { chatgptEnabled: false, chatgptDirectEnabled: false } })
    if (path === '/v1/chatgpt/account') return route.fulfill({ json: { account: null } })
    if (path === '/v1/chatgpt/direct/account') return route.fulfill({ json: { accounts: [], active_client_id: '', pending: false, default_ready: false } })
    if (path === '/v1/models/search') {
      return route.fulfill({
        json: { editable: true, provider: 'tavily', name: 'Tavily', base_url: 'https://api.tavily.com/search', local: false, enabled: false, key_configured: false, providers: [], active_count: 0 },
      })
    }

    if (path === '/v1/models/openrouter' && method === 'GET') {
      const check = url.searchParams.get('check') === '1'
      return route.fulfill({
        json: check
          ? {
              ...openRouter,
              key_checked: true,
              key_valid: true,
              key_label: 'pcas-prod',
              is_free_tier: false,
              limit_usd: 50,
              limit_remaining_usd: 42.75,
              usage_usd: 7.25,
              usage_daily_usd: 0.35,
            }
          : openRouter,
      })
    }
    if (path === '/v1/models/openrouter' && method === 'PUT') {
      const body = route.request().postDataJSON() as Record<string, unknown>
      requests.push({ path, method, body })
      openRouter = {
        ...openRouter,
        configured: true,
        decision_using_openrouter: true,
        base_url: String(body.base_url || 'https://openrouter.ai/api/v1'),
        app_name: String(body.app_name || 'PCAS'),
      }
      decisionEnabled = true
      transcription = { ...transcription, openrouter_key_available: true }
      return route.fulfill({ json: openRouter })
    }

    if (path === '/v1/models/openrouter/catalog' && method === 'GET') {
      const kind = url.searchParams.get('kind') || 'chat'
      if (kind === 'embedding') {
        return route.fulfill({
          json: {
            kind: 'embedding',
            total: 2,
            cached: false,
            updated_at: '2026-12-09T17:00:00Z',
            items: [
              { id: 'qwen/qwen3-embedding-8b', name: 'Qwen3 Embedding 8B', kind: 'embedding', input_usd_per_million: 0.01, output_usd_per_million: 0, free: false, recommended: true },
              { id: 'nvidia/nemotron-3.5-embed-8b:free', name: 'Nemotron 3.5 Embed 8B Free', kind: 'embedding', input_usd_per_million: 0, output_usd_per_million: 0, free: true },
            ],
          },
        })
      }
      if (kind === 'transcription') {
        return route.fulfill({
          json: {
            kind: 'transcription',
            total: 1,
            cached: true,
            updated_at: '2026-12-09T17:00:00Z',
            items: [
              { id: 'qwen/qwen-audio-3.1-asr-flash', name: 'Qwen Audio 3.1 ASR Flash', kind: 'transcription', input_usd_per_million: 0.15, output_usd_per_million: 0.47, audio_usd_per_minute: 0.0015, free: false, audio_input: true, recommended: true },
            ],
          },
        })
      }
      return route.fulfill({
        json: {
          kind: 'chat',
          total: 2,
          cached: false,
          updated_at: '2026-12-09T17:00:00Z',
          items: [
            { id: 'anthropic/claude-sonnet-4.6', name: 'Claude Sonnet 4.6', kind: 'chat', context_length: 200000, input_usd_per_million: 3, output_usd_per_million: 15, free: false, vision: true, reasoning: true, tier: 'reasoning', recommended: true },
            { id: 'deepseek/deepseek-r1:free', name: 'DeepSeek R1 Free', kind: 'chat', context_length: 128000, input_usd_per_million: 0, output_usd_per_million: 0, free: true, reasoning: true, tier: 'reasoning' },
          ],
        },
      })
    }

    if (path === '/v1/models/decision') {
      if (method === 'PUT') {
        const body = route.request().postDataJSON()
        requests.push({ path, method, body })
        openRouter.decision_model = body.model
        openRouter.decision_using_openrouter = body.enabled ?? openRouter.configured
      }
      return route.fulfill({ json: {
        editable: true, enabled: openRouter.decision_using_openrouter, available: openRouter.decision_using_openrouter,
        model: openRouter.decision_model, base_url: openRouter.base_url, input_usd_per_million: openRouter.decision_model.endsWith(':free') ? 0 : 0.042,
        key_configured: openRouter.configured, using_shared_key: openRouter.configured, openrouter_key_available: openRouter.configured,
      } })
    }
    if (path === '/v1/models/decision/test' && method === 'POST') {
      return route.fulfill({ json: { ok: true, latency_ms: 221, model: 'typesafe/jev-1.14-20261014', choice: 'open', probabilities: { drop: 0, keep: 0.02, open: 0.98 } } })
    }

    if (path === '/v1/models/transcription' && method === 'GET') {
      return route.fulfill({ json: transcription })
    }
    if (path === '/v1/models/transcription' && method === 'PUT') {
      const body = route.request().postDataJSON() as Record<string, unknown>
      requests.push({ path, method, body })
      transcription = {
        ...transcription,
        configured: true,
        available: true,
        managed: true,
        provider: String(body.provider || 'openrouter'),
        name: String(body.name || 'OpenRouter · Qwen-Audio-3.1-ASR Flash'),
        base_url: String(body.base_url || 'https://openrouter.ai/api/v1'),
        model: String(body.model || 'qwen/qwen-audio-3.1-asr-flash'),
        audio_usd_per_minute: Number(body.audio_usd_per_minute ?? 0.0015),
        cost_mode: String(body.cost_mode || 'paid'),
        enabled: Boolean(body.enabled),
        key_configured: true,
      }
      openRouter = {
        ...openRouter,
        transcription_using_openrouter: true,
        transcription_model: transcription.model,
      }
      return route.fulfill({ json: transcription })
    }
    if (path === '/v1/models/transcription/test' && method === 'POST') {
      requests.push({ path, method, body: {} })
      return route.fulfill({
        json: {
          ok: true,
          provider: transcription.name,
          model: transcription.model,
          protocol: 'openrouter_json',
          latency_ms: 312,
          text_preview: '静音测试音频已正常识别（空文本）',
        },
      })
    }

    if (path === '/v1/models/pool' && method === 'GET') {
      return route.fulfill({ json: buildPoolSnapshot() })
    }
    if (path === '/v1/models/pool' && method === 'POST') {
      const body = route.request().postDataJSON() as Record<string, unknown>
      requests.push({ path, method, body })
      if (body.id === 'openrouter-decision') {
        decisionModel = String(body.model || decisionModel)
        decisionEnabled = body.enabled !== false
        openRouter = { ...openRouter, decision_model: decisionModel, decision_using_openrouter: decisionEnabled }
      } else if (body.id === 'transcription-api') {
        transcription = {
          ...transcription,
          model: String(body.model || transcription.model),
          language: String(body.language || ''),
          enabled: body.enabled !== false,
          available: body.enabled !== false,
        }
      } else {
        poolProviders = [
          ...poolProviders.filter((p) => p.id !== body.id),
          { ...body, modality: body.modality || 'chat', available: true, key_configured: true, managed: true },
        ]
        openRouter = { ...openRouter, chat_models_count: poolProviders.length }
      }
      return route.fulfill({ json: buildPoolSnapshot() })
    }
    if (path.startsWith('/v1/models/pool/') && path.endsWith('/test') && method === 'POST') {
      const id = decodeURIComponent(path.slice('/v1/models/pool/'.length, -'/test'.length))
      requests.push({ path, method, body: {} })
      if (id === 'openrouter-decision') {
        return route.fulfill({
          json: { ok: true, provider_id: id, provider_name: 'OpenRouter Decisions', model: decisionModel, protocol: 'openrouter_decisions', latency_ms: 221, reply_preview: '展开原文 98.0%' },
        })
      }
      if (id === 'transcription-api' || id.includes('asr')) {
        return route.fulfill({
          json: { ok: true, provider_id: id, provider_name: transcription.name, model: transcription.model, protocol: 'openai', latency_ms: 312, reply_preview: '静音测试音频已正常识别（空文本）' },
        })
      }
      return route.fulfill({ json: { ok: true, provider_id: id, provider_name: id, model: 'test', protocol: 'openai', latency_ms: 120, reply_preview: 'OK' } })
    }
    if (path.startsWith('/v1/models/accounts/') && path.endsWith('/models') && method === 'GET') {
      return route.fulfill({ json: { account_id: 'openrouter', source: 'catalog', models: [] } })
    }

    if (path === '/v1/models/openai' && method === 'GET') {
      return route.fulfill({
        json: {
          editable: true,
          text: { base_url: '', model: '', input_usd_per_million: 0.25, output_usd_per_million: 1, default: false, key_configured: false },
          embedding: embeddingConn,
          decision: { key_configured: false, saved: false },
        },
      })
    }
    if (path === '/v1/models/openai/embedding' && method === 'POST') {
      const body = route.request().postDataJSON() as Record<string, unknown>
      requests.push({ path, method, body })
      embeddingConn = {
        base_url: String(body.base_url || ''),
        model: String(body.model || ''),
        input_usd_per_million: Number(body.input_usd_per_million ?? 0),
        output_usd_per_million: Number(body.output_usd_per_million ?? 0),
        default: false,
        key_configured: true,
      }
      openRouter = {
        ...openRouter,
        embedding_using_openrouter: true,
        embedding_model: embeddingConn.model,
      }
      return route.fulfill({ json: embeddingConn })
    }

    return route.fulfill({ json: {} })
  })

  await page.goto('/settings?tab=models')

  // 1. USD currency formatting everywhere on Models page (zero ¥ characters).
  const budget = page.locator('.budget')
  await expect(budget).toContainText('今天已用和已预留 $1.25')
  await expect(budget).toContainText('按量 API $0.85 · 订阅折算 $0.15 · 预留未结算 $0.25 · 缓存省 $0.18')
  await expect(page.locator('main')).not.toContainText('¥')

  // 2. Configure OpenRouter master key inside its SideSheet drawer and verify live USD key credit telemetry.
  await page.getByRole('button', { name: /^OpenRouter 全量接入中心/ }).click()
  await page.getByLabel('OpenRouter 主 API Key').fill('sk-or-v1-test-key')
  await page.getByRole('button', { name: '保存 OpenRouter 主密钥' }).click()
  await expect(page.getByText('已保存（全局复用）')).toBeVisible()
  expect(requests.at(-1)).toMatchObject({
    path: '/v1/models/openrouter',
    method: 'PUT',
    body: { base_url: 'https://openrouter.ai/api/v1', api_key: 'sk-or-v1-test-key' },
  })

  await page.getByRole('button', { name: '检查密钥与余额' }).click()
  await expect(page.getByText(/密钥有效（pcas-prod）.*累计已用 \$7\.25.*今日 \$0\.35.*剩余额度 \$42\.75/)).toBeVisible()

  // 3. OpenRouter Tier-3 drawer has zero legacy direct-overwrite buttons; browsing catalog adds chat & embedding cleanly into Tier 2.
  await expect(page.getByRole('button', { name: '一键启用 Qwen-Audio-3.1-ASR Flash 语音识别' })).toHaveCount(0)
  await expect(page.getByRole('button', { name: '一键启用 Qwen3 Embedding 8B 向量' })).toHaveCount(0)

  await page.getByRole('button', { name: '浏览并一键添加全部模型' }).click()
  await expect(page.getByText('Claude Sonnet 4.6')).toBeVisible()
  await page.getByRole('button', { name: '加入模型库' }).first().click()
  await expect.poll(() => requests.find((r) => r.path === '/v1/models/pool' && r.method === 'POST')).toMatchObject({
    body: {
      account_id: 'openrouter',
      modality: 'chat',
      base_url: 'https://openrouter.ai/api/v1',
      api_key: '',
      model: 'anthropic/claude-sonnet-4.6',
      input_usd_per_million: 3,
      output_usd_per_million: 15,
    },
  })

  await page.getByRole('button', { name: '语音识别 (ASR)' }).click()
  await expect(page.getByText('Qwen Audio 3.1 ASR Flash')).toBeVisible()
  await page.getByRole('button', { name: '加入模型库' }).click()
  await expect.poll(() =>
    requests.find((r) => r.path === '/v1/models/pool' && r.method === 'POST' && (r.body as Record<string, unknown>)?.modality === 'transcription'),
  ).toMatchObject({
    body: {
      account_id: 'openrouter',
      modality: 'transcription',
      base_url: 'https://openrouter.ai/api/v1',
      api_key: '',
      model: 'qwen/qwen-audio-3.1-asr-flash',
      audio_usd_per_minute: 0.0015,
    },
  })

  await page.getByRole('button', { name: '向量模型' }).click()
  await page.getByRole('button', { name: '仅看免费' }).click()
  await expect(page.getByText('Nemotron 3.5 Embed 8B Free')).toBeVisible()
  await page.getByRole('button', { name: '加入模型库' }).click()
  await expect.poll(() =>
    requests.find((r) => r.path === '/v1/models/pool' && r.method === 'POST' && (r.body as Record<string, unknown>)?.modality === 'embedding'),
  ).toMatchObject({
    body: {
      account_id: 'openrouter',
      modality: 'embedding',
      base_url: 'https://openrouter.ai/api/v1',
      api_key: '',
      model: 'nvidia/nemotron-3.5-embed-8b:free',
      input_usd_per_million: 0,
    },
  })
  // Never bypass Tier-1 EmbeddingGuardSheet via the legacy embedding overwrite route.
  expect(requests.filter((r) => r.path === '/v1/models/openai/embedding')).toHaveLength(0)
  await page.keyboard.press('Escape')

  await expect(page.locator('.agent-row.custom-provider-row').filter({ hasText: 'Claude Sonnet 4.6' })).toContainText('$3/$15 /1M')

  // 4. Verify Decision (JEV) and ASR models are managed cleanly right inside Tier 2 with zero legacy fold.
  await expect(page.getByRole('button', { name: /旧版专项高级设置/ })).toHaveCount(0)
  const hub = page.getByRole('button', { name: /^OpenRouter 全量接入中心/ })
  await expect(hub).toHaveAccessibleName(/决策 typesafe\/jev-1\.14/)

  await page.getByRole('group', { name: '按模态筛选模型库' }).getByRole('button', { name: /^快筛/ }).click()
  const decRow = page.locator('.custom-provider-row').filter({ hasText: 'OpenRouter Decisions' })
  await decRow.getByRole('button', { name: '测试 OpenRouter Decisions' }).click()
  await expect(decRow.getByText(/连通正常 · 221ms · 展开原文 98\.0%/)).toBeVisible()
  await decRow.getByRole('button', { name: '编辑 OpenRouter Decisions' }).click()
  const decEdit = page.getByRole('dialog')
  const free = 'perplexity/pplx-decider-v1.3:free'
  await decEdit.getByLabel('模型名称').fill(free)
  await decEdit.getByLabel('免费模型（$0）').check()
  await decEdit.getByRole('button', { name: '保存修改' }).click()
  await expect(decEdit).toHaveCount(0)
  expect(requests.at(-1)).toMatchObject({ method: 'POST', path: '/v1/models/pool', body: { id: 'openrouter-decision', model: free, input_usd_per_million: 0 } })

  await page.getByRole('group', { name: '按模态筛选模型库' }).getByRole('button', { name: /^语音/ }).click()
  const asrRow = page.locator('.custom-provider-row').filter({ hasText: 'Qwen Audio 3.1 ASR Flash' })
  await asrRow.getByRole('button', { name: /测试 OR/ }).click()
  await expect(asrRow.getByText(/连通正常 · 312ms · 静音测试音频已正常识别/)).toBeVisible()
  await asrRow.getByRole('button', { name: /编辑 OR/ }).click()
  const asrEdit = page.getByRole('dialog')
  await asrEdit.getByLabel('语音识别语言').selectOption('zh')
  await asrEdit.getByRole('button', { name: '保存修改' }).click()
  await expect(asrEdit).toHaveCount(0)
  expect(requests.at(-1)).toMatchObject({ method: 'POST', path: '/v1/models/pool', body: { id: 'or-qwen-qwen-audio-3-1-asr-flash', language: 'zh' } })

  // 5. Mobile 390px layout stays within viewport width with zero errors.
  await page.setViewportSize({ width: 390, height: 844 })
  const noOverflow = await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1)
  expect(noOverflow).toBe(true)
  expect(errors).toEqual([])
})
