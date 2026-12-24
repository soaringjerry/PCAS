import { useState, useEffect } from 'react'
import { api } from '../../../store/api'
import type { ReplayGraph } from './memoryMap'

/** Read only the current workspace overview. No fetching in an offline replay.
 * Discard extra fields such as evidence text as soon as the graph loads. */
export function useMemoryGraph(usageId: string | null) {
  const [state, setState] = useState<{ id: string; data: ReplayGraph | null }>()
  useEffect(() => {
    if (!usageId) return
    const controller = new AbortController()
    api<ReplayGraph>('/v1/workspace/knowledge/graph?limit=50', undefined, 'GET', { signal: controller.signal })
      .then((raw) => {
        if (controller.signal.aborted) return
        const nodes = (raw.nodes ?? []).map(({ key, kind, name, count, degree, communityId, betweenness, hidden }) => ({
          key,
          kind,
          name,
          count,
          degree,
          communityId,
          betweenness,
          hidden,
        }))
        const edges = (raw.edges ?? []).map(
          ({
            id,
            source,
            target,
            weight,
            kind,
            relationType,
            score,
            epistemicTier,
            evidenceClaimIds,
            evidenceSourceIds,
          }) => ({
            id,
            source,
            target,
            weight,
            kind,
            relationType,
            score,
            epistemicTier,
            evidenceClaimIds,
            evidenceSourceIds,
          }),
        )
        setState({ id: usageId, data: { nodes, edges } })
      })
      .catch(() => {
        if (!controller.signal.aborted) setState({ id: usageId, data: null })
      })
    return () => controller.abort()
  }, [usageId])
  return state?.id === usageId ? state.data : null
}
