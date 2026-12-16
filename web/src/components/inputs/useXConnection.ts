import { useEffect, useState } from 'react'
import { useSearchParams } from 'react-router'
import type { XProgress, XStatus } from '../../domain/inputs'
import { api } from '../../store/api'
import { useToast } from '../../store/toast'

export const xPath = '/v1/connectors/x'
export const streamNames: Record<string, string> = {
  posts: '推文与回复', bookmarks: '收藏', likes: '点赞',
  tweets: '推文详情', users: '作者信息',
  identity: '账号验证', token: '授权刷新',
}

export function formatXInterval(minutes?: number): string {
  const m = minutes || 1440
  if (m >= 1440 && m % 1440 === 0) return `${m / 1440} 天`
  if (m >= 60 && m % 60 === 0) return `${m / 60} 小时`
  return `${m} 分钟`
}

function normalizeXStatus(status: XStatus | null | undefined): XStatus | null {
  if (!status) return null
  return {
    ...status,
    autoSync: Boolean(status.autoSync),
    syncIntervalMinutes: status.syncIntervalMinutes || 1440,
    accounts: Array.isArray(status.accounts) ? status.accounts : [],
  }
}

export function useXConnection() {
  const [status, setStatus] = useState<XStatus | null>(null)
  const [busy, setBusy] = useState(false)
  const [syncing, setSyncing] = useState(false)
  const [summary, setSummary] = useState('')
  const [params, setParams] = useSearchParams()
  const toast = useToast()

  useEffect(() => {
    let active = true
    api<XStatus>(xPath + '/status').then((v) => {
      if (active) setStatus(normalizeXStatus(v))
    }).catch(() => { if (active) setSummary('无法读取 X 连接状态') })
    return () => { active = false }
  }, [])

  useEffect(() => {
    const result = params.get('x')
    if (!result) return
    toast.show(result === 'connected' ? '已连接 X 账号，可立即同步' : 'X 授权未完成，请重新连接')
    const next = new URLSearchParams(params)
    next.delete('x')
    next.delete('reason')
    next.set('panel', 'x-settings')
    setParams(next, { replace: true })
  }, [params, setParams, toast])

  useEffect(() => {
    if (!syncing) return
    let active = true
    const timer = window.setInterval(() => {
      void api<XProgress>(xPath + '/sync-progress').then((p) => {
        if (active && p.running) setSummary(`正在同步 @${p.account || ''} ${streamNames[p.stream ?? ''] ?? ''} · 扫描 ${p.listed} · 新增 ${p.imported}`)
      }).catch(() => undefined)
    }, 1200)
    return () => { active = false; window.clearInterval(timer) }
  }, [syncing])

  async function run(action: () => Promise<void>) {
    if (busy) return false
    setBusy(true)
    setSummary('')
    try {
      await action()
      return true
    } catch (err) {
      const msg = err instanceof Error ? err.message : '操作失败，请稍后重试'
      toast.show(msg)
      setSummary(msg)
      return false
    } finally {
      setBusy(false)
    }
  }

  const save = (patch: Record<string, string | number | boolean>) => run(async () => {
    setStatus(normalizeXStatus(await api<XStatus>(xPath + '/config', patch, 'PUT')))
    toast.show('已保存 X 配置')
  })
  const authorize = () => run(async () => {
    const { authUrl } = await api<{ authUrl: string }>(xPath + '/auth-url', {})
    window.location.assign(authUrl)
  })
  const disconnect = (account: string) => run(async () => {
    const query = account ? '?account=' + encodeURIComponent(account) : ''
    setStatus(normalizeXStatus(await api<XStatus>(xPath + '/connection' + query, undefined, 'DELETE')))
    toast.show('已断开 X 连接，已入库内容保留')
  })
  const test = (account: string) => run(async () => {
    try {
      const v = await api<{ username: string; latencyMs: number; streams: string[] }>(xPath + '/test', { account })
      setSummary(`@${v.username} 连接正常 · ${v.latencyMs} ms · ${(v.streams ?? []).map((s) => streamNames[s]).join('、')}`)
    } finally {
      setStatus(normalizeXStatus(await api<XStatus>(xPath + '/status')))
    }
  })
  const sync = (account = '') => run(async () => {
    setSyncing(true)
    setSummary('正在连接 X…')
    try {
      const p = await api<XProgress>(xPath + '/sync', { account })
      setSummary(`扫描 ${p.listed} · 新增 ${p.imported} · 跳过 ${p.duplicates}` +
        (p.deferred ? ` · ${p.deferred} 项限流，稍后重试` : '') + (p.failed ? ` · ${p.failed} 项失败` : ''))
    } finally {
      setSyncing(false)
      setStatus(normalizeXStatus(await api<XStatus>(xPath + '/status')))
    }
  })
  return { status, busy, summary, save, authorize, disconnect, test, sync }
}

export type XConnection = ReturnType<typeof useXConnection>
