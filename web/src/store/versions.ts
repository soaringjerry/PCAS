import { api } from './api'
import { useRead } from './studio'

export type ObjectKind = 'work_item' | 'global_handover' | 'project_handover' | 'claim' | 'entity' | 'self_state' | 'memory_privacy'
export type VersionTarget = { kind: ObjectKind; id: string }
export type Attribution = {
  actor: 'user' | 'secretary' | 'deputy' | 'system' | 'import' | 'ai' | 'mcp'
  reason: string
  triggerQuote?: string
}
export type Version = Attribution & {
  version: number
  createdAt: string
  added: number
  deleted: number
  changed: number
}
export type Conflict = {
  id: string
  fieldPath: string
  baseText: string
  baseVersion: number
  currentVersion: number
  currentCandidate: Attribution & { text: string }
  incomingCandidate: Attribution & { text: string }
}
export type Resolution = 'current' | 'incoming' | 'custom'
type Change = { kind: 'equal' | 'add' | 'delete' | 'change'; before: string; after: string }

const path = ({ kind, id }: VersionTarget) => `/v1/workspace/versions/${kind}/${encodeURIComponent(id)}`

export function useVersions(target: VersionTarget, revision: number) {
  return useRead(path(target), revision, async () => {
    const data = await api<{ items: Version[] }>(path(target))
    return data.items ?? []
  })
}

export function useConflicts({ kind, id }: VersionTarget, revision: number) {
  const url = `/v1/workspace/conflicts?${new URLSearchParams({ kind, id, state: 'open' })}`
  return useRead(url, revision, async () => (await api<{ items: Conflict[] }>(url)).items ?? [])
}

export function useVersionDiff(target: VersionTarget, from: number, to: number) {
  const url = `${path(target)}/diff?from=${from}&to=${to}`
  return useRead(url, 0, async () => (await api<{ changes: Change[] }>(url)).changes ?? [])
}

export function restoreVersion(target: VersionTarget, version: number) {
  return api<Version>(`${path(target)}/restore`, { version, reason: `退回第 ${version} 版` })
}

export function resolveConflict(id: string, choice: Resolution, customText?: string) {
  return api(`/v1/workspace/conflicts/${encodeURIComponent(id)}/resolve`, { choice, customText })
}
