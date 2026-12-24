import { useContext, useState } from 'react'
import type { CuriosityStatus, DreamStatus } from '../domain/self'
import { api, APIError } from './api'
import { StoreContext } from './context'
import { useRead } from './studio'
import { useToast } from './toast'

export const selfPath = '/v1/workspace/self'

export function useSelfAction() {
  const [busy, setBusy] = useState(false)
  const toast = useToast()
  const run = async (work: () => Promise<void>) => {
    if (busy) return
    setBusy(true)
    try {
      await work()
    } catch (error) {
      toast.show(error instanceof APIError ? error.message : '操作未完成，请稍后重试。')
    } finally {
      setBusy(false)
    }
  }
  return { busy, run }
}

// Optional on Home. Each feed can succeed independently of the other.
export function useDreamStatus() {
  const url = selfPath + '/dream/status'
  const rev = useContext(StoreContext)?.state.revision ?? 0
  const [read, refresh] = useRead(url, rev, () => api<DreamStatus>(url))
  const status = read.phase === 'ready' ? read.value : null
  const [answered, setAnswered] = useState<string[]>([])
  const questions = (status?.clarifications ?? []).filter((q) => q.state === 'open' && !answered.includes(q.id))
  async function answer(id: string, state: 'resolved' | 'dismissed') {
    await api(selfPath + '/dream/clarifications/' + encodeURIComponent(id), { state })
    setAnswered((prev) => [...prev, id])
  }
  return { status, refresh, questions, answer }
}

export function useCuriosityStatus(includeShown = false) {
  const url = selfPath + '/curiosity/status'
  const rev = useContext(StoreContext)?.state.revision ?? 0
  const [read, refresh] = useRead(url, rev, () => api<CuriosityStatus>(url))
  const status = read.phase === 'ready' ? read.value : null
  const [answered, setAnswered] = useState<string[]>([])
  const nudges = (status?.pendingNudges ?? status?.nudges ?? []).filter((n) =>
    (n.state === 'pending' || (includeShown && n.state === 'shown')) && !answered.includes(n.id))
  async function respond(id: string, state: 'liked' | 'dismissed') {
    await api(selfPath + '/curiosity/nudges/' + encodeURIComponent(id), { state })
    setAnswered((prev) => [...prev, id])
  }
  return { status, refresh, nudges, respond }
}
