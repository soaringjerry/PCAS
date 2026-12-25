import { useEffect, useState } from 'react'
import { AlertTriangle, Database, Lock, RefreshCw, ShieldAlert } from 'lucide-react'
import type { PoolProviderView, RoutingPolicy } from '../../domain/inputs'
import { api } from '../../store/api'
import { useToast } from '../../store/toast'
import { SideSheet } from '../Overlay'
import { Button, Progress, Tag } from '../ui'

interface ShadowStatusView {
  activeVectorStore?: 'legacy' | 'halfvec3072'
  activeModel?: string
  shadowModel?: string
  legacyCount?: number
  halfvec3072Count?: number
  totalRecords?: number
  completedRecords?: number
  ready?: boolean
}

export function EmbeddingGuardSheet({
  embeddingModels,
  activeEmbeddingId,
  routing,
  onSaveRouting,
  onAddEmbeddingModel,
  onClose,
}: {
  embeddingModels: PoolProviderView[]
  activeEmbeddingId: string
  routing: RoutingPolicy
  onSaveRouting: (next: RoutingPolicy) => Promise<void>
  onAddEmbeddingModel: () => void
  onClose: () => void
}) {
  const toast = useToast()
  const availableModels = embeddingModels.filter((m) => m.enabled && m.available)
  const defaultSelected =
    (routing.embedding_provider && availableModels.some((m) => m.id === routing.embedding_provider)
      ? routing.embedding_provider
      : '') ||
    (activeEmbeddingId && availableModels.some((m) => m.id === activeEmbeddingId) ? activeEmbeddingId : '') ||
    availableModels[0]?.id ||
    ''
  const [selectedId, setSelectedId] = useState(defaultSelected)
  const [confirmedRisk, setConfirmedRisk] = useState(false)
  const [saving, setSaving] = useState(false)
  const [rebuilding, setRebuilding] = useState(false)
  const [shadow, setShadow] = useState<ShadowStatusView | null>(null)
  const [shadowModelId, setShadowModelId] = useState('')
  const [shadowBusy, setShadowBusy] = useState(false)
  const [notice, setNotice] = useState('')
  const [error, setError] = useState('')

  const gemini3072Models = availableModels.filter((m) => m.protocol === 'gemini')
  const effectiveShadowModelId = shadowModelId || gemini3072Models[0]?.id || ''

  useEffect(() => {
    let alive = true
    api<ShadowStatusView>('/v1/models/embeddings/shadow')
      .then((next) => {
        if (alive) setShadow(next)
      })
      .catch(() => {
        if (alive) setShadow(null)
      })
    return () => {
      alive = false
    }
  }, [])

  const currentModel = embeddingModels.find((m) => m.id === activeEmbeddingId)
  const changed = Boolean(selectedId) && selectedId !== (routing.embedding_provider || activeEmbeddingId)

  const confirmSwitch = async () => {
    if (!confirmedRisk || !selectedId) return
    setSaving(true)
    setError('')
    setNotice('')
    try {
      await onSaveRouting({ ...routing, embedding_provider: selectedId })
      setConfirmedRisk(false)
      setNotice('已切换主力向量模型。请点击下方「补建缺失向量」为历史记忆重新生成向量。')
    } catch (e) {
      setError(e instanceof Error ? e.message : '切换向量模型失败')
    } finally {
      setSaving(false)
    }
  }

  const rebuild = async () => {
    setRebuilding(true)
    setError('')
    setNotice('')
    try {
      const r = await api<{ queued: number }>('/v1/models/embeddings/rebuild', {})
      const msg = r.queued > 0 ? `已加入 ${r.queued} 条记忆向量重算任务，后台会自动完成。` : '现有记忆的向量已是完整状态。'
      setNotice(msg)
      toast.show(msg)
    } catch (e) {
      setError(e instanceof Error ? e.message : '启动向量补建失败')
    } finally {
      setRebuilding(false)
    }
  }

  const startShadow = async () => {
    setShadowBusy(true)
    setError('')
    setNotice('')
    try {
      const body = effectiveShadowModelId ? { providerId: effectiveShadowModelId } : {}
      const next = await api<ShadowStatusView>('/v1/models/embeddings/shadow/start', body)
      setShadow(next)
      setNotice('已启动 3072 维多模态影子向量回填，完成后再一键切换即可零中断升级。')
    } catch (e) {
      setError(e instanceof Error ? e.message : '启动 3072 影子回填失败（请先在模型库添加并启用 Gemini 向量模型）')
    } finally {
      setShadowBusy(false)
    }
  }

  const cutoverShadow = async (target: 'halfvec3072' | 'legacy') => {
    setShadowBusy(true)
    setError('')
    setNotice('')
    try {
      const next = await api<ShadowStatusView>('/v1/models/embeddings/shadow/cutover', { target })
      setShadow(next)
      const msg = target === 'halfvec3072' ? '已无损切换到 3072 维多模态向量库' : '已回切到经典向量库'
      setNotice(msg)
      toast.show(msg)
    } catch (e) {
      setError(e instanceof Error ? e.message : '切换向量库失败')
    } finally {
      setShadowBusy(false)
    }
  }

  const progress =
    shadow && (shadow.totalRecords ?? 0) > 0
      ? Math.min(1, (shadow.completedRecords ?? 0) / Math.max(1, shadow.totalRecords ?? 1))
      : 0

  return (
    <SideSheet title="记忆向量模型 · 慎重切换与迁移" onClose={onClose}>
      <div className="stack">
        <div className="callout callout-warn stack-sm" role="note" style={{ gap: 6 }}>
          <div className="row" style={{ gap: 6 }}>
            <ShieldAlert size={16} aria-hidden />
            <strong>向量模型请勿频繁更换</strong>
          </div>
          <p className="tiny" style={{ margin: 0, lineHeight: 1.55 }}>
            向量模型决定了整套记忆的数学坐标空间。更换主力向量模型后，历史记忆必须全部重新生成向量才能准确检索，过程既耗时也会消耗额度。建议选定后再稳定使用；若准备升级到 3072 维多模态向量（如 Gemini Embedding 2），优先用下方「影子库后台迁移」无损切换。
          </p>
        </div>

        {/* Current status */}
        <div className="companion-note stack-sm" style={{ gap: 4 }}>
          <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
            <Lock size={13} aria-hidden />
            <strong>当前主力向量：</strong>
            <span>{currentModel ? `${currentModel.name}（${currentModel.model}）` : activeEmbeddingId || '未配置'}</span>
            {shadow?.activeVectorStore === 'halfvec3072' ? (
              <Tag tone="success">3072 维多模态库</Tag>
            ) : (
              <Tag tone="neutral">经典向量库</Tag>
            )}
          </div>
          {shadow && (
            <div className="tiny muted">
              经典库 {shadow.legacyCount ?? 0} 条 · 3072 维库 {shadow.halfvec3072Count ?? 0} 条
            </div>
          )}
        </div>

        {/* Protected switch form */}
        <div className="stack-sm" style={{ paddingTop: 4, borderTop: '1px solid var(--sep)' }}>
          <div className="spread" style={{ gap: 8, flexWrap: 'wrap' }}>
            <strong className="small">切换主力向量模型</strong>
            <Button
              type="button"
              size="sm"
              variant="quiet"
              onClick={() => {
                onClose()
                onAddEmbeddingModel()
              }}
            >
              + 去模型库添加向量模型
            </Button>
          </div>

          {availableModels.length === 0 ? (
            <p className="tiny muted" style={{ margin: 0 }}>
              模型库里还没有可用的向量模型。点击右上角「+ 去模型库添加向量模型」先从已接入的供应商添加（如 OpenRouter、Google Gemini、硅基流动或本地 Ollama）。
            </p>
          ) : (
            <>
              <label className="stack-sm small">
                选择目标向量模型
                <select
                  className="input"
                  aria-label="选择目标主力向量模型"
                  value={selectedId}
                  onChange={(e) => {
                    setSelectedId(e.target.value)
                    setConfirmedRisk(false)
                  }}
                >
                  {availableModels.map((m) => (
                    <option key={m.id} value={m.id}>
                      {m.name} · {m.model}
                      {m.dimensions ? ` (${m.dimensions}d)` : ''}
                      {m.account_name ? ` — ${m.account_name}` : ''}
                    </option>
                  ))}
                </select>
              </label>

              {changed && (
                <label className="row tiny" style={{ gap: 8, alignItems: 'flex-start', cursor: 'pointer' }}>
                  <input
                    type="checkbox"
                    checked={confirmedRisk}
                    onChange={(e) => setConfirmedRisk(e.target.checked)}
                    style={{ marginTop: 2 }}
                  />
                  <span>
                    <AlertTriangle size={12} style={{ verticalAlign: '-1px', marginRight: 4 }} aria-hidden />
                    我了解更换主力向量模型后，需要重新为历史记忆生成向量，且旧向量无法与新模型混用。
                  </span>
                </label>
              )}

              <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
                <Button
                  type="button"
                  size="sm"
                  variant="primary"
                  disabled={!changed || !confirmedRisk || saving}
                  onClick={() => void confirmSwitch()}
                >
                  {saving ? '切换中…' : '确认更换主力向量模型'}
                </Button>
                <Button type="button" size="sm" variant="quiet" disabled={rebuilding} onClick={() => void rebuild()}>
                  <RefreshCw size={12} /> {rebuilding ? '排队中…' : '补建缺失向量'}
                </Button>
              </div>
            </>
          )}
        </div>

        {/* 3072d Multimodal Shadow Migration */}
        <div className="stack-sm" style={{ paddingTop: 10, borderTop: '1px solid var(--sep)' }}>
          <div className="row" style={{ gap: 6 }}>
            <Database size={14} aria-hidden />
            <strong className="small">3072 维多模态影子库迁移（推荐无损升级方式）</strong>
          </div>
          <p className="tiny muted" style={{ margin: 0 }}>
            在不中断当前检索的前提下，后台静默用 Gemini Embedding 2 重算全部历史记忆，完成后一键切换，随时可回退。
          </p>
          {shadow && (shadow.totalRecords ?? 0) > 0 && (
            <div className="stack-sm" style={{ gap: 4 }}>
              <div className="spread tiny muted">
                <span>影子回填进度</span>
                <span>
                  {shadow.completedRecords ?? 0} / {shadow.totalRecords ?? 0}
                  {shadow.ready ? ' · 已就绪' : ''}
                </span>
              </div>
              <Progress value={progress} />
            </div>
          )}
          {gemini3072Models.length > 0 && (
            <label className="stack-sm small">
              影子回填使用的 Gemini 向量模型
              <select
                className="input"
                aria-label="影子回填 Gemini 向量模型"
                value={effectiveShadowModelId}
                onChange={(e) => setShadowModelId(e.target.value)}
              >
                {gemini3072Models.map((m) => (
                  <option key={m.id} value={m.id}>
                    {m.name} · {m.model}
                  </option>
                ))}
              </select>
            </label>
          )}
          <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
            <Button
              type="button"
              size="sm"
              variant="quiet"
              disabled={shadowBusy || gemini3072Models.length === 0}
              onClick={() => void startShadow()}
            >
              {shadowBusy ? '处理中…' : '启动 3072 影子回填'}
            </Button>
            {shadow?.ready && shadow.activeVectorStore !== 'halfvec3072' && (
              <Button type="button" size="sm" variant="primary" disabled={shadowBusy} onClick={() => void cutoverShadow('halfvec3072')}>
                切换到 3072 维库
              </Button>
            )}
            {shadow?.activeVectorStore === 'halfvec3072' && (
              <Button type="button" size="sm" variant="quiet" disabled={shadowBusy} onClick={() => void cutoverShadow('legacy')}>
                回退到经典向量库
              </Button>
            )}
          </div>
          {gemini3072Models.length === 0 && (
            <p className="tiny muted" style={{ margin: 0 }}>
              提示：先在第三级接入「Google Gemini」供应商，再在第二级添加 <code>gemini-embedding-2-preview</code>（向量模态）即可在此一键启动迁移。
            </p>
          )}
        </div>

        {error && (
          <p className="form-error" role="alert">
            {error}
          </p>
        )}
        {notice && (
          <p className="callout" role="status">
            {notice}
          </p>
        )}
      </div>
    </SideSheet>
  )
}
