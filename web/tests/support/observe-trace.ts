import type { Page, Route } from '@playwright/test'
import type { State } from '../../src/domain/types'
import { replayBundle } from './observe-replay'

// Synthetic fixtures only: no real names, handles or records.
export const NOW = '2031-03-04T09:00:00.000Z'
export const USAGE_ID = 'usage-replay-1'
export const CALL_ID = '44444444-4444-4444-8444-444444444441'
const PREV_CALL = '44444444-4444-4444-8444-444444444440'
export const OLD_CALL = '44444444-4444-4444-8444-44444444443f'

export function baseState(): State {
  return {
    version: 1, revision: 3, budgetUsage: 0, memoryTotal: 3, notices: [],
    settings: { timezone: 'UTC', dailyBudget: 20, autoAccept: false, wakeIdeas: true, followUps: true, dailyReviewAt: '21:00' },
    projects: [], tasks: [], ideas: [], docs: [], runs: [], candidates: [], memories: [], sources: [],
    jobs: [], activity: [], excludedMemories: {}, agents: [], samples: [],
  }
}

/** Returns the fulfil promise when it answered the call, undefined to fall through. */
type Handler = (path: string, route: Route, url: URL) => Promise<void> | undefined

/** One mock for every `/v1` call; `extra` answers first, unknown paths get an empty object. */
export async function mockApi(page: Page, extra: Handler) {
  const state = baseState()
  await page.route('**/v1/**', async (route) => {
    const url = new URL(route.request().url())
    const p = url.pathname
    const handled = extra(p, route, url)
    if (handled !== undefined) return handled
    if (p === '/v1/workspace') return route.fulfill({ json: state })
    if (p === '/v1/workspace/roles' || p === '/v1/workspace/situation') return route.fulfill({ status: 404, json: { error: 'not_found' } })
    if (p === '/v1/workspace/commands') return route.fulfill({ json: { ...state, revision: state.revision + 1 } })
    return route.fulfill({ json: {} })
  })
}

// ---------- Observe v4 fixtures ----------

export const usageCall = {
  id: USAGE_ID, callId: CALL_ID, hasPayload: true, at: NOW, purpose: 'secretary.answer', agentId: null, model: 'synthetic-model',
  inputTokens: 10000, cachedInputTokens: 7000, outputTokens: 200, cost: 0.02, turnId: null, runId: null, jobId: null, refs: [],
  tier: 'balanced', inputEstimated: false, outputEstimated: false, costEstimated: false, durationMs: 3800,
}

export const payload = {
  callId: CALL_ID, executionId: 'exec-1', rootExecutionId: 'exec-1', usageId: USAGE_ID, function: 'secretary.answer', stage: 'answer',
  provider: 'synthetic', model: 'synthetic-model', promptName: 'secretary', instructionHash: 'h', schemaName: '', outcome: 'returned',
  errorCode: '', accountingState: 'settled', attempt: 1, attemptLimit: 1, createdAt: NOW, startedAt: NOW, finishedAt: NOW,
  durationMs: 3800, inputTokens: 10000, cachedInputTokens: 7000, outputTokens: 200, cost: 0.02, hasPayload: true, truncated: false,
  instructions: '示例系统说明', modelInput: '{"q":"下周的安排"}', rawOutput: '{"answer":"好的"}', errorDetail: '',
}

const head = Array.from({ length: 8 }, (_, i) => `历史第 ${i + 1} 行：相同的上下文`)
const tail = Array.from({ length: 6 }, (_, i) => `之后第 ${i + 1} 行：相同的结尾`)

export function cacheReport(compareTo: string | null) {
  const manual = compareTo === OLD_CALL
  return {
    schema: 'pcas.cache-xray/v1', status: 'ok', baselineMode: manual ? 'manual' : 'previous_turn',
    current: { callId: CALL_ID, at: NOW, model: 'synthetic-model', inputTokens: 10000 },
    baseline: manual
      ? { callId: OLD_CALL, at: '2031-03-04T08:00:00Z', model: 'synthetic-model', label: '更早一次', inputTokens: 9000 }
      : { callId: PREV_CALL, at: '2031-03-04T08:58:00Z', model: 'synthetic-model', label: '上一轮', inputTokens: 9800 },
    candidates: [
      { callId: PREV_CALL, at: '2031-03-04T08:58:00Z', label: '上一轮', inputTokens: 9800 },
      { callId: OLD_CALL, at: '2031-03-04T08:00:00Z', label: '更早一次', inputTokens: 9000 },
    ],
    segments: {
      current: [
        { id: 'c1', bp: 'bp1', startByte: 0, endByte: 4000 },
        { id: 'c2', bp: 'bp2', startByte: 4000, endByte: 7000 },
        { id: 'c3', bp: 'bp3', startByte: 7000, endByte: 9500 },
        { id: 'c4', bp: 'tail', startByte: 9500, endByte: 10000 },
      ],
      baseline: [
        { id: 'p1', bp: 'bp1', startByte: 0, endByte: 4000 },
        { id: 'p2', bp: 'bp2', startByte: 4000, endByte: 7000 },
        { id: 'p3', bp: 'bp3', startByte: 7000, endByte: 9300 },
        { id: 'p4', bp: 'tail', startByte: 9300, endByte: 9800 },
      ],
    },
    commonPrefixBytes: 7342, rawMismatchByte: 7342, toolsEqual: true, instructionsEqual: true,
    breakpoints: [
      { id: 'bp1', label: 'BP1', byte: 4000, hit: true },
      { id: 'bp3', label: 'BP3', byte: 9500, hit: false },
    ],
    divergence: {
      byteOffset: 7342, charOffset: 6120, target: 'input', segmentId: 'c3', segmentLabel: 'BP3 (History)',
      line: 212, column: 17, sectionLine: 9,
      window: {
        prev: [...head, '当前时间：2031-03-04 08:58', ...tail].join('\n'),
        curr: [...head, '当前时间：2031-03-04 09:00', ...tail].join('\n'),
      },
    },
    causes: [{ code: 'volatile_timestamp', confidence: 0.9, label: '时间戳漂移', detail: '每轮都把当前时间写进历史段。', fixHint: '把时间戳挪到 Tail 段' }],
    verdict: {
      tone: 'warn', hitRatio: 0.73, savedUsd: 0.0123, wastedUsd: 0.0042, deltaUsd: -0.0042,
      text: manual ? '和更早一次相比，系统段之后全部重算' : '历史段第 9 行的时间戳变了，之后 2,658 B 全部重算',
    },
    rounds: [
      { round: 1, cachedReadTokens: 7000, cacheWriteTokens: 2000, uncachedTokens: 1000, costUsd: 0.012 },
      { round: 2, cachedReadTokens: 9000, cacheWriteTokens: 0, uncachedTokens: 500, costUsd: 0.004 },
    ],
  }
}

export async function mockTrace(page: Page, log: { replay: number; xray: string[]; all: string[] }) {
  await mockApi(page, (p, route, url) => {
    log.all.push(p + url.search)
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}`) return route.fulfill({ json: usageCall })
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}/trace`) {
      return route.fulfill({ json: { call: usageCall, invocation: null, chain: [], planGroups: [], turn: null, run: null, actions: [] } })
    }
    if (p === `/v1/workspace/usage/calls/${USAGE_ID}/replay`) {
      log.replay++
      return route.fulfill({ json: replayBundle() })
    }
    if (p === `/v1/workspace/model-calls/${CALL_ID}/payload`) return route.fulfill({ json: payload })
    if (p === `/v1/workspace/model-calls/${CALL_ID}/cache-xray`) {
      log.xray.push(url.search)
      return route.fulfill({ json: cacheReport(url.searchParams.get('compareTo')) })
    }
    return undefined
  })
}
