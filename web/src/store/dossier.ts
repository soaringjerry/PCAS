import { useCallback, useEffect, useState } from 'react'
import type { TaskDossier } from '../domain/team'
import { api } from './api'

/** Read workspace provenance once per item and refresh after undo. */
export function useItemDossier(itemId: string) {
  const [dossier, setDossier] = useState<TaskDossier | null>(null)

  const refresh = useCallback(async () => {
    try {
      const res = await api<TaskDossier>(`/v1/workspace/items/${itemId}/dossier`)
      if (res?.when && res?.where && res?.who && res?.origin && res?.outcome) setDossier(res)
    } catch {
      // Optional enrichment.
    }
  }, [itemId])

  useEffect(() => {
    let alive = true
    api<TaskDossier>(`/v1/workspace/items/${itemId}/dossier`)
      .then((res) => {
        if (alive && res?.when && res?.where && res?.who && res?.origin && res?.outcome) setDossier(res)
      })
      .catch(() => {})
    return () => {
      alive = false
    }
  }, [itemId])

  return { dossier, refresh }
}
