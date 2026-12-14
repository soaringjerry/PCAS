import { useState } from 'react'
import { Copy, RefreshCw, Send, ShieldCheck } from 'lucide-react'
import { formatTimestamp } from '../../domain/time'
import { useStore } from '../../store/context'
import { useToast } from '../../store/toast'
import { ConfirmModal, SideSheet } from '../Overlay'
import { Button, Fold, Spinner, Tag } from '../ui'
import { sendWarnings, type Butler, type ButlerAction } from './useButler'

function SenderSetup({ butler }: { butler: Butler }) {
  const { sender, busy } = butler
  const toast = useToast()
  const [clientId, setClientId] = useState('')
  const [secret, setSecret] = useState('')
  const [confirm, setConfirm] = useState(false)

  return (
    <section className="stack-sm" aria-label="独立发信授权">
      <h3 className="small">独立发信授权（仅 gmail.send）</h3>
      <p className="tiny muted">发信凭据与 Gmail 只读同步分开保存。只有你逐封批准后，Butler 才会发送邮件。</p>
      {sender?.connected ? (
        <div className="in-connected-bar">
          <strong className="small"><ShieldCheck size={14} className="in-ok-icon" /> 已连接 {sender.email}</strong>
          <Button size="sm" variant="quiet" disabled={busy} onClick={() => setConfirm(true)}>断开发信授权</Button>
        </div>
      ) : sender ? (
        <>
          <div className="in-action-strip">
            <Button size="sm" variant="primary" disabled={busy || !sender.configured || !!clientId || !!secret}
              onClick={() => void butler.authorize()}>
              <ShieldCheck size={14} />授权 Gmail 发信
            </Button>
            {!sender.configured && <span className="tiny muted">请先保存发信专用的 OAuth 凭据</span>}
          </div>
          <Fold title="发信 OAuth 配置" defaultOpen={!sender.configured} summary={sender.configured ? '已配置' : '未配置'}>
            <div className="stack-sm">
              <div className="in-redirect-box">
                <span className="tiny muted">在 Google Cloud 中登记此授权重定向 URI</span>
                <div className="row">
                  <code className="tiny grow">{sender.redirectUri}</code>
                  <Button size="sm" variant="quiet" onClick={async () => {
                    try {
                      await navigator.clipboard.writeText(sender.redirectUri)
                      toast.show('已复制回调地址')
                    } catch {
                      toast.show('无法访问剪贴板，请手动复制回调地址')
                    }
                  }}><Copy size={12} />复制</Button>
                </div>
              </div>
              <label className="field"><span>Client ID</span>
                <input className="input" value={clientId} disabled={busy} onChange={(e) => setClientId(e.target.value)} />
              </label>
              <label className="field"><span>Client Secret</span>
                <input className="input" type="password" autoComplete="new-password" value={secret} disabled={busy} onChange={(e) => setSecret(e.target.value)} />
              </label>
              <div>
                <Button size="sm" disabled={busy || !clientId.trim() || !secret.trim()} onClick={async () => {
                  if (await butler.save(clientId, secret)) {
                    setClientId('')
                    setSecret('')
                  }
                }}>保存发信配置</Button>
              </div>
            </div>
          </Fold>
        </>
      ) : !butler.error && <Spinner />}
      {confirm && (
        <ConfirmModal title="断开 Gmail 发信授权？" confirm="确认断开" cancel="取消" onClose={() => setConfirm(false)}
          onConfirm={() => { setConfirm(false); void butler.disconnect() }}>
          断开后需要重新授权才能发信。只读同步和待审批草稿将保留。
        </ConfirmModal>
      )}
    </section>
  )
}

const stateLabels: Record<ButlerAction['state'], string> = {
  draft: '改写中', awaiting_approval: '待处理', approved: '已批准', sending: '发送中',
  sent: '已发送', ignored: '已忽略', failed: '发送失败', uncertain: '结果未知',
}

function ActionCard({ action, butler, timezone }: { action: ButlerAction; butler: Butler; timezone: string }) {
  const [edit, setEdit] = useState<string | null>(null)
  const { state, kind, revision } = action
  const bill = kind === 'bill_expiry_alert' || kind === 'bill'
  const awaiting = state === 'awaiting_approval'
  const pending = awaiting || state === 'draft'
  const warning = state === 'uncertain' || state === 'failed' ? sendWarnings[state] : ''
  const { busy, act } = butler
  const length = Array.from(edit ?? '').length

  return (
    <article className="in-card small" aria-label={action.subject}>
      <div className="spread" style={{ flexWrap: 'wrap', gap: 6 }}>
        <strong>{bill ? '账单与到期检查' : (awaiting ? '待批准回复' : '邮件回复') + ' · 第 ' + revision + ' 版'}</strong>
        <Tag tone={warning ? 'danger' : state === 'sent' || state === 'approved' ? 'success' : 'neutral'}>
          {bill && state === 'approved' ? '已处理' : stateLabels[state]}
        </Tag>
      </div>
      {warning && <div role="alert" className="form-error">{warning}</div>}
      <div className="stack-sm">
        <strong>{action.subject}</strong>
        {!bill && <div>收件人 {action.recipient}</div>}
        {!bill && pending && <div>发件人 {butler.sender ? butler.sender.email || '尚未授权 gmail.send' : '授权状态未知'}</div>}
        {action.from && <div className="tiny muted">来信人 {action.from}</div>}
        {action.expiresOrDueAt && <div>到期 {formatTimestamp(action.expiresOrDueAt, timezone)}</div>}
        <p className="muted">{action.rationale}</p>
      </div>
      {action.lastError === 'butler_output_invalid' && <div role="alert" className="form-error">改写未成功，请核对原稿或直接修改正文。</div>}
      {!bill && (edit === null ? (
        <div className="in-subpanel" style={{ whiteSpace: 'pre-wrap' }}>{action.draftBody}</div>
      ) : (
        <label className="field">
          <span>回复正文（{length} / 1200）</span>
          <textarea className="input" rows={7} value={edit} disabled={busy} onChange={(e) => setEdit(e.target.value)} />
        </label>
      ))}
      {pending ? (
        <div className="in-channel-actions">
          {edit !== null ? (
            <>
              <Button size="sm" variant="primary" disabled={busy || !edit.trim() || length > 1200}
                onClick={() => void act(action, 'edit', edit)}>保存草稿</Button>
              <Button size="sm" variant="quiet" disabled={busy} onClick={() => setEdit(null)}>取消</Button>
            </>
          ) : (
            <>
              {bill && awaiting && <>
                <Button size="sm" variant="primary" disabled={busy} onClick={() => void act(action, 'task')}>建待办跟进</Button>
                <Button size="sm" disabled={busy} onClick={() => void act(action, 'handled')}>已处理</Button>
              </>}
              {!bill && awaiting && <Button size="sm" variant="primary" disabled={busy || !butler.sender}
                onClick={() => void act(action, 'approve')}><Send size={12} />批准发送</Button>}
              {!bill && <Button size="sm" disabled={busy} onClick={() => setEdit(action.draftBody ?? '')}>修改草稿</Button>}
              <Button size="sm" variant="quiet" disabled={busy} onClick={() => void act(action, 'ignore')}>忽略</Button>
            </>
          )}
        </div>
      ) : action.updatedAt && <div className="tiny muted">{formatTimestamp(action.updatedAt, timezone)}</div>}
    </article>
  )
}

export function ButlerDrawer({ butler, onClose }: { butler: Butler; onClose: () => void }) {
  const timezone = useStore().state.settings.timezone ?? 'UTC'
  const [history, setHistory] = useState(false)
  const actions = history ? butler.history : butler.pending
  const warnings = butler.history.filter((a) => a.state === 'uncertain' || a.state === 'failed').length

  return (
    <SideSheet title="Butler 邮件巡检与发信审批" top={<span className="tiny muted">第一双手</span>} onClose={onClose}>
      <div className="stack" style={{ overflowWrap: 'anywhere' }}>
        <SenderSetup butler={butler} />
        <section className="stack-sm" aria-label="待审批草稿与账单到期巡检">
          <div className="in-card-head">
            <h3 className="small">待审批草稿与账单到期巡检</h3>
            <Button size="sm" disabled={butler.busy} onClick={() => void butler.patrol()}>立即巡检</Button>
          </div>
          <div className="spread" style={{ flexWrap: 'wrap', gap: 6 }}>
            <div className="in-tabs" role="group" aria-label="审批记录筛选">
              <button type="button" className={'in-tab' + (!history ? ' active' : '')} aria-pressed={!history}
                onClick={() => setHistory(false)}>待处理 {butler.loaded && <span className="in-tab-badge">{butler.pending.length}</span>}</button>
              <button type="button" className={'in-tab' + (history ? ' active' : '')} aria-pressed={history}
                onClick={() => setHistory(true)}>历史记录 {warnings > 0 && <span className="in-tab-badge warn">{warnings} 项异常</span>}</button>
            </div>
            <Button size="sm" variant="quiet" disabled={butler.busy} onClick={() => void butler.refresh()}>
              <RefreshCw size={12} />刷新
            </Button>
          </div>
          {butler.error && <div role="alert" className="form-error">{butler.error}，请刷新。</div>}
          {butler.notice && <div role="alert" className="form-error">{butler.notice}</div>}
          {!butler.loaded && !butler.error && <Spinner />}
          {butler.loaded && !actions.length && <p className="small muted">{history ? '暂无历史记录' : '暂无待处理的草稿或账单'}</p>}
          {actions.map((action) => (
            <ActionCard key={action.id + ':' + action.callbackToken} action={action} butler={butler} timezone={timezone} />
          ))}
        </section>
      </div>
    </SideSheet>
  )
}
