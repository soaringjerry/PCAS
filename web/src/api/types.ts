import type { ToolTraceItem } from '../domain/observeUsage'

export interface RoundToolCallItem extends Omit<ToolTraceItem, 'round'> {
  id?: string
  arguments?: string
  argumentsTruncated?: boolean
  output?: string
  outputBytes?: number
  truncated?: boolean
}

export interface RoundUsageItem {
  round: number
  inputTokens?: number
  cachedInputTokens?: number
  cacheWriteTokens?: number
  outputTokens?: number
  costUsd?: number
  toolsHash?: string
  toolsOffered?: boolean
  movingBreakpoint?: boolean
}

export interface RoundTranscriptItem extends RoundUsageItem {
  toolsDisabledWhy?: string
  appendedBytes?: number
  durationMs?: number
  finishReason?: string
  synthesisRetry?: boolean
  assistantText?: string
  assistantTruncated?: boolean
  toolCalls?: RoundToolCallItem[]
}
