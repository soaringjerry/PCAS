import { useEffect, useState } from 'react'
import { CheckCircle2, FlaskConical, Sparkles, XCircle } from 'lucide-react'
import type { DecisionStatus, DecisionTestResult } from '../../domain/inputs'
import { api } from '../../store/api'
import { useToast } from '../../store/toast'
import { Button, Switch, Tag } from '../ui'
import { DAppChannelCard } from './DAppChannelCard'

const presets = [
  'typesafe/jev-1.14',
  'typesafe/jev-1.13',
  'perplexity/pplx-decider-v1.3:free',
  'perplexity/pplx-decider-v1.2',
  'google/gemini-decision-1',
  'openai/gpt-6-luna-decisions',
  'liquid/d1-ultra',
  'liquid/d1.3-ultra',
  'liquid/d1.2',
  'microsoft/microsoft-decision-1.1',
]

const choices = { drop: '舍弃', keep: '保留', open: '展开原文' } as const
const endpoint = '/v1/models/decision'

export function DecisionProviderCard({
  refreshSignal,
  onChanged,
  open,
  onOpenChange,
}: {
  refreshSignal: number
  onChanged: () => void
  open?: boolean
  onOpenChange?: (open: boolean) => void
}) {
  const toast = useToast()
  const [status, setStatus] = useState<DecisionStatus>()
  const [draft, setDraft] = useState<Partial<DecisionStatus>>({})
  const [key, setKey] = useState('')
  const [inherit, setInherit] = useState(false)
  const [busy, setBusy] = useState<'save' | 'test'>()
  const [result, setResult] = useState<DecisionTestResult>()
  const [error, setError] = useState('')

  useEffect(() => {
    const controller = new AbortController()
    api<DecisionStatus>(endpoint, undefined, 'GET', { signal: controller.signal })
      .then((next) => {
        if (!controller.signal.aborted && next?.model) {
          setStatus(next)
          setResult(undefined)
          setError('')
        }
      })
      .catch((e: Error) => { if (!controller.signal.aborted) setError(e.message) })
    return () => controller.abort()
  }, [refreshSignal])

  if (!status) return error ? <p className="small muted" role="alert">{error}</p> : null

  const form = { ...status, ...draft }
  const disabled = !status.editable || !!busy
  const free = form.model.trim().endsWith(':free')
  const hasOverride = status.key_configured && !status.using_shared_key && form.base_url === status.base_url
  const keepKey = hasOverride && !inherit && !key.trim()
  const useShared = !keepKey && !key.trim() && status.openrouter_key_available
  const automatic = status.automatic && draft.enabled === undefined
  const enabled = automatic ? !!(keepKey || key.trim() || useShared) : form.enabled
  const dirty = !!key || inherit || Object.keys(draft).length > 0

  function change(patch: Partial<DecisionStatus>) {
    setDraft((previous) => ({ ...previous, ...patch }))
    setResult(undefined)
    setError('')
  }

  async function save(e: React.FormEvent) {
    e.preventDefault()
    setBusy('save')
    setError('')
    try {
      const saved = await api<DecisionStatus>(endpoint, {
        enabled: automatic ? null : enabled,
        model: form.model.trim(),
        base_url: form.base_url.trim(),
        input_usd_per_million: free ? 0 : form.input_usd_per_million,
        api_key: key.trim(),
        keep_key: keepKey,
      }, 'PUT')
      setStatus(saved)
      setKey('')
      setInherit(false)
      setDraft({})
      setResult(undefined)
      toast.show('决策模型已保存')
      onChanged()
    } catch (e) {
      setError(e instanceof Error ? e.message : '保存决策模型失败')
    } finally {
      setBusy(undefined)
    }
  }

  async function test() {
    setBusy('test')
    setError('')
    setResult(undefined)
    try {
      setResult(await api<DecisionTestResult>(endpoint + '/test', {}))
    } catch (e) {
      setError(e instanceof Error ? e.message : '决策验证失败')
    } finally {
      setBusy(undefined)
    }
  }

  const summary = status.available ? `${status.model}` : !status.automatic && !status.enabled ? '已停用' : '配置 OpenRouter 密钥后默认启用'
  return (
    <DAppChannelCard
      icon={<Sparkles size={16} />}
      title="证据快筛（JEV）"
      statusLabel={status.available ? '已启用' : '未启用'}
      statusTone={status.available ? 'success' : 'neutral'}
      summary={summary}
      actionLabel="快筛设置"
      triggerAriaLabel={`证据筛选（JEV 决策模型） · ${summary}`}
      sheetTitle="证据筛选（JEV 决策模型）"
      open={open}
      onOpenChange={onOpenChange}
    >
      <form className="stack-sm conn-form" onSubmit={(e) => void save(e)}>
        <div className="spread small">
          <strong>启用 OpenRouter System One 决策模型</strong>
          <Switch label="启用决策模型" checked={enabled} disabled={disabled} onChange={(enabled) => change({ enabled })} />
        </div>
        <p className="tiny muted">秘书将本轮问题和候选摘要发给决策模型，最多保留 6 条摘要、展开 2 条原文。关闭后沿用原有阅读模型。</p>
        <div className="in-chip-row" role="group" aria-label="OpenRouter 决策模型预设">
          {presets.map((model) => (
            <button key={model} type="button" className={`in-chip${form.model === model ? ' active' : ''}`}
              aria-pressed={form.model === model} disabled={disabled}
              onClick={() => change({ model, input_usd_per_million: model.endsWith(':free') ? 0 : 0.042 })}>
              {model}{model === presets[0] ? ' · 默认榜首' : model.endsWith(':free') ? ' · 免费' : ''}
            </button>
          ))}
        </div>
        <div className="hub-form-grid">
          <label className="stack-sm small">
            决策模型名
            <input className="input" required disabled={disabled} value={form.model}
              onChange={(e) => change({ model: e.target.value, input_usd_per_million: form.input_usd_per_million || 0.042 })} />
          </label>
          <label className="stack-sm small">
            输入估算价（美元 / 百万 token）
            <input className="input" type="number" min="0" step="any" disabled={disabled || free}
              value={free ? 0 : form.input_usd_per_million} onChange={(e) => change({ input_usd_per_million: Number(e.target.value) })} />
          </label>
        </div>
        <label className="stack-sm small">
          决策接口地址（Base URL）
          <input className="input" type="url" required disabled={disabled} value={form.base_url}
            onChange={(e) => change({ base_url: e.target.value })} />
        </label>
        <label className="stack-sm small">
          <span className="in-chip-row">
            决策 API Key
            {useShared && <Tag tone="success">继承 OpenRouter 共享密钥</Tag>}
            {keepKey && <Tag>沿用独立密钥</Tag>}
          </span>
          <input className="input" type="password" autoComplete="new-password" disabled={disabled} value={key}
            placeholder={keepKey ? '留空保留当前密钥' : '留空使用 OpenRouter 共享密钥'}
            onChange={(e) => { setKey(e.target.value); setResult(undefined) }} />
        </label>
        {hasOverride && status.openrouter_key_available && !key && (
          <label className="row small">
            <input type="checkbox" checked={inherit} disabled={disabled} onChange={(e) => { setInherit(e.target.checked); setResult(undefined) }} />
            移除独立密钥，改用共享密钥
          </label>
        )}
        {useShared && form.base_url !== 'https://openrouter.ai/api/v1' && (
          <p className="tiny muted">自定义接口将收到 OpenRouter 共享密钥，请确认地址可信。</p>
        )}
        <div className="in-chip-row">
          <Button type="submit" size="sm" variant="primary" disabled={disabled || !dirty}>{busy === 'save' ? '保存中…' : '保存决策模型'}</Button>
          <Button size="sm" disabled={!!busy || dirty || !status.available} onClick={() => void test()}>
            <FlaskConical size={13} />{busy === 'test' ? '验证中…' : '测速与决策验证'}
          </Button>
          {dirty && <span className="tiny muted">保存后可验证</span>}
        </div>
        {error && <p role="alert" className="provider-test-result err">{error}</p>}
        {result && (
          <div className={`provider-test-result ${result.ok ? 'ok' : 'err'}`} role={result.ok ? 'status' : 'alert'}>
            {result.ok ? <CheckCircle2 size={13} aria-hidden /> : <XCircle size={13} aria-hidden />}
            <span>
              {result.latency_ms} ms · {result.model} · {result.ok ? `示例决策为${choices[result.choice]}` : result.error}
              {result.ok && <br />}
              {result.ok && (Object.keys(choices) as Array<keyof typeof choices>).map((k) =>
                `${choices[k]} ${(result.probabilities[k] * 100).toFixed(1)}%`).join(' · ')}
            </span>
          </div>
        )}
      </form>
    </DAppChannelCard>
  )
}
