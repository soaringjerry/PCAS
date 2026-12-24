import { expect, test } from '@playwright/test'
import { roundPayload, roundReplay, SECRET_LABEL } from './support/observe-replay'
import { CALL_ID, cacheReport, mockApi, NOW, OLD_CALL, payload, USAGE_ID, usageCall } from './support/observe-trace'

test('Observe v4 Slow-Motion Replay, Cache X-Ray, Multi-Round Assembly, and Knowledge Graph jump work end-to-end', async ({ page }) => {
  const xrayQueries: string[] = []
  await mockApi(page, (p, route, url) => {
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}`) return route.fulfill({ json: usageCall })
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}/trace`) {
      return route.fulfill({
        json: {
          call: usageCall,
          invocation: {
            id: CALL_ID,
            executionId: 'exec-1',
            rootExecutionId: 'exec-1',
            function: 'secretary',
            stage: 'answer',
            provider: 'synthetic',
            model: 'synthetic-model',
            outcome: 'returned',
            errorCode: '',
            accountingState: 'settled',
            attempt: 1,
            attemptLimit: 1,
            recoveryState: 'active',
            gaps: [],
            hasPayload: true,
          },
          chain: [],
          planGroups: [],
          turn: null,
          run: null,
          actions: [],
        },
      })
    }
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}/replay`) return route.fulfill({ json: roundReplay() })
    if (p === `/v1/workspace/model-calls/${CALL_ID}/payload`) {
      const rp = roundPayload(false)
      return route.fulfill({ json: { ...payload, modelInput: rp.modelInput, requestMeta: rp.requestMeta } })
    }
    if (p === `/v1/workspace/model-calls/${CALL_ID}/cache-xray`) {
      xrayQueries.push(url.search)
      return route.fulfill({ json: cacheReport(url.searchParams.get('compareTo')) })
    }
    return undefined
  })

  await page.goto(`/observe/trace/${USAGE_ID}`)
  const wb = page.getByRole('region', { name: '全屏执行与 Prompt 组装解剖台' })
  await expect(wb).toBeVisible()

  // 1. Cache X-Ray is embedded inside Prompt Assembly with BP1..Tail ruler, byte-offset divergence diff, and baseline switcher!
  const cacheSec = wb.getByRole('region', { name: '缓存 X 光' })
  await expect(cacheSec).toContainText('历史段第 9 行的时间戳变了')
  await expect(cacheSec).toContainText('时间戳漂移')
  await expect(cacheSec).toContainText('7,342')
  await cacheSec.getByRole('combobox').selectOption(OLD_CALL)
  await expect.poll(() => xrayQueries).toContain(`?compareTo=${OLD_CALL}`)
  await expect(cacheSec).toContainText('和更早一次相比，系统段之后全部重算')

  // 2. Multi-round tool loop timeline is rendered inside Prompt Assembly.
  await expect(wb).toContainText('第 1 轮')
  await expect(wb).toContainText('第 2 轮')

  // 3. Switch to Slow-Motion Replay tab; verify vault secret never leaks, then switch to Star Map to check self_notes lane + Graph jump!
  await wb.getByRole('tab', { name: '回放' }).click()
  const stage = wb.getByRole('region', { name: /慢动作回放/ })
  await expect(stage).toBeVisible()
  await expect(wb).not.toContainText(SECRET_LABEL)
  await stage.getByRole('button', { name: '星图', exact: true }).click()

  // Inspect entity node -> shows bidirectional Knowledge Graph locator link!
  await stage.getByRole('button', { name: '节点：组会' }).click()
  const inspector = stage.getByRole('complementary', { name: '节点详情' })
  await expect(inspector).toContainText('组会')
  const graphJump = inspector.getByRole('link', { name: /在知识图谱中定位「组会」/ })
  await expect(graphJump).toHaveAttribute('href', /\/library\?tab=repo&view=graph&q=/)

  // Inspect purple self-consciousness node -> shows ┤ 一跳即止 & self-diary jump!
  await stage.getByRole('button', { name: '节点：自我笔记' }).click()
  await expect(inspector).toContainText('system_self 自我泳道（┤ 一跳即止）')
  await expect(inspector).toContainText('┤ 一跳即止（自我泳道）')

  // Inspect Round 2 orbital node -> click jump to Round 2 in Prompt Assembly!
  await stage.getByRole('button', { name: /节点：第 2 轮/ }).click()
  await inspector.getByRole('button', { name: /在「组装」中查看第 2 轮/ }).click()
  await expect(wb.getByRole('tab', { name: /组装/ })).toHaveAttribute('aria-selected', 'true')
})

test('Linear 4.0 Evidence Pane eliminates 25==25 bulk green wall, renders Markdown links, narrows answer hits, and filters live', async ({ page }) => {
  const refs = Array.from({ length: 16 }, (_, idx) => {
    if (idx === 4) {
      return {
        kind: 'source',
        id: `src-${idx}`,
        version: 1,
        text: '@QuantumTransf 谈 Gemini Embedding 2 多模态向量混合检索 https://x.com/i/status/2130671411803074956',
      }
    }
    if (idx === 11) {
      return {
        kind: 'source',
        id: `src-${idx}`,
        version: 1,
        text: '@fanxing321 提到 Gemini Decision 1 决策模型方向 https://x.com/i/status/2130156112058187918',
      }
    }
    return {
      kind: 'source',
      id: `src-${idx}`,
      version: 1,
      text: `日常闲聊背景记录 #${idx + 1}：普通讨论`,
    }
  })

  await mockApi(page, (p, route) => {
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}`) return route.fulfill({ json: { ...usageCall, refs } })
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}/trace`) {
      return route.fulfill({
        json: {
          call: { ...usageCall, refs },
          invocation: null,
          chain: [],
          planGroups: [
            { key: 'entity:1', kind: 'entity', name: '技术' },
            { key: 'entity:2', kind: 'entity', name: 'PCAS' },
          ],
          turn: {
            id: 'turn-x-1',
            thingId: null,
            question: '帮我看看最近 X 点赞和架构有关的帖子',
            answer:
              '近期点赞里有 **2 条核心帖子**：\n\n- @QuantumTransf 谈多模态混合检索 [查看帖子](https://x.com/i/status/2130671411803074956)\n- @fanxing321 谈决策模型 [查看帖子](https://x.com/i/status/2130156112058187918)',
            createdAt: NOW,
            // Simulate legacy bulk dump where all 16 refs were recorded in dependencies!
            dependencyKeys: refs.map((r) => `${r.kind}:${r.id}:${r.version}`),
          },
          run: null,
          actions: [],
        },
      })
    }
    return undefined
  })

  await page.goto(`/observe/trace/${USAGE_ID}?tab=evidence`)
  const wb = page.getByRole('region', { name: '全屏执行与 Prompt 组装解剖台' })
  await expect(wb).toBeVisible()

  // 1. Markdown renders cleanly (no raw **...** or [查看帖子](https://...) syntax)!
  await expect(wb.locator('strong', { hasText: '2 条核心帖子' })).toBeVisible()
  const postLinks = wb.getByRole('link', { name: '查看帖子' })
  await expect(postLinks).toHaveCount(2)

  // 2. Bulk 16==16 fake funnel is replaced by honest 16 -> 2 answer-hit funnel!
  await expect(wb).not.toContainText('真正用来回答的是这 16 条')
  await expect(wb).toContainText('本轮装入 16 条候选上下文，答复正文直接命中 2 条核心依据：')
  await expect(wb.getByRole('button', { name: '★ 答复命中（2）' })).toBeVisible()
  await expect(wb.getByRole('button', { name: '𝕏 帖子（2）' })).toBeVisible()
  await expect(wb.locator('.obs-ref-row.direct')).toHaveCount(2)

  // 3. Instant search box filters down to 1 matching post immediately.
  await wb.getByRole('searchbox', { name: '搜索本次依据' }).fill('QuantumTransf')
  await expect(wb.locator('.obs-ref-row')).toHaveCount(1)
  await expect(wb.locator('.obs-ref-row')).toContainText('Gemini Embedding 2')
})
