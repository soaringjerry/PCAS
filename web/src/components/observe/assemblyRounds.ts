import type { RoundToolCallItem, RoundTranscriptItem, RoundUsageItem } from '../../api/types'
import { formatToolErrorText, toolActionLabel, traceRoleLabel, type ModelCallPayload } from '../../domain/observe'
import { countHits, type groupToolRounds } from './traceWorkbenchHelpers'

export interface AssemblyRound extends RoundTranscriptItem {
  toolCalls: RoundToolCallItem[]
  previous?: RoundTranscriptItem
  legacy: boolean
  final: boolean
}

export function buildAssemblyRounds(payload: ModelCallPayload | null | undefined, groups: ReturnType<typeof groupToolRounds>): AssemblyRound[] {
  const meta = payload?.requestMeta
  const byRound = new Map<number, RoundTranscriptItem>()
  const recorded = new Set<number>()
  for (const [i, usage] of (Array.isArray(meta?.roundUsages) ? meta.roundUsages : []).entries()) {
    const round = usage.round || i + 1
    byRound.set(round, { ...usage, round })
  }
  for (const [i, turn] of (Array.isArray(meta?.roundTranscripts) ? meta.roundTranscripts : []).entries()) {
    const round = turn.round || i + 1
    recorded.add(round)
    byRound.set(round, { ...byRound.get(round), ...turn, round })
  }
  for (const { round, steps } of groups) {
    const turn = byRound.get(round) ?? { round }
    const calls = turn.toolCalls
    // Transcript messages and trace hit counts share dispatch order.
    turn.toolCalls = calls?.length ? calls.map((call, i) =>
      steps[i]?.tool === call.tool ? { ...steps[i], ...call } : call,
    ) : steps
    byRound.set(round, turn)
  }
  const turns = [...byRound.values()].sort((a, b) => a.round - b.round)
  if (turns.length <= 1 && !turns[0]?.toolCalls?.length) return []
  return turns.map((turn, i) => {
    const final = i === turns.length - 1 && !turn.toolCalls?.length
    return {
      ...turn, final, legacy: !recorded.has(turn.round),
      assistantText: turn.assistantText ?? (final ? payload?.rawOutput?.slice(0, 1000) : undefined),
      assistantTruncated: turn.assistantTruncated ?? (final && (payload?.rawOutput?.length ?? 0) > 1000),
      toolCalls: turn.toolCalls ?? [],
      previous: recorded.has(turn.round - 1) ? byRound.get(turn.round - 1) : undefined,
    }
  })
}

export function roundTokens(r: RoundUsageItem) {
  const input = r.inputTokens ?? 0
  const read = r.cachedInputTokens ?? 0
  const write = r.cacheWriteTokens ?? 0
  const uncached = Math.max(0, input - read - write)
  return { input, read, write, uncached, hit: input ? Math.min(100, Math.round(100 * read / input)) + '%' : '—' }
}

export function toolDescription(call: RoundToolCallItem) {
  return [
    [traceRoleLabel(call.role), toolActionLabel(call.tool)].filter(Boolean).join(' · '),
    call.reason && '原因 · ' + call.reason,
    call.query && '查询 · ' + call.query,
    call.summary,
    formatToolErrorText(call) || call.errorDetail,
  ].filter(Boolean).join('\n')
}

export function roundHits(round: AssemblyRound, query: string) {
  const previous = round.previous
  const fields = [
    round.assistantText, ...round.toolCalls.map(toolDescription), previous?.assistantText,
    ...(previous?.toolCalls ?? []).flatMap((call) => [call.arguments, call.output]),
  ]
  return fields.reduce<number>((sum, field) => sum + countHits(field ?? '', query), 0)
}
