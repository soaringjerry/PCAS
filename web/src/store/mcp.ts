import { useCallback, useEffect, useState } from 'react'
import type { PrivacyDrawer } from '../domain/memoryPolicy'
import { APIError, api } from './api'
import { readProblem } from './memories'

/** One drawer-scoped local MCP key. The secret token is only ever returned once, at creation. */
export interface McpKey {
  id: string
  name: string
  drawers: PrivacyDrawer[]
  allowWrite: boolean
  /** Leading characters of the token, safe to show again. */
  prefix?: string
  createdAt: string
  lastUsedAt: string | null
}

export interface McpKeyInput {
  name: string
  drawers: PrivacyDrawer[]
  allowWrite: boolean
}

export interface CreatedMcpKey {
  key: McpKey
  token: string
}

const BASE = '/v1/workspace/mcp-keys'

type RawMcpKey = {
  id?: string
  name?: string
  allowedDrawers?: PrivacyDrawer[]
  drawers?: PrivacyDrawer[]
  allowWrite?: boolean
  keyPrefix?: string
  prefix?: string
  createdAt?: string
  lastUsedAt?: string | null
}

function normalizeMcpKey(raw: RawMcpKey): McpKey {
  const drawers = Array.isArray(raw.allowedDrawers)
    ? raw.allowedDrawers
    : Array.isArray(raw.drawers)
      ? raw.drawers
      : []
  return {
    id: raw.id ?? '',
    name: raw.name ?? '',
    drawers,
    allowWrite: Boolean(raw.allowWrite),
    prefix: raw.keyPrefix ?? raw.prefix,
    createdAt: raw.createdAt ?? '',
    lastUsedAt: raw.lastUsedAt ?? null,
  }
}

export interface McpKeysState {
  phase: 'loading' | 'ready' | 'failed'
  items: McpKey[]
  problem: string
  /** The server does not offer MCP keys yet. */
  notFound: boolean
  reload: () => void
  create: (input: McpKeyInput) => Promise<CreatedMcpKey>
  revoke: (id: string) => Promise<void>
}

export function useMcpKeys(): McpKeysState {
  const [state, setState] = useState<{ phase: 'loading' | 'ready' | 'failed'; items: McpKey[]; problem: string; notFound: boolean }>({
    phase: 'loading',
    items: [],
    problem: '',
    notFound: false,
  })
  const [tick, setTick] = useState(0)
  const reload = useCallback(() => setTick((n) => n + 1), [])

  useEffect(() => {
    let alive = true
    api<{ keys?: RawMcpKey[]; items?: RawMcpKey[] }>(BASE)
      .then((res) => {
        const rawList = Array.isArray(res?.keys) ? res.keys : Array.isArray(res?.items) ? res.items : []
        if (alive) setState({ phase: 'ready', items: rawList.map(normalizeMcpKey), problem: '', notFound: false })
      })
      .catch((e: unknown) => {
        if (!alive) return
        const notFound = e instanceof APIError && (e.status === 404 || e.status === 405 || e.status === 501)
        setState({ phase: 'failed', items: [], problem: notFound ? '' : readProblem(e), notFound })
      })
    return () => { alive = false }
  }, [tick])

  const create = useCallback(async (input: McpKeyInput) => {
    const res = await api<{ key: RawMcpKey; token: string }>(BASE, {
      name: input.name,
      allowedDrawers: input.drawers,
      allowWrite: input.allowWrite,
    })
    const created: CreatedMcpKey = { key: normalizeMcpKey(res.key), token: res.token }
    setState((prev) => ({ ...prev, phase: 'ready', items: [created.key, ...prev.items.filter((k) => k.id !== created.key.id)] }))
    return created
  }, [])

  const revoke = useCallback(async (id: string) => {
    await api(`${BASE}/${encodeURIComponent(id)}`, undefined, 'DELETE')
    setState((prev) => ({ ...prev, items: prev.items.filter((k) => k.id !== id) }))
  }, [])

  return { ...state, reload, create, revoke }
}

export const MCP_HTTP_URL = 'http://127.0.0.1:8090/mcp'

/** Ready-to-paste MCP client configs for a freshly issued token. */
export function mcpConfigSnippets(token: string): { http: string; stdio: string } {
  const http = {
    mcpServers: {
      pcas: { type: 'http', url: MCP_HTTP_URL, headers: { Authorization: `Bearer ${token}` } },
    },
  }
  const stdio = {
    mcpServers: {
      pcas: { command: 'pcas', args: ['mcp'], env: { PCAS_MCP_KEY: token } },
    },
  }
  return { http: JSON.stringify(http, null, 2), stdio: JSON.stringify(stdio, null, 2) }
}
