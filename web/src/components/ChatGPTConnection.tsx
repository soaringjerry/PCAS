import { formatTimestamp } from '../domain/time'
import { useCallback, useEffect, useState } from 'react'
import { api } from '../store/api'
import { CircleAlert, Copy, ExternalLink, Plus, RotateCw, Settings2, Sparkles } from 'lucide-react'
import { SideSheet } from './Overlay'
import { Button, Progress, Switch, Tag } from './ui'
import { Select } from './controls'
import { useStore } from '../store/context'

interface Account { account: null | { type: string; email?: string; planType?: string } }
interface Login { verificationUrl: string; userCode: string; loginId: string }
interface Limits {
  rateLimits: {
    primary?: { usedPercent: number; resetsAt: number }
    secondary?: { usedPercent: number; resetsAt: number }
    credits?: { hasCredits?: boolean; unlimited?: boolean; balance?: string | number | null }
    spendControlReached?: boolean
  }
}

interface DirectAccount { client_id: string; email?: string; connected: boolean; plan_enabled: boolean; verified: boolean; paused: boolean; model?: string; model_manual?: boolean }
interface DirectStatus { accounts: DirectAccount[]; active_client_id: string; pending: boolean; error?: string; default_ready: boolean }
interface DirectModel { slug: string; display_name: string }

function CodexSection({
  enabled,
  account,
  login,
  limits,
  allowCodexCredits,
  onToggleCodexCredits,
  busy,
  error,
  onRefresh,
  onToggleLogin,
}: {
  enabled: boolean | null
  account: Account['account']
  login: Login | null
  limits: Limits | null
  allowCodexCredits?: boolean
  onToggleCodexCredits?: (allow: boolean) => void
  busy: boolean
  error: string
  onRefresh: () => void
  onToggleLogin: () => void
}) {
  const { state } = useStore()
  const connected = account?.type === 'chatgpt'
  return (
    <div className="stack-sm">
      <h3 className="fold-name">Codex App Server</h3>
      <div className="spread">
        <div className="row-nowrap">
          <span className={`status-dot${connected ? ' on' : ''}`} aria-hidden />
          <span className="ink">{connected ? `已连接 ${account.email ?? 'ChatGPT'}` : '未连接'}</span>
          {connected && account.planType && <Tag tone="info">{account.planType}</Tag>}
        </div>
        <div className="row-nowrap">
          <Button variant="quiet" size="sm" icon={<RotateCw size={13} />} onClick={onRefresh}>
            刷新
          </Button>
          <Button
            size="sm"
            variant={connected ? 'default' : 'primary'}
            disabled={!enabled || busy}
            onClick={onToggleLogin}
          >
            {busy ? '连接中…' : connected ? '退出 ChatGPT' : login ? '重新获取验证码' : '登录 ChatGPT'}
          </Button>
        </div>
      </div>
      {!connected && <p className="small muted">使用 ChatGPT 订阅额度运行副手。通过官方 Codex 登录。</p>}
      {enabled === false && <p className="callout">服务端尚未启用订阅入口。按部署文档配置 Codex 后，此处即可登录。</p>}
      {limits?.rateLimits.primary && (
        <div className="stack-sm" style={{ gap: 6 }}>
          <div className="spread small">
            <span className="muted">当前额度窗口</span>
            <span>已用 {limits.rateLimits.primary.usedPercent}%</span>
          </div>
          <Progress value={limits.rateLimits.primary.usedPercent / 100} />
          <span className="tiny muted">
            预计 {formatTimestamp(new Date(limits.rateLimits.primary.resetsAt * 1000).toISOString(), state.settings.timezone ?? 'UTC')} 重置
          </span>
        </div>
      )}
      {limits?.rateLimits.secondary && (
        <div className="stack-sm" style={{ gap: 6 }}>
          <div className="spread small">
            <span className="muted">较长额度窗口</span>
            <span>已用 {limits.rateLimits.secondary.usedPercent}%</span>
          </div>
          <Progress value={limits.rateLimits.secondary.usedPercent / 100} />
        </div>
      )}
      {limits?.rateLimits.credits?.hasCredits && (
        <div className="spread small">
          <span className="muted">可用积分余额</span>
          <span>
            {limits.rateLimits.credits.unlimited
              ? '不限额'
              : Number.isFinite(Number(limits.rateLimits.credits.balance))
                ? Math.round(Number(limits.rateLimits.credits.balance)).toLocaleString()
                : String(limits.rateLimits.credits.balance ?? '0')}
            {limits.rateLimits.spendControlReached ? '（已达消费上限）' : ''}
          </span>
        </div>
      )}
      {onToggleCodexCredits && (
        <div className="hub-switch-row" style={{ marginTop: 4 }}>
          <Switch
            label="订阅窗口用满后允许后台使用 ChatGPT 积分"
            checked={Boolean(allowCodexCredits)}
            onChange={(v) => onToggleCodexCredits(v)}
          />
          <div>
            <strong className="small">额度用满后允许后台使用 ChatGPT 积分</strong>
            <div className="tiny muted">5 小时/7 天窗口满额且仍有积分余额时，允许后台任务继续使用积分。</div>
          </div>
        </div>
      )}
      {connected && !limits && <p className="small muted">暂时无法读取剩余额度。</p>}
      {login && (
        <div className="device-login" role="status">
          <p>
            打开{' '}
            {/^https:\/\/auth\.openai\.com\b/i.test(login.verificationUrl) ? (
              <a href={login.verificationUrl} target="_blank" rel="noopener noreferrer">
                官方验证页面 <ExternalLink size={12} />
              </a>
            ) : (
              <span>{login.verificationUrl}</span>
            )}
            ，输入验证码：
          </p>
          <div className="device-code-row">
            <strong className="device-code">{login.userCode}</strong>
            <Button size="sm" variant="quiet" icon={<Copy size={13} />} onClick={() => void navigator.clipboard?.writeText(login.userCode)}>
              复制
            </Button>
          </div>
          <p className="tiny muted">验证完成后这里会自动更新。若无法使用设备登录，请先在 ChatGPT 安全设置中启用。</p>
        </div>
      )}
      {error && (
        <p className="form-error" role="alert">
          <CircleAlert size={14} />
          {error}
        </p>
      )}
      <p className="tiny muted">订阅额度以你的账户为准，并按配置单价折算计入每日保护上限。</p>
    </div>
  )
}

export function ChatGPTConnection({
  allowCodexCredits,
  onToggleCodexCredits,
  codexModelsCount,
  siwcModelsCount,
  onAddModel,
}: {
  allowCodexCredits?: boolean
  onToggleCodexCredits?: (allow: boolean) => void
  codexModelsCount?: number
  siwcModelsCount?: number
  onAddModel?: (accountId: 'codex' | 'siwc') => void
} = {}) {
  const { refresh: refreshWorkspace } = useStore()
  const [openSheet, setOpenSheet] = useState<'codex' | 'direct' | null>(null)

  // Codex state
  const [codexEnabled, setCodexEnabled] = useState<boolean | null>(null)
  const [codexAccount, setCodexAccount] = useState<Account['account']>(null)
  const [codexLogin, setCodexLogin] = useState<Login | null>(null)
  const [codexLimits, setCodexLimits] = useState<Limits | null>(null)
  const [codexBusy, setCodexBusy] = useState(false)
  const [codexError, setCodexError] = useState('')

  // Direct OAuth state
  const [directEnabled, setDirectEnabled] = useState(false)
  const [directStatus, setDirectStatus] = useState<DirectStatus | null>(null)
  const [directModels, setDirectModels] = useState<DirectModel[]>([])
  const [authorization, setAuthorization] = useState('')
  const [pasted, setPasted] = useState('')
  const [typedModel, setTypedModel] = useState('')
  const [directBusy, setDirectBusy] = useState(false)
  const [directError, setDirectError] = useState('')
  const [directNotice, setDirectNotice] = useState('')

  const refreshCodex = useCallback(async () => {
    try {
      const config = await api<{ chatgptEnabled: boolean }>('/v1/models')
      setCodexEnabled(config.chatgptEnabled)
      if (!config.chatgptEnabled) return
      const result = await api<Account>('/v1/chatgpt/account')
      setCodexAccount(result.account)
      if (result.account?.type === 'chatgpt') {
        setCodexLogin(null)
        try {
          setCodexLimits(await api<Limits>('/v1/chatgpt/limits'))
        } catch {
          setCodexLimits(null)
        }
      }
    } catch (e) {
      setCodexError(e instanceof Error ? e.message : '连接失败')
    }
  }, [])

  const refreshDirect = useCallback(async () => {
    try {
      const config = await api<{ chatgptDirectEnabled: boolean }>('/v1/models')
      setDirectEnabled(config.chatgptDirectEnabled)
      if (!config.chatgptDirectEnabled) return
      const next = await api<DirectStatus>('/v1/chatgpt/direct/account')
      setDirectStatus(next)
      const selected = next.accounts.find((a) => a.client_id === next.active_client_id)
      if (selected?.plan_enabled && !selected.paused) {
        try {
          setDirectModels((await api<{ models: DirectModel[] }>('/v1/chatgpt/direct/models')).models)
        } catch {
          setDirectModels([])
        }
      } else {
        setDirectModels([])
      }
      if (!next.pending) {
        setAuthorization('')
        setPasted('')
      }
    } catch (e) {
      setDirectError(e instanceof Error ? e.message : '连接失败')
    }
  }, [])

  useEffect(() => {
    // Hydrate account state asynchronously after awaiting the external service.
    // eslint-disable-next-line react-hooks/set-state-in-effect
    void refreshCodex()
    void refreshDirect()
  }, [refreshCodex, refreshDirect])

  useEffect(() => {
    if (!codexLogin) return
    const timer = window.setInterval(() => void refreshCodex(), 4000)
    return () => window.clearInterval(timer)
  }, [codexLogin, refreshCodex])

  useEffect(() => {
    if (!directStatus?.pending) return
    const timer = window.setInterval(() => {
      void refreshDirect()
      void refreshWorkspace()
    }, 3000)
    return () => window.clearInterval(timer)
  }, [directStatus?.pending, refreshDirect, refreshWorkspace])

  async function directAction(work: () => Promise<void>) {
    setDirectBusy(true)
    setDirectError('')
    setDirectNotice('')
    try {
      await work()
      await refreshDirect()
      await refreshWorkspace()
    } catch (e) {
      setDirectError(e instanceof Error ? e.message : '操作未完成')
    } finally {
      setDirectBusy(false)
    }
  }

  function startDirectLogin(client = '', consent = false) {
    const popup = window.open('about:blank', '_blank')
    if (popup) popup.opener = null
    void directAction(async () => {
      try {
        const result = await api<{ authorization_url: string }>('/v1/chatgpt/direct/login', { client_id: client, consent })
        const url = new URL(result.authorization_url)
        if (url.origin !== 'https://auth.openai.com') throw new Error('授权地址无效')
        setAuthorization(result.authorization_url)
        if (popup) popup.location.href = result.authorization_url
      } catch (e) {
        popup?.close()
        throw e
      }
    })
  }

  const toggleCodexLogin = async () => {
    const connected = codexAccount?.type === 'chatgpt'
    setCodexBusy(true)
    setCodexError('')
    try {
      if (connected) {
        await api('/v1/chatgpt/logout', {})
        setCodexAccount(null)
        setCodexLimits(null)
      } else {
        setCodexLogin(await api<Login>('/v1/chatgpt/login', {}))
      }
    } catch (e) {
      setCodexError(e instanceof Error ? e.message : '连接失败')
    } finally {
      setCodexBusy(false)
    }
  }

  const activeDirect = directStatus?.accounts.find((a) => a.client_id === directStatus.active_client_id)
  const codexConnected = codexAccount?.type === 'chatgpt'
  const directConnected = Boolean(activeDirect?.connected)
  const usedPct = codexLimits?.rateLimits.primary?.usedPercent

  const codexSummary = codexConnected
    ? [
        codexAccount?.email || 'ChatGPT 账户',
        usedPct !== undefined ? `额度已用 ${usedPct}%` : null,
        codexModelsCount !== undefined && codexModelsCount > 0 ? `已挂 ${codexModelsCount} 个模型` : null,
      ]
        .filter(Boolean)
        .join(' · ')
    : codexEnabled === false
      ? '服务端尚未启用 Codex 订阅入口'
      : '通过官方 Codex 登录使用 ChatGPT 订阅额度，名下可自由添加多个模型'

  const codexTone = codexConnected ? 'success' : codexError ? 'danger' : 'neutral'

  const directSummary = directConnected
    ? [
        activeDirect?.email || activeDirect?.client_id || 'ChatGPT 账户',
        directStatus?.default_ready ? '默认套餐入口' : null,
        !activeDirect?.plan_enabled ? '待开启套餐授权' : null,
        activeDirect?.paused ? '请求已暂停' : null,
        siwcModelsCount !== undefined && siwcModelsCount > 0 ? `已挂 ${siwcModelsCount} 个模型` : null,
      ]
        .filter(Boolean)
        .join(' · ')
    : '通过 OpenAI 官方 OAuth 授权连接 ChatGPT 套餐，名下可独立添加模型'

  const directTone = directConnected
    ? !activeDirect?.plan_enabled || activeDirect?.paused
      ? 'warning'
      : 'success'
    : directError || directStatus?.error
      ? 'danger'
      : 'neutral'

  const directFailed = directError || directStatus?.error

  return (
    <>
      {/* Card 1: ChatGPT Subscription via Codex */}
      <article className="in-channel-card mhub-dapp-card">
        <div className="in-channel-top">
          <span className="in-icon-badge" aria-hidden="true">
            <Sparkles size={16} />
          </span>
          <div className="grow" style={{ minWidth: 0 }}>
            <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
              <h3 className="in-channel-name">ChatGPT 订阅（Codex）</h3>
              <Tag tone={codexTone}>{codexConnected ? '已连接' : '未连接'}</Tag>
              {codexConnected && codexAccount?.planType && <Tag tone="info">{codexAccount.planType}</Tag>}
            </div>
            <p className="tiny muted in-channel-meta">{codexSummary}</p>
          </div>
        </div>

        <div className="in-channel-actions">
          <Button
            type="button"
            size="sm"
            aria-label={`ChatGPT 订阅（Codex 登录） · ${codexSummary}`}
            aria-haspopup="dialog"
            onClick={() => setOpenSheet('codex')}
          >
            <Settings2 size={12} /> 管理登录与额度
          </Button>
          {onAddModel && Boolean(codexEnabled) && (
            <Button type="button" size="sm" variant="quiet" onClick={() => onAddModel('codex')}>
              <Plus size={12} /> 添加模型
            </Button>
          )}
        </div>
      </article>

      {/* Card 2: ChatGPT Official OAuth Plan (SIWC) */}
      {directEnabled && (
        <article className="in-channel-card mhub-dapp-card">
          <div className="in-channel-top">
            <span className="in-icon-badge" aria-hidden="true">
              <Sparkles size={16} />
            </span>
            <div className="grow" style={{ minWidth: 0 }}>
              <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                <h3 className="in-channel-name">ChatGPT 套餐授权</h3>
                <Tag tone={directTone}>
                  {directConnected ? (activeDirect?.paused ? '已暂停' : activeDirect?.plan_enabled ? '已连接' : '待开启授权') : '未连接'}
                </Tag>
              </div>
              <p className="tiny muted in-channel-meta">{directSummary}</p>
            </div>
          </div>

          <div className="in-channel-actions">
            <Button
              type="button"
              size="sm"
              aria-label={`ChatGPT 订阅（官方授权） · ${directSummary}`}
              aria-haspopup="dialog"
              onClick={() => setOpenSheet('direct')}
            >
              <Settings2 size={12} /> 管理官方授权
            </Button>
            {onAddModel && (
              <Button type="button" size="sm" variant="quiet" onClick={() => onAddModel('siwc')}>
                <Plus size={12} /> 添加模型
              </Button>
            )}
          </div>
        </article>
      )}

      {openSheet === 'codex' && (
        <SideSheet title="ChatGPT 订阅（Codex）" onClose={() => setOpenSheet(null)}>
          <div className="stack">
            <CodexSection
              enabled={codexEnabled}
              account={codexAccount}
              login={codexLogin}
              limits={codexLimits}
              allowCodexCredits={allowCodexCredits}
              onToggleCodexCredits={onToggleCodexCredits}
              busy={codexBusy}
              error={codexError}
              onRefresh={() => void refreshCodex()}
              onToggleLogin={() => void toggleCodexLogin()}
            />
          </div>
        </SideSheet>
      )}

      {openSheet === 'direct' && directEnabled && (
        <SideSheet title="ChatGPT 套餐授权" onClose={() => setOpenSheet(null)}>
          <div className="stack">
            <div className="stack-sm">
                <h3 className="fold-name">ChatGPT 订阅</h3>
                <div className="spread">
                  <div className="row-nowrap">
                    <span className={`status-dot${activeDirect?.connected ? ' on' : ''}`} aria-hidden />
                    <span className="ink">
                      {activeDirect?.connected ? `已连接 ${activeDirect.email ?? activeDirect.client_id}` : '未连接'}
                    </span>
                    {directStatus?.default_ready && <Tag tone="info">默认套餐入口</Tag>}
                  </div>
                  <Button size="sm" variant="quiet" icon={<RotateCw size={13} />} onClick={() => void refreshDirect()}>
                    刷新连接
                  </Button>
                </div>
                <p className="small muted">
                  通过 OpenAI 官方授权直接运行副手和资料整理，消耗你的 ChatGPT 套餐及账户允许的额度。
                </p>
                <a href="https://chatgpt.com/settings/usage" target="_blank" rel="noreferrer">
                  管理 ChatGPT 用量与应用权限 <ExternalLink size={12} />
                </a>
                {directStatus && directStatus.accounts.length > 0 && (
                  <Select
                    label="连接的 ChatGPT 账户"
                    value={directStatus.active_client_id}
                    options={directStatus.accounts.map((a) => ({
                      value: a.client_id,
                      label: `${a.email ?? 'ChatGPT'} · ${a.client_id}`,
                      hint: a.connected ? '已连接' : '已退出',
                    }))}
                    onChange={(client) =>
                      void directAction(async () => {
                        await api('/v1/chatgpt/direct/select', { client_id: client })
                      })
                    }
                    disabled={directBusy}
                  />
                )}
                {directModels.length > 0 && activeDirect && (
                  <Select
                    label="ChatGPT 可用模型"
                    value={activeDirect.model || directModels[0].slug}
                    options={[
                      ...(activeDirect.model && !directModels.some((m) => m.slug === activeDirect.model)
                        ? [{ value: activeDirect.model, label: activeDirect.model, hint: '手动填写' }]
                        : []),
                      ...directModels.map((m) => ({ value: m.slug, label: m.display_name || m.slug })),
                    ]}
                    onChange={(model) =>
                      void directAction(async () => {
                        await api('/v1/chatgpt/direct/select', { client_id: activeDirect.client_id, model })
                      })
                    }
                    disabled={directBusy}
                  />
                )}
                {activeDirect?.connected && activeDirect.plan_enabled && (
                  <div className="stack-sm" style={{ gap: 6 }}>
                    <label className="field">
                      <span className="field-label">手动填写模型名</span>
                      <div className="row-nowrap">
                        <input
                          className="input"
                          aria-label="手动填写模型名"
                          placeholder="例如 gpt-6.1-sol"
                          value={typedModel}
                          onChange={(e) => setTypedModel(e.target.value)}
                          autoComplete="off"
                          spellCheck={false}
                          maxLength={64}
                          style={{ flex: 1, minWidth: 0 }}
                        />
                        <Button
                          disabled={directBusy || !/^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/.test(typedModel.trim())}
                          onClick={() =>
                            void directAction(async () => {
                              await api('/v1/chatgpt/direct/select', {
                                client_id: activeDirect.client_id,
                                model: typedModel.trim(),
                                manual: true,
                              })
                              setTypedModel('')
                            })
                          }
                        >
                          用这个模型
                        </Button>
                      </div>
                    </label>
                    <p className="tiny muted">
                      {activeDirect.model_manual ? `现在用的是手动填写的 ${activeDirect.model}。` : ''}
                      上面的列表里没有、但你的账户能用的模型，可以直接填名字。
                    </p>
                  </div>
                )}
                {activeDirect?.connected && !activeDirect.plan_enabled && (
                  <p className="callout">账户已连接，尚未允许 PCAS 使用套餐。请开启套餐授权，或选择 API Key 通道。</p>
                )}
                {activeDirect?.paused && (
                  <p className="callout">此账户的套餐请求已暂停。请先在 ChatGPT 用量设置中检查限制，再恢复请求。</p>
                )}
                {activeDirect?.connected && !activeDirect.verified && (
                  <p className="small muted">完整授权流程尚未验收，暂未设为默认。你可以在副手中选择「ChatGPT · 套餐授权」。</p>
                )}
                <div className="row-nowrap" style={{ flexWrap: 'wrap' }}>
                  <Button
                    variant="primary"
                    disabled={!directEnabled || directBusy || directStatus?.pending}
                    onClick={() => startDirectLogin(activeDirect?.client_id)}
                  >
                    Continue with ChatGPT
                  </Button>
                  {!!directStatus?.accounts.length && (
                    <Button
                      disabled={!directEnabled || directBusy || directStatus?.pending}
                      onClick={() => startDirectLogin()}
                    >
                      添加账户或工作区
                    </Button>
                  )}
                  {activeDirect?.connected && !activeDirect.plan_enabled && (
                    <Button
                      disabled={directBusy || directStatus?.pending}
                      onClick={() => startDirectLogin(activeDirect.client_id, true)}
                    >
                      开启套餐授权
                    </Button>
                  )}
                  {activeDirect?.paused && (
                    <Button
                      disabled={directBusy}
                      onClick={() =>
                        void directAction(async () => {
                          await api('/v1/chatgpt/direct/select', { client_id: activeDirect.client_id, resume: true })
                        })
                      }
                    >
                      恢复套餐请求
                    </Button>
                  )}
                  {activeDirect?.connected && (
                    <Button
                      disabled={directBusy}
                      onClick={() =>
                        void directAction(async () => {
                          const result = await api<{ remote_revocation_confirmed: boolean }>('/v1/chatgpt/direct/logout', {
                            client_id: activeDirect.client_id,
                          })
                          if (!result.remote_revocation_confirmed) {
                            setDirectNotice('已清除本地凭据，远端撤销未确认。请到 ChatGPT 设置中断开 PCAS。')
                          }
                        })
                      }
                    >
                      退出并撤销授权
                    </Button>
                  )}
                </div>
                {directStatus?.pending && (
                  <div className="stack-sm" role="status">
                    <p>
                      请在弹出的页面完成授权。
                      {authorization && (
                        <a href={authorization} target="_blank" rel="noreferrer">
                          重新打开授权页面
                        </a>
                      )}
                    </p>
                    <p className="small muted">
                      授权后浏览器会跳到一个以 http://127.0.0.1 开头、显示「无法访问」的页面，把地址栏完整地址粘贴到下面。
                    </p>
                    <div className="row-nowrap">
                      <input
                        className="input"
                        aria-label="授权后的浏览器地址"
                        placeholder="http://127.0.0.1:1455/auth/callback?code=…"
                        value={pasted}
                        onChange={(e) => setPasted(e.target.value)}
                        autoComplete="off"
                        spellCheck={false}
                        style={{ flex: 1, minWidth: 0 }}
                      />
                      <Button
                        variant="primary"
                        disabled={directBusy || !pasted.trim()}
                        onClick={() =>
                          void directAction(async () => {
                            await api('/v1/chatgpt/direct/callback', { url: pasted.trim() })
                            setPasted('')
                          })
                        }
                      >
                        完成登录
                      </Button>
                    </div>
                  </div>
                )}
                {directFailed && (
                  <p className="form-error" role="alert">
                    <CircleAlert size={14} />
                    {directFailed}
                  </p>
                )}
                {directNotice && (
                  <p className="callout" role="status">
                    {directNotice}
                  </p>
                )}
            </div>
          </div>
        </SideSheet>
      )}
    </>
  )
}
