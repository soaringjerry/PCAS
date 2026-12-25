import { useMemo, useState } from 'react'
import { Check, CheckCircle2, KeyRound, Plus, Server, Sparkles } from 'lucide-react'
import type {
  AccountModelsResult,
  AccountsStatus,
  AccountView,
  DiscoveredModel,
  PoolStatus,
} from '../../domain/inputs'
import { api } from '../../store/api'
import { useToast } from '../../store/toast'
import { SideSheet } from '../Overlay'
import { Button, Spinner, Tag } from '../ui'
import { ACCOUNT_PRESETS, MODALITY_LABELS, type AccountPreset } from './accountPresets'
import { buildUniqueId, looksLocalHost, slugifyId } from './providerIds'

export function ProviderAccountSheet({
  editing,
  existingAccountIds,
  existingModelIds,
  onSaved,
  onModelsAdded,
  onClose,
}: {
  editing: AccountView | null
  existingAccountIds: string[]
  existingModelIds: string[]
  onSaved: (accounts: AccountsStatus) => void
  onModelsAdded: (pool: PoolStatus) => void
  onClose: () => void
}) {
  const toast = useToast()
  const isEdit = Boolean(editing)
  const [presetKey, setPresetKey] = useState<string>(isEdit ? 'custom' : ACCOUNT_PRESETS[0].key)
  const initialPreset = ACCOUNT_PRESETS[0]
  const [name, setName] = useState(editing?.name ?? initialPreset.name)
  const [kind, setKind] = useState<AccountPreset['kind']>(
    (editing?.kind === 'anthropic' || editing?.kind === 'gemini' || editing?.kind === 'local' || editing?.kind === 'openrouter'
      ? editing.kind
      : editing
        ? 'openai_compat'
        : initialPreset.kind) as AccountPreset['kind'],
  )
  const [defaultProtocol, setDefaultProtocol] = useState<'openai' | 'responses' | 'anthropic' | 'gemini'>(
    (editing?.default_protocol === 'responses' || editing?.default_protocol === 'anthropic' || editing?.default_protocol === 'gemini'
      ? editing.default_protocol
      : editing
        ? 'openai'
        : initialPreset.defaultProtocol) as 'openai' | 'responses' | 'anthropic' | 'gemini',
  )
  const [baseURL, setBaseURL] = useState(editing?.base_url ?? initialPreset.baseURL)
  const [apiKey, setApiKey] = useState('')
  const [local, setLocal] = useState(editing ? editing.local : initialPreset.local)
  const [trustTier, setTrustTier] = useState<'local' | 'trusted_cloud' | 'restricted'>(
    (editing?.default_trust_tier === 'local' || editing?.default_trust_tier === 'restricted'
      ? editing.default_trust_tier
      : editing
        ? 'trusted_cloud'
        : initialPreset.defaultTrustTier) as 'local' | 'trusted_cloud' | 'restricted',
  )
  const [enabled, setEnabled] = useState(editing ? editing.enabled : true)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  // Step 2: optional one-click quick model picking right after creating an account.
  const [savedAccount, setSavedAccount] = useState<{ id: string; name: string; preset?: AccountPreset } | null>(null)
  const [discovering, setDiscovering] = useState(false)
  const [discovered, setDiscovered] = useState<DiscoveredModel[]>([])
  const [selectedKeys, setSelectedKeys] = useState<Record<string, boolean>>({})
  const [addingModels, setAddingModels] = useState(false)

  const existingAccSet = useMemo(() => new Set(existingAccountIds.map((x) => x.toLowerCase())), [existingAccountIds])

  const resolvedId = useMemo(() => {
    if (isEdit && editing) return editing.id
    const base = slugifyId(presetKey !== 'custom' && presetKey !== 'relay-aggregator' ? presetKey : name) || 'provider'
    if (!existingAccSet.has(base) && base !== 'codex' && base !== 'siwc' && base !== 'openrouter') return base
    for (let i = 2; i < 100; i++) {
      const cand = `${base.slice(0, 56)}-${i}`
      if (!existingAccSet.has(cand)) return cand
    }
    return `${base.slice(0, 56)}-extra`
  }, [editing, existingAccSet, isEdit, name, presetKey])

  const applyPreset = (p: AccountPreset) => {
    setPresetKey(p.key)
    setName(p.name)
    setKind(p.kind)
    setDefaultProtocol(p.defaultProtocol)
    setBaseURL(p.baseURL)
    setLocal(p.local)
    setTrustTier(p.defaultTrustTier)
    setError('')
  }

  const handleURLChange = (next: string) => {
    setBaseURL(next)
    if (!isEdit && looksLocalHost(next)) {
      setLocal(true)
      setKind('local')
      setTrustTier('local')
    }
  }

  const saveAccount = async (e: React.FormEvent) => {
    e.preventDefault()
    setError('')
    const trimmedName = name.trim()
    const trimmedURL = baseURL.trim().replace(/\/+$/, '')
    const trimmedKey = apiKey.trim()
    if (!trimmedName || !trimmedURL) {
      setError('请填写供应商名称和接口地址')
      return
    }
    if (!local && !trimmedKey && !(isEdit && editing?.key_configured && trimmedURL === editing.base_url)) {
      setError('请填写 API Key（编辑已有供应商且未改地址时可留空保留原密钥）')
      return
    }
    setBusy(true)
    try {
      const updated = await api<AccountsStatus>('/v1/models/accounts', {
        id: resolvedId,
        name: trimmedName,
        kind,
        default_protocol: defaultProtocol,
        base_url: trimmedURL,
        api_key: trimmedKey,
        local,
        default_trust_tier: trustTier,
        enabled,
      })
      onSaved(updated)
      toast.show(isEdit ? `已更新供应商「${trimmedName}」` : `已接入供应商「${trimmedName}」`)
      if (isEdit) {
        onClose()
        return
      }
      // Step 2: seamlessly discover models so new users can pick 1–3 models right away.
      const matchedPreset = ACCOUNT_PRESETS.find((p) => p.key === presetKey)
      setSavedAccount({ id: resolvedId, name: trimmedName, preset: matchedPreset })
      setDiscovering(true)
      try {
        const res = await api<AccountModelsResult>(`/v1/models/accounts/${encodeURIComponent(resolvedId)}/models?limit=24`)
        const liveList = Array.isArray(res?.models) ? res.models : []
        const fallbackList: DiscoveredModel[] = (matchedPreset?.suggestedModels ?? []).map((m) => ({
          id: m.id,
          name: m.name,
          modality: m.modality,
          protocol: m.protocol,
          tier: m.tier,
          vision: m.vision,
          free: m.free,
          input_usd_per_million: m.inputPrice,
          output_usd_per_million: m.outputPrice,
          audio_usd_per_minute: m.audioPrice,
          dimensions: m.dimensions,
          recommended: true,
        }))
        const list = liveList.length > 0 ? liveList : fallbackList
        setDiscovered(list)
        const preChecked: Record<string, boolean> = {}
        list.slice(0, 2).forEach((m) => {
          preChecked[`${m.modality}:${m.id}`] = true
        })
        setSelectedKeys(preChecked)
      } catch {
        const fallbackList: DiscoveredModel[] = (matchedPreset?.suggestedModels ?? []).map((m) => ({
          id: m.id,
          name: m.name,
          modality: m.modality,
          protocol: m.protocol,
          tier: m.tier,
          vision: m.vision,
          free: m.free,
          input_usd_per_million: m.inputPrice,
          output_usd_per_million: m.outputPrice,
          audio_usd_per_minute: m.audioPrice,
          dimensions: m.dimensions,
          recommended: true,
        }))
        setDiscovered(fallbackList)
      } finally {
        setDiscovering(false)
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存供应商失败')
    } finally {
      setBusy(false)
    }
  }

  const addPickedModels = async () => {
    if (!savedAccount) return
    const chosen = discovered.filter((m) => selectedKeys[`${m.modality}:${m.id}`])
    if (chosen.length === 0) {
      onClose()
      return
    }
    setAddingModels(true)
    setError('')
    const usedIds = new Set(existingModelIds.map((x) => x.toLowerCase()))
    let lastPool: PoolStatus | null = null
    try {
      for (const m of chosen) {
        const id = buildUniqueId(savedAccount.id, m.id, m.name, usedIds)
        usedIds.add(id.toLowerCase())
        const isFree = Boolean(m.free) || local
        const mod = (m.modality || 'chat') as 'chat' | 'embedding' | 'transcription' | 'decision'
        const inPrice = isFree ? 0 : m.input_usd_per_million || (mod === 'embedding' ? 0.02 : mod === 'decision' ? 0.042 : 0.25)
        const outPrice = isFree || mod !== 'chat' ? 0 : m.output_usd_per_million || 1
        const audioPrice = isFree ? 0 : m.audio_usd_per_minute || (mod === 'transcription' ? 0.003 : 0)
        lastPool = await api<PoolStatus>('/v1/models/pool', {
          id,
          account_id: savedAccount.id,
          modality: mod,
          name: `${savedAccount.name} · ${m.name}`.slice(0, 72),
          protocol: m.protocol || '',
          model: m.id,
          tier: m.tier || (local ? 'local' : 'balanced'),
          local,
          vision: Boolean(m.vision),
          search: Boolean(m.search),
          input_usd_per_million: inPrice,
          output_usd_per_million: outPrice,
          audio_usd_per_minute: audioPrice,
          dimensions: m.dimensions || 0,
          cost_mode: isFree ? 'free' : 'paid',
          enabled: true,
        })
      }
      if (lastPool) onModelsAdded(lastPool)
      toast.show(`已从「${savedAccount.name}」添加 ${chosen.length} 个模型到模型库`)
      onClose()
    } catch (err) {
      setError(err instanceof Error ? err.message : '添加模型失败')
    } finally {
      setAddingModels(false)
    }
  }

  return (
    <SideSheet
      title={savedAccount ? `从「${savedAccount.name}」顺手选模型` : isEdit ? `编辑供应商 · ${editing?.name}` : '添加供应商 / 聚合中转'}
      onClose={onClose}
    >
      {savedAccount ? (
        <div className="stack">
          <div className="provider-test-result ok" role="status">
            <CheckCircle2 size={14} aria-hidden />
            <span>供应商「{savedAccount.name}」已保存！下面可直接勾选几个常用模型加入模型库，也可以稍后在第二级随时添加。</span>
          </div>

          {discovering ? (
            <div className="row small muted" style={{ gap: 8 }}>
              <Spinner /> 正在拉取该供应商可用模型…
            </div>
          ) : discovered.length === 0 ? (
            <p className="small muted">暂未拉取到远端列表，你可以先关闭弹窗，在第二级点「+ 添加模型」手动输入模型名。</p>
          ) : (
            <div className="stack-sm" style={{ maxHeight: 340, overflowY: 'auto' }}>
              {discovered.map((m) => {
                const key = `${m.modality}:${m.id}`
                const checked = Boolean(selectedKeys[key])
                return (
                  <label key={key} className={`provider-preset-card${checked ? ' active' : ''}`} style={{ cursor: 'pointer' }}>
                    <div className="row" style={{ gap: 8, alignItems: 'center' }}>
                      <input
                        type="checkbox"
                        checked={checked}
                        onChange={(e) => setSelectedKeys((prev) => ({ ...prev, [key]: e.target.checked }))}
                      />
                      <div className="grow" style={{ minWidth: 0 }}>
                        <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                          <strong className="small">{m.name}</strong>
                          <Tag tone="info">{MODALITY_LABELS[m.modality] ?? m.modality}</Tag>
                          {m.dimensions ? <Tag tone="neutral">{m.dimensions}d</Tag> : null}
                          {m.free ? <Tag tone="success">免费</Tag> : null}
                        </div>
                        <code className="tiny muted">{m.id}</code>
                      </div>
                    </div>
                  </label>
                )
              })}
            </div>
          )}

          {error && <p className="form-error" role="alert">{error}</p>}

          <div className="row" style={{ gap: 8, justifyContent: 'flex-end' }}>
            <Button type="button" variant="quiet" onClick={onClose}>
              稍后再加
            </Button>
            {discovered.length > 0 && (
              <Button type="button" variant="primary" disabled={addingModels} onClick={() => void addPickedModels()}>
                <Plus size={13} /> {addingModels ? '加入中…' : '加入选中的模型'}
              </Button>
            )}
          </div>
        </div>
      ) : (
        <form className="stack" onSubmit={(e) => void saveAccount(e)}>
          {!isEdit && (
            <div className="stack-sm">
              <div className="small">
                <strong>选择常用供应商预设</strong>
              </div>
              <div className="provider-preset-grid" role="group" aria-label="供应商预设列表">
                {ACCOUNT_PRESETS.map((p) => {
                  const active = presetKey === p.key
                  return (
                    <button
                      key={p.key}
                      type="button"
                      className={`provider-preset-card${active ? ' active' : ''}`}
                      aria-pressed={active}
                      onClick={() => applyPreset(p)}
                    >
                      <div className="spread" style={{ gap: 6 }}>
                        <strong className="small">{p.name}</strong>
                        {active && <Check size={13} className="provider-preset-check" aria-hidden />}
                      </div>
                      <span className="tiny muted">{p.desc}</span>
                    </button>
                  )
                })}
              </div>
            </div>
          )}

          <div className="stack-sm conn-form">
            <label className="stack-sm small">
              供应商名称
              <input
                className="input"
                aria-label="供应商名称"
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="例如：我的 NewAPI 中转站 / Google Gemini / 本地 Ollama"
                required
              />
            </label>

            <div className="hub-form-grid">
              <label className="stack-sm small">
                供应商类型
                <select
                  className="input"
                  aria-label="供应商类型"
                  value={kind}
                  onChange={(e) => {
                    const next = e.target.value as AccountPreset['kind']
                    setKind(next)
                    if (next === 'local') {
                      setLocal(true)
                      setTrustTier('local')
                      setDefaultProtocol('openai')
                    } else {
                      setLocal(false)
                      if (trustTier === 'local') setTrustTier('trusted_cloud')
                      if (next === 'anthropic') setDefaultProtocol('anthropic')
                      else if (next === 'gemini') setDefaultProtocol('gemini')
                      else setDefaultProtocol('openai')
                    }
                  }}
                >
                  <option value="openai_compat">OpenAI 兼容 / 聚合中转站</option>
                  <option value="gemini">Google Gemini（对话 + 3072 向量）</option>
                  <option value="anthropic">Anthropic 原生</option>
                  <option value="local">本地服务（Ollama / vLLM / Whisper）</option>
                </select>
              </label>

              <label className="stack-sm small">
                默认接口协议
                <select
                  className="input"
                  aria-label="供应商默认协议"
                  value={defaultProtocol}
                  onChange={(e) => setDefaultProtocol(e.target.value as typeof defaultProtocol)}
                >
                  <option value="openai">OpenAI Chat 兼容</option>
                  <option value="responses">OpenAI Responses</option>
                  <option value="anthropic">Anthropic Messages</option>
                  <option value="gemini">Google Gemini 原生</option>
                </select>
              </label>
            </div>

            <label className="stack-sm small">
              接口地址（Base URL）
              <input
                className="input"
                aria-label="供应商接口地址"
                type="url"
                value={baseURL}
                onChange={(e) => handleURLChange(e.target.value)}
                placeholder="https://api.example.com/v1"
                required
              />
            </label>

            <label className="stack-sm small">
              <span className="row" style={{ gap: 6 }}>
                <KeyRound size={13} aria-hidden />
                <span>API Key{local ? '（本地服务可留空）' : ''}</span>
                {isEdit && editing?.key_configured && <Tag tone="success">已保存</Tag>}
              </span>
              <input
                className="input"
                aria-label="供应商 API Key"
                type="password"
                autoComplete="new-password"
                value={apiKey}
                onChange={(e) => setApiKey(e.target.value)}
                placeholder={isEdit && editing?.key_configured ? '留空保留原密钥，填新值可一键轮换名下所有模型' : local ? '可选' : 'sk-...'}
              />
            </label>

            <label className="stack-sm small">
              默认隐私信任等级（名下新增模型自动继承）
              <select
                className="input"
                aria-label="供应商默认隐私信任等级"
                value={trustTier}
                onChange={(e) => setTrustTier(e.target.value as typeof trustTier)}
              >
                <option value="local">本地 / 私有（最高信任，可用保险箱抽屉）</option>
                <option value="trusted_cloud">云端主力（常规主力，可读公开/工作/私人抽屉）</option>
                <option value="restricted">受限外部（第三方中转推荐，严禁发送敏感内容）</option>
              </select>
            </label>

            {isEdit && (
              <label className="row small" style={{ gap: 8, cursor: 'pointer' }}>
                <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
                <span>启用该供应商（关闭后会同步停用名下所有模型）</span>
              </label>
            )}
          </div>

          {error && <p className="form-error" role="alert">{error}</p>}

          <div className="row" style={{ gap: 8, justifyContent: 'flex-end' }}>
            <Button type="button" variant="quiet" onClick={onClose}>
              取消
            </Button>
            <Button type="submit" variant="primary" disabled={busy}>
              {local ? <Server size={13} /> : <Sparkles size={13} />}{' '}
              {busy ? '保存中…' : isEdit ? '保存供应商修改' : '保存供应商'}
            </Button>
          </div>
        </form>
      )}
    </SideSheet>
  )
}
