import { useState } from 'react'
import { CircleAlert, Copy, KeyRound, RotateCw, ShieldAlert, Trash2 } from 'lucide-react'
import { PRIVACY_DRAWER_LABEL, PRIVACY_DRAWERS, type PrivacyDrawer } from '../../domain/memoryPolicy'
import { formatAgo } from '../../domain/time'
import { useStore } from '../../store/context'
import { mcpConfigSnippets, useMcpKeys, type CreatedMcpKey } from '../../store/mcp'
import { useToast } from '../../store/toast'
import { Checkbox } from '../controls'
import { ConfirmModal } from '../Overlay'
import { DrawerBadge } from '../PrivacyDrawerControls'
import { Button, Seg, Sheet, Spinner, Tag } from '../ui'

function OneTimeToken({ created, onDone }: { created: CreatedMcpKey; onDone: () => void }) {
  const toast = useToast()
  const [variant, setVariant] = useState<'http' | 'stdio'>('http')
  const snippets = mcpConfigSnippets(created.token)
  const copy = async (label: string, text: string) => {
    try {
      await navigator.clipboard.writeText(text)
      toast.show(`已复制${label}`)
    } catch {
      toast.show('复制失败，请手动选中复制')
    }
  }
  return (
    <div className="mcp-once" role="region" aria-label="新钥匙（只显示这一次）">
      <p className="mcp-once-title">
        <KeyRound size={15} aria-hidden="true" />
        新钥匙只显示这一次，关掉后无法再看到原文。
      </p>
      <div className="mcp-token-row">
        <code className="mcp-token" aria-label="MCP 钥匙原文">{created.token}</code>
        <Button size="sm" icon={<Copy size={13} />} onClick={() => void copy('钥匙', created.token)}>
          复制钥匙
        </Button>
      </div>
      <Seg<'http' | 'stdio'>
        label="客户端配置方式"
        value={variant}
        onChange={setVariant}
        items={[
          { value: 'http', label: 'Claude Code · HTTP' },
          { value: 'stdio', label: 'Codex CLI · pcas mcp' },
        ]}
      />
      <pre className="mcp-snippet" aria-label="MCP 客户端配置">{variant === 'http' ? snippets.http : snippets.stdio}</pre>
      <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
        <Button size="sm" icon={<Copy size={13} />} onClick={() => void copy('配置', variant === 'http' ? snippets.http : snippets.stdio)}>
          复制配置
        </Button>
        <Button size="sm" variant="quiet" onClick={onDone}>
          我已保存，收起
        </Button>
      </div>
    </div>
  )
}

/** Drawer-scoped local MCP keys for Claude Code / Codex CLI. Writes go through version history, so every one can be undone. */
export function McpKeysSettings() {
  const { state } = useStore()
  const tz = state.settings.timezone ?? 'UTC'
  const keys = useMcpKeys()
  const [name, setName] = useState('Claude Code')
  const [drawers, setDrawers] = useState<PrivacyDrawer[]>(['public', 'work'])
  const [allowWrite, setAllowWrite] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [created, setCreated] = useState<CreatedMcpKey | null>(null)
  const [revoking, setRevoking] = useState<string | null>(null)
  const sensitive = drawers.filter((d) => d === 'private' || d === 'vault')

  const toggle = (d: PrivacyDrawer) => setDrawers((cur) => (cur.includes(d) ? cur.filter((x) => x !== d) : PRIVACY_DRAWERS.filter((x) => x === d || cur.includes(x))))

  const create = async () => {
    setBusy(true)
    setError('')
    try {
      setCreated(await keys.create({ name: name.trim() || 'MCP', drawers, allowWrite }))
    } catch (e) {
      setError(e instanceof Error ? e.message : '没生成成功，请重试。')
    } finally {
      setBusy(false)
    }
  }

  if (keys.notFound) {
    return (
      <Sheet pad>
        <p className="muted" role="status">当前服务端还没提供本地 MCP 钥匙管理。升级后这里可以生成钥匙。</p>
      </Sheet>
    )
  }

  return (
    <div className="stack">
      <Sheet title="生成本地 MCP 钥匙" pad>
        <div className="stack-sm mcp-form">
          <label className="field">
            <span className="field-label">钥匙名称</span>
            <input className="input" value={name} maxLength={60} onChange={(e) => setName(e.target.value)} aria-label="钥匙名称" />
          </label>
          <div className="mcp-drawers" role="group" aria-label="这把钥匙能读的抽屉">
            {PRIVACY_DRAWERS.map((d) => (
              <Checkbox key={d} checked={drawers.includes(d)} onChange={() => toggle(d)}>
                {PRIVACY_DRAWER_LABEL[d]}
              </Checkbox>
            ))}
          </div>
          {sensitive.length > 0 && (
            <p className="callout callout-danger mcp-warn" role="alert">
              <ShieldAlert size={14} />
              <span>
                你勾选了「{sensitive.map((d) => PRIVACY_DRAWER_LABEL[d]).join('、')}」。持有这把钥匙的工具能读到这些内容
                {sensitive.includes('vault') && '；保险箱只应交给本地/内网模型，严禁发往公网云端 API'}。
              </span>
            </p>
          )}
          <Checkbox checked={allowWrite} onChange={(e) => setAllowWrite(e.target.checked)}>
            允许写入（全走 1.2 历史版本可撤回）
          </Checkbox>
          {error && (
            <p className="form-error" role="alert">
              <CircleAlert size={14} />
              {error}
            </p>
          )}
          <div>
            <Button variant="primary" size="sm" icon={<KeyRound size={13} />} disabled={busy || drawers.length === 0} onClick={() => void create()}>
              {busy ? '正在生成…' : '生成钥匙'}
            </Button>
          </div>
          {created && <OneTimeToken created={created} onDone={() => setCreated(null)} />}
        </div>
      </Sheet>

      <Sheet title="在用的钥匙">
        {keys.phase === 'loading' ? (
          <p className="row muted sheet-pad" role="status"><Spinner />读取中…</p>
        ) : keys.phase === 'failed' ? (
          <p className="form-error sheet-pad" role="alert">
            <CircleAlert size={14} />钥匙列表没读出来：{keys.problem}{' '}
            <Button size="sm" icon={<RotateCw size={13} />} onClick={keys.reload}>重试</Button>
          </p>
        ) : keys.items.length === 0 ? (
          <p className="muted sheet-pad">还没有钥匙。</p>
        ) : (
          <ul className="mcp-keys" aria-label="在用的 MCP 钥匙">
            {keys.items.map((k) => (
              <li key={k.id} className="mcp-key">
                <div className="mcp-key-main">
                  <span className="ink">{k.name}</span>
                  {k.prefix && <code className="obs-mono mcp-prefix">{k.prefix}…</code>}
                  <span className="mcp-key-drawers">
                    {k.drawers.map((d) => <DrawerBadge key={d} drawer={d} />)}
                  </span>
                  {k.allowWrite ? <Tag tone="warning">可写入</Tag> : <Tag>只读</Tag>}
                </div>
                <div className="mcp-key-meta small muted">
                  <span>创建于 {formatAgo(k.createdAt, tz)}</span>
                  <span>{k.lastUsedAt ? `最近使用 ${formatAgo(k.lastUsedAt, tz)}` : '从未使用'}</span>
                </div>
                <Button size="sm" variant="danger" icon={<Trash2 size={13} />} aria-label={`吊销 ${k.name}`} onClick={() => setRevoking(k.id)}>
                  吊销
                </Button>
              </li>
            ))}
          </ul>
        )}
      </Sheet>

      {revoking && (
        <ConfirmModal
          title="吊销这把钥匙？"
          confirm="吊销"
          cancel="先留着"
          onClose={() => setRevoking(null)}
          onConfirm={async () => {
            try {
              await keys.revoke(revoking)
              setRevoking(null)
            } catch (e) {
              setRevoking(null)
              setError(e instanceof Error ? e.message : '没吊销成功，请重试。')
            }
          }}
        >
          <p className="muted">用这把钥匙的工具会立刻失去访问权限。它已写入的内容仍可在历史版本里撤回。</p>
        </ConfirmModal>
      )}
    </div>
  )
}
