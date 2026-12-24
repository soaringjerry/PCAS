import { useCallback, useEffect, useState } from 'react'
import { Copy, KeyRound, Plus, Trash2 } from 'lucide-react'
import type { PrivacyDrawer } from '../../domain/types'
import { formatTimestamp } from '../../domain/time'
import { api } from '../../store/api'
import { useStore } from '../../store/context'
import { useToast } from '../../store/toast'
import { Chip } from '../controls'
import { SideSheet } from '../Overlay'
import { Button, Spinner, Switch, Tag } from '../ui'

export interface MCPKeyView {
  id: string
  name: string
  allowedDrawers: PrivacyDrawer[]
  allowWrite: boolean
  keyPrefix: string
  createdAt: string
  lastUsedAt?: string
  revokedAt?: string
}

const DRAWER_CHOICES: Array<{ key: PrivacyDrawer; label: string; desc: string }> = [
  { key: 'public', label: '公开', desc: '公开资料与技术书签' },
  { key: 'work', label: '工作', desc: '项目记忆、架构脉络与待办' },
  { key: 'private', label: '私人', desc: '私人邮件与日常私聊（默认不开放给终端）' },
  { key: 'vault', label: '保险箱', desc: '高敏凭据（仅限本机可信终端）' },
]

const DRAWER_LABELS: Record<PrivacyDrawer, string> = {
  public: '公开',
  work: '工作',
  private: '私人',
  vault: '保险箱',
}

export function MCPKeysDrawer({
  onChanged,
  onClose,
}: {
  onChanged?: (activeCount: number) => void
  onClose: () => void
}) {
  const { state } = useStore()
  const toast = useToast()
  const tz = state.settings.timezone ?? 'UTC'

  const [keys, setKeys] = useState<MCPKeyView[]>([])
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState(false)
  const [name, setName] = useState('')
  const [drawers, setDrawers] = useState<PrivacyDrawer[]>(['public', 'work'])
  const [allowWrite, setAllowWrite] = useState(true)
  const [freshToken, setFreshToken] = useState<{ name: string; token: string } | null>(null)
  const [error, setError] = useState('')

  const loadKeys = useCallback(async () => {
    setLoading(true)
    setError('')
    try {
      const res = await api<{ keys?: MCPKeyView[] }>('/v1/workspace/mcp-keys')
      const active = (res?.keys ?? []).filter((k) => !k.revokedAt)
      setKeys(active)
      onChanged?.(active.length)
    } catch (e) {
      setError(e instanceof Error ? e.message : '读取 MCP 钥匙失败')
    } finally {
      setLoading(false)
    }
  }, [onChanged])

  useEffect(() => {
    let alive = true
    api<{ keys?: MCPKeyView[] }>('/v1/workspace/mcp-keys')
      .then((res) => {
        if (!alive) return
        const active = (res?.keys ?? []).filter((k) => !k.revokedAt)
        setKeys(active)
        onChanged?.(active.length)
      })
      .catch((e: Error) => {
        if (alive) setError(e.message || '读取 MCP 钥匙失败')
      })
      .finally(() => {
        if (alive) setLoading(false)
      })
    return () => {
      alive = false
    }
  }, [onChanged])

  const toggleDrawer = (d: PrivacyDrawer) => {
    setDrawers((prev) => {
      if (prev.includes(d)) {
        return prev.length > 1 ? prev.filter((x) => x !== d) : prev
      }
      return [...prev, d]
    })
  }

  const createKey = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!name.trim() || drawers.length === 0) return
    setBusy(true)
    setError('')
    try {
      const res = await api<{ key: MCPKeyView; token: string }>('/v1/workspace/mcp-keys', {
        name: name.trim(),
        allowedDrawers: drawers,
        allowWrite,
      })
      setFreshToken({ name: res.key.name, token: res.token })
      setName('')
      setDrawers(['public', 'work'])
      await loadKeys()
      toast.show(`已签发 MCP 钥匙「${res.key.name}」`)
    } catch (err) {
      setError(err instanceof Error ? err.message : '签发钥匙失败')
    } finally {
      setBusy(false)
    }
  }

  const revokeKey = async (item: MCPKeyView) => {
    setBusy(true)
    setError('')
    try {
      await api(`/v1/workspace/mcp-keys/${encodeURIComponent(item.id)}`, undefined, 'DELETE')
      toast.show(`已吊销「${item.name}」`)
      await loadKeys()
    } catch (err) {
      setError(err instanceof Error ? err.message : '吊销失败')
    } finally {
      setBusy(false)
    }
  }

  const stdioSnippet = JSON.stringify(
    {
      mcpServers: {
        pcas: {
          command: 'pcas',
          args: ['mcp'],
          env: { PCAS_MCP_KEY: freshToken?.token || 'pcas_mcp_<粘贴下方签发的钥匙>' },
        },
      },
    },
    null,
    2,
  )

  return (
    <SideSheet title="写代码工具接入 (MCP)" onClose={onClose}>
      <div className="stack">
        <div className="companion-note">
          按抽屉发钥匙（默认仅开放 <strong>公开 + 工作</strong>，天然屏蔽她的 <code>system_self</code> 私房日记）；外部终端改待办或记开发笔记均自动记入历史版本，随时一键撤回。
        </div>

        {freshToken && (
          <div className="callout stack-sm" role="status">
            <strong>新钥匙「{freshToken.name}」仅显示这一次，请立即复制保存：</strong>
            <div className="row-nowrap" style={{ gap: 8 }}>
              <code className="small grow" style={{ overflowWrap: 'anywhere' }}>
                {freshToken.token}
              </code>
              <Button
                size="sm"
                icon={<Copy size={13} />}
                onClick={() => {
                  void navigator.clipboard?.writeText(freshToken.token)
                  toast.show('已复制 MCP 钥匙')
                }}
              >
                复制
              </Button>
            </div>
          </div>
        )}

        <form className="stack-sm conn-form" onSubmit={(e) => void createKey(e)}>
          <strong className="small">签发新抽屉钥匙</strong>
          <label className="stack-sm small">
            终端或项目备注名
            <input
              className="input"
              aria-label="MCP 钥匙名称"
              placeholder="例如 Claude Code · MacBook"
              value={name}
              maxLength={64}
              required
              disabled={busy}
              onChange={(e) => setName(e.target.value)}
            />
          </label>

          <div className="stack-sm">
            <span className="small">允许读取的隐私抽屉</span>
            <div className="row" style={{ gap: 6, flexWrap: 'wrap' }} role="group" aria-label="允许读取的隐私抽屉">
              {DRAWER_CHOICES.map((d) => (
                <Chip key={d.key} on={drawers.includes(d.key)} disabled={busy} onToggle={() => toggleDrawer(d.key)}>
                  {d.label}
                </Chip>
              ))}
            </div>
          </div>

          <div className="spread small">
            <span>允许勾选待办与写入开发随手记（全留版本可撤回）</span>
            <Switch label="允许 MCP 写入" checked={allowWrite} disabled={busy} onChange={setAllowWrite} />
          </div>

          {error && (
            <p className="form-error" role="alert">
              {error}
            </p>
          )}

          <div>
            <Button type="submit" size="sm" variant="primary" disabled={busy || !name.trim()}>
              <Plus size={13} /> {busy ? '签发中…' : '签发 MCP 钥匙'}
            </Button>
          </div>
        </form>

        <div className="stack-sm">
          <strong className="small">有效钥匙（{keys.length}）</strong>
          {loading ? (
            <div className="row small muted">
              <Spinner /> 正在读取钥匙列表…
            </div>
          ) : keys.length === 0 ? (
            <p className="tiny muted">尚未签发 MCP 钥匙。签发后可把下方配置贴入 Claude Code / Cursor / Codex。</p>
          ) : (
            <div className="stack-sm">
              {keys.map((k) => (
                <div key={k.id} className="in-conn-row">
                  <div className="grow" style={{ minWidth: 0 }}>
                    <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                      <KeyRound size={13} aria-hidden="true" />
                      <strong>{k.name}</strong>
                      <code className="tiny muted">{k.keyPrefix}…</code>
                      <Tag tone={k.allowWrite ? 'info' : 'neutral'}>{k.allowWrite ? '可读写' : '只读'}</Tag>
                      {k.allowedDrawers.map((d) => (
                        <Tag key={d} tone={d === 'vault' ? 'danger' : d === 'private' ? 'warning' : 'success'}>
                          {DRAWER_LABELS[d] ?? d}
                        </Tag>
                      ))}
                    </div>
                    <div className="tiny muted" style={{ marginTop: 3 }}>
                      创建于 {formatTimestamp(k.createdAt, tz)}
                      {k.lastUsedAt ? ` · 最近调用 ${formatTimestamp(k.lastUsedAt, tz)}` : ' · 尚未调用'}
                    </div>
                  </div>
                  <Button
                    size="sm"
                    variant="quiet"
                    disabled={busy}
                    aria-label={`吊销 ${k.name}`}
                    onClick={() => void revokeKey(k)}
                  >
                    <Trash2 size={13} /> 吊销
                  </Button>
                </div>
              ))}
            </div>
          )}
        </div>

        <div className="stack-sm">
          <div className="spread">
            <strong className="small">本地终端接入片段（stdio 零端口直连）</strong>
            <Button
              size="sm"
              variant="quiet"
              icon={<Copy size={12} />}
              onClick={() => {
                void navigator.clipboard?.writeText(stdioSnippet)
                toast.show('已复制 MCP 配置片段')
              }}
            >
              复制配置
            </Button>
          </div>
          <pre className="md-code tiny" style={{ margin: 0 }}>
            <code>{stdioSnippet}</code>
          </pre>
        </div>
      </div>
    </SideSheet>
  )
}
