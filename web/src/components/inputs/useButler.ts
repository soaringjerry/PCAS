import { useEffect, useRef, useState } from 'react'
import { useSearchParams } from 'react-router'
import { api, APIError } from '../../store/api'
import { useToast } from '../../store/toast'

const senderBase = '/v1/connectors/google-sender'
const actionsBase = '/v1/workspace/butler/actions'

interface SenderStatus {
  configured: boolean
  connected: boolean
  email?: string
  redirectUri: string
}

export interface ButlerAction {
  id: string
  kind: 'email_reply_draft' | 'bill_expiry_alert' | 'partner_followup' | 'email' | 'bill'
  state: 'draft' | 'awaiting_approval' | 'approved' | 'sending' | 'sent' | 'failed' | 'uncertain' | 'ignored'
  revision: number
  callbackToken: string
  from?: string
  recipient?: string
  subject: string
  rationale: string
  draftBody?: string
  expiresOrDueAt?: string
  lastError?: string
  updatedAt: string
}

type Operation = 'approve' | 'edit' | 'ignore' | 'task' | 'handled'
const receipts: Record<Operation, string> = {
  approve: '邮件已发送', edit: '已保存新版本，请核对后批准', ignore: '已忽略', task: '已建待办跟进', handled: '已标记为已处理',
}

export const sendWarnings = {
  uncertain: '发送结果未知，请先核对已发送邮件，系统不会自动重发',
  failed: '发送失败，系统不会自动重发',
}

async function readButler(signal?: AbortSignal) {
  const [status, list] = await Promise.allSettled([
    api<SenderStatus>(senderBase + '/status', undefined, 'GET', { signal }),
    api<{ actions: ButlerAction[] }>(actionsBase, undefined, 'GET', { signal }),
  ])
  return {
    sender: status.status === 'fulfilled' ? status.value : null,
    actions: list.status === 'fulfilled' ? list.value.actions ?? [] : null,
    error: [
      status.status === 'rejected' && '无法读取发信授权状态',
      list.status === 'rejected' && '无法读取审批记录',
    ].filter(Boolean).join('，'),
  }
}

export function useButler() {
  const [params, setParams] = useSearchParams()
  const toast = useToast()
  const [{ sender, actions, error }, setData] = useState<Awaited<ReturnType<typeof readButler>>>({
    sender: null, actions: null, error: '',
  })
  const [submitting, setSubmitting] = useState(false)
  const busy = submitting || (!actions && !error)
  const [notice, setNotice] = useState('')
  const callbackHandled = useRef(false)

  useEffect(() => {
    if (params.get('googleSender') !== 'connected') {
      callbackHandled.current = false
      return
    }
    if (callbackHandled.current) return
    callbackHandled.current = true
    const next = new URLSearchParams(params)
    next.delete('googleSender')
    next.set('panel', 'butler')
    setParams(next, { replace: true })
    toast.show('已连接独立 Gmail 发信账号（gmail.send）')
  }, [params, setParams, toast])

  async function refresh() {
    setData(await readButler())
  }

  useEffect(() => {
    const controller = new AbortController()
    readButler(controller.signal).then((data) => {
      if (!controller.signal.aborted) setData(data)
    })
    return () => controller.abort()
  }, [])

  async function run(request: () => Promise<void>) {
    if (busy) return false
    setSubmitting(true)
    setNotice('')
    try {
      await request()
      return true
    } catch (err) {
      const message = err instanceof Error ? err.message : '操作失败，请稍后再试'
      setNotice(message)
      toast.show(message)
      return false
    } finally {
      setSubmitting(false)
    }
  }

  const save = (clientId: string, clientSecret: string) => run(async () => {
    const sender = await api<SenderStatus>(senderBase + '/config', { clientId: clientId.trim(), clientSecret: clientSecret.trim() }, 'PUT')
    setData((prev) => ({ ...prev, sender }))
    toast.show('已保存独立发信凭据，请继续授权 Gmail 发信')
  })

  const authorize = () => run(async () => {
    const { authUrl } = await api<{ authUrl: string; redirectUri: string }>(senderBase + '/auth-url', {})
    window.location.assign(authUrl)
  })

  const disconnect = () => run(async () => {
    const sender = await api<SenderStatus>(senderBase + '/disconnect', {})
    setData((prev) => ({ ...prev, sender }))
    toast.show('已断开发信授权，Gmail 只读同步不受影响')
  })

  const patrol = () => run(async () => {
    const { queued } = await api<{ queued: number }>(actionsBase + '/patrol', {})
    toast.show(queued ? '已加入 ' + queued + ' 项巡检任务，稍后刷新查看结果' : '没有新的巡检任务')
    await refresh()
  })

  const act = (action: ButlerAction, op: Operation, draftBody?: string) => run(async () => {
    const { id, revision, callbackToken } = action
    try {
      const updated = await api<ButlerAction>(actionsBase + '/' + encodeURIComponent(id) + '/' + op, {
        revision, callbackToken, ...(op === 'edit' && { draftBody }),
      })
      setData((prev) => ({
        ...prev, actions: prev.actions && prev.actions.map((a) => a.id === id ? updated : a),
      }))
      toast.show(receipts[op])
    } catch (err) {
      // Reconcile with Telegram and the one-shot send result. Never replay a POST.
      await refresh()
      if (err instanceof APIError) {
        if (err.status === 409 && err.code === 'gmail_send_authorization_required') {
          throw new Error('请先在上方授权 Gmail 发信（gmail.send），再核对草稿并批准发送。', { cause: err })
        }
        if (err.status === 409) throw new Error('此版本已失效，请核对最新记录。', { cause: err })
        if (err.code === 'send_failed') throw new Error(sendWarnings.failed, { cause: err })
        if (err.code === 'send_uncertain') throw new Error(sendWarnings.uncertain, { cause: err })
      }
      if (op === 'approve' && (!(err instanceof APIError) || err.status >= 500)) throw new Error(sendWarnings.uncertain, { cause: err })
      throw err
    }
  })

  const pending: ButlerAction[] = []
  const history: ButlerAction[] = []
  for (const action of actions ?? []) {
    if (action.state === 'awaiting_approval' || action.state === 'draft') pending.push(action)
    else history.push(action)
  }
  const pendingCount = pending.filter((a) => a.state === 'awaiting_approval').length

  return {
    sender, pending, pendingCount, history, busy, error, notice, loaded: actions !== null,
    refresh: () => run(refresh), save, authorize, disconnect, patrol, act,
  }
}

export type Butler = ReturnType<typeof useButler>
