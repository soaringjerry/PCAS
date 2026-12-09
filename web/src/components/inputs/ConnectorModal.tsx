import { useState } from 'react'
import { FlaskConical, Plus } from 'lucide-react'
import type { ConnectionItem, ConnectorTestResult } from '../../domain/inputs'
import { api } from '../../store/api'
import { useToast } from '../../store/toast'
import { Select, Stepper } from '../controls'
import { Modal } from '../Overlay'
import { Button } from '../ui'

type CreatableKind = 'email_imap' | 'calendar_ics' | 'webhook' | 'poll' | 'folder'

/** Add / Edit generic connector modal with live connectivity test & one-time webhook secret banner. */
export function ConnectorModal({
  editing,
  onSaved,
  onClose,
}: {
  editing: ConnectionItem | null
  onSaved: (webhookCred?: { id: string; token: string }) => void
  onClose: () => void
}) {
  const toast = useToast()
  const cfg = editing?.config ?? {}
  const [kind, setKind] = useState<CreatableKind>(
    (editing?.kind as CreatableKind) || 'calendar_ics',
  )
  const [name, setName] = useState(editing?.name ?? '')
  const [url, setUrl] = useState(editing?.url ?? '')
  const [tokenEnv, setTokenEnv] = useState(editing?.token_env ?? '')
  const [interval, setInterval] = useState(editing?.interval_seconds || 600)
  const [host, setHost] = useState(typeof cfg.host === 'string' ? cfg.host : '')
  const [user, setUser] = useState(typeof cfg.username === 'string' ? cfg.username : '')
  const [port, setPort] = useState(cfg.port !== undefined && cfg.port !== null ? String(cfg.port) : '993')
  const [mailbox, setMailbox] = useState(typeof cfg.mailbox === 'string' && cfg.mailbox ? cfg.mailbox : 'INBOX')
  const [busy, setBusy] = useState(false)
  const [testBusy, setTestBusy] = useState(false)
  const [testRes, setTestRes] = useState<ConnectorTestResult | null>(null)

  const activeKind = editing ? editing.kind : kind

  const buildPayload = (fallbackName?: string) => {
    const body: Record<string, unknown> = {
      ...(editing ? { id: editing.id, expected_version: editing.version, enabled: editing.enabled } : { expected_version: 0, enabled: true }),
      name: name.trim() || fallbackName || '',
      kind: activeKind,
      interval_seconds: interval,
      url: '',
      token_env: '',
      config: editing?.config ?? {},
    }
    if (activeKind === 'calendar_ics' || activeKind === 'poll' || activeKind === 'yufolo') {
      body.url = url.trim()
      body.token_env = tokenEnv.trim()
    } else if (activeKind === 'email_imap') {
      body.token_env = tokenEnv.trim()
      body.config = {
        ...(editing?.config ?? {}),
        host: host.trim(),
        username: user.trim(),
        port: Number(port) || 993,
        mailbox: mailbox.trim() || 'INBOX',
      }
    }
    return body
  }

  const runTest = async () => {
    setTestBusy(true)
    setTestRes(null)
    try {
      const res = await api<ConnectorTestResult>('/v1/connectors/test', buildPayload('connectivity-test'))
      setTestRes(res)
    } catch (e) {
      setTestRes({ ok: false, kind: activeKind, latencyMs: 0, message: e instanceof Error ? e.message : '测试连接失败' })
    } finally {
      setTestBusy(false)
    }
  }

  const save = async () => {
    if (!name.trim()) {
      toast.show('请填写通道名称')
      return
    }
    setBusy(true)
    try {
      const res = await api<{ connection: ConnectionItem; webhook_token?: string }>('/v1/connectors', buildPayload())
      toast.show(editing ? '连接器配置已更新' : '实时接入已添加')
      onSaved(res.webhook_token ? { id: res.connection.id, token: res.webhook_token } : undefined)
      onClose()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '保存连接器失败')
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal
      title={editing ? `编辑接入通道 · ${editing.name}` : '新增持续接入通道'}
      onClose={onClose}
      onSubmit={() => void save()}
      actions={
        <>
          <Button variant="quiet" type="button" disabled={testBusy || busy} onClick={() => void runTest()}>
            <FlaskConical size={13} /> {testBusy ? '测试中…' : '测试连通'}
          </Button>
          <Button variant="quiet" type="button" onClick={onClose}>取消</Button>
          <Button variant="primary" type="submit" disabled={busy || !name.trim()}>
            {editing ? '保存修改' : (<><Plus size={13} /> 添加</>)}
          </Button>
        </>
      }
    >
      <div className="hub-form-grid">
        {!editing && (
          <label className="field">
            <span className="tiny muted">接入方式</span>
            <Select
              label="接入方式"
              value={kind}
              onChange={(v) => {
                setKind(v)
                setTestRes(null)
              }}
              options={[
                { value: 'calendar_ics', label: '日历订阅（ICS / webcal://）' },
                { value: 'email_imap', label: '邮箱直连（TLS IMAP）' },
                { value: 'webhook', label: '外部应用推送（Webhook）' },
                { value: 'poll', label: '定时读取 HTTP 数据源' },
                { value: 'folder', label: '服务器本地收件目录' },
              ]}
            />
          </label>
        )}
        <label className="field">
          <span className="tiny muted">通道名称</span>
          <input className="input" placeholder="例如：学校课表 ICS / 导师邮箱" value={name} onChange={(e) => setName(e.target.value)} maxLength={200} />
        </label>

        {(activeKind === 'calendar_ics' || activeKind === 'poll' || activeKind === 'yufolo') && (
          <>
            <label className="field">
              <span className="tiny muted">{activeKind === 'calendar_ics' ? 'ICS / webcal 地址' : '数据源 HTTP 地址'}</span>
              <input className="input" placeholder="https://... 或 webcal://..." value={url} onChange={(e) => setUrl(e.target.value)} />
            </label>
            <label className="field">
              <span className="tiny muted">凭据环境变量名（可选，PCAS_CONNECTOR_*）</span>
              <input className="input" placeholder="PCAS_CONNECTOR_CAL_TOKEN" value={tokenEnv} onChange={(e) => setTokenEnv(e.target.value)} />
            </label>
          </>
        )}

        {activeKind === 'email_imap' && (
          <>
            <label className="field">
              <span className="tiny muted">IMAP 主机</span>
              <input className="input" placeholder="imap.gmail.com" value={host} onChange={(e) => setHost(e.target.value)} />
            </label>
            <label className="field">
              <span className="tiny muted">登录邮箱</span>
              <input className="input" placeholder="me@university.edu" value={user} onChange={(e) => setUser(e.target.value)} />
            </label>
            <label className="field">
              <span className="tiny muted">TLS 端口</span>
              <input className="input" value={port} onChange={(e) => setPort(e.target.value)} />
            </label>
            <label className="field">
              <span className="tiny muted">同步文件夹</span>
              <input className="input" placeholder="INBOX" value={mailbox} onChange={(e) => setMailbox(e.target.value)} />
            </label>
            <label className="field">
              <span className="tiny muted">密码环境变量名（PCAS_CONNECTOR_*）</span>
              <input className="input" placeholder="PCAS_CONNECTOR_IMAP_PASS" value={tokenEnv} onChange={(e) => setTokenEnv(e.target.value)} />
            </label>
          </>
        )}

        {activeKind !== 'webhook' && (
          <label className="field">
            <span className="tiny muted">同步间隔（秒）</span>
            <Stepper label="同步间隔" min={15} max={86400} value={interval} onChange={setInterval} />
          </label>
        )}
      </div>

      {testRes && (
        <div className={testRes.ok ? 'in-status-note' : 'callout callout-danger'} role="status" style={{ marginTop: 10 }}>
          <strong>{testRes.ok ? '连通测试通过' : '连通测试未通过'}</strong>
          {testRes.latencyMs > 0 ? `（${testRes.latencyMs} ms）` : ''}：{testRes.message}
          {testRes.samples && testRes.samples.length > 0 && (
            <div className="tiny" style={{ marginTop: 4 }}>示例：{testRes.samples.join(' / ')}</div>
          )}
        </div>
      )}
    </Modal>
  )
}
