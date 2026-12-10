import { useMemo, useState, type ReactNode } from 'react'
import { AlertTriangle, Check, Code2, Copy, RotateCw, Search } from 'lucide-react'
import {
  accountingLabel,
  formatBytes,
  formatCost,
  formatDurationMs,
  formatTokens,
  functionLabel,
  outcomeBadge,
  reasonLabel,
  type ToolTraceItem,
} from '../../domain/observe'
import { parsePromptSections, promptLayerColor } from '../../domain/observeStory'
import { formatTimestamp } from '../../domain/time'
import { useStore } from '../../store/context'
import { useModelCallPayload } from '../../store/observe'
import { useToast } from '../../store/toast'
import { SideSheet } from '../Overlay'
import { Button, Fold, Seg, Spinner, Tag } from '../ui'

type PayloadTab = 'input' | 'layers' | 'system' | 'output' | 'full'

function tryPrettyJSON(raw: string): { isJSON: boolean; formatted: string } {
  const trimmed = raw.trim()
  if (!trimmed || (!trimmed.startsWith('{') && !trimmed.startsWith('['))) {
    return { isJSON: false, formatted: raw }
  }
  try {
    return { isJSON: true, formatted: JSON.stringify(JSON.parse(trimmed), null, 2) }
  } catch {
    return { isJSON: false, formatted: raw }
  }
}

function countHits(haystack: string, needle: string): number {
  if (!needle || !haystack) return 0
  const low = haystack.toLowerCase()
  const q = needle.toLowerCase()
  let count = 0
  let pos = 0
  while ((pos = low.indexOf(q, pos)) !== -1) {
    count++
    pos += q.length
    if (count >= 999) break
  }
  return count
}

function HighlightedPre({ text, query }: { text: string; query: string }) {
  const q = query.trim()
  if (!q) {
    return <pre className="obs-code-pre">{text}</pre>
  }
  const low = text.toLowerCase()
  const needle = q.toLowerCase()
  const parts: ReactNode[] = []
  let cursor = 0
  let idx: number
  let key = 0
  while ((idx = low.indexOf(needle, cursor)) !== -1 && key < 400) {
    if (idx > cursor) parts.push(text.slice(cursor, idx))
    parts.push(
      <mark key={key++} className="obs-code-mark">
        {text.slice(idx, idx + needle.length)}
      </mark>,
    )
    cursor = idx + needle.length
  }
  if (cursor < text.length) parts.push(text.slice(cursor))
  return <pre className="obs-code-pre">{parts}</pre>
}

/** DevTools-grade inspector for one model_calls invocation:
 *  shows exact System Prompt, Full Context / User Input, Output Schema,
 *  Raw Model Output, Error Details, and assembled Full Request JSON. */
export function CallPayloadSheet({ callId, onClose }: { callId: string; onClose: () => void }) {
  const { state } = useStore()
  const toast = useToast()
  const tz = state.settings.timezone ?? 'UTC'
  const { phase, data, problem, reload } = useModelCallPayload(callId)

  const [tab, setTab] = useState<PayloadTab>('input')
  const [selectedLayerId, setSelectedLayerId] = useState<string | null>(null)
  const [prettyJSON, setPrettyJSON] = useState(true)
  const [query, setQuery] = useState('')
  const [copiedKey, setCopiedKey] = useState('')

  const copyText = async (label: string, text: string) => {
    try {
      await navigator.clipboard.writeText(text)
      setCopiedKey(label)
      toast.show(`已复制${label}`)
      window.setTimeout(() => setCopiedKey((cur) => (cur === label ? '' : cur)), 1800)
    } catch {
      toast.show('复制失败，请手动选中复制')
    }
  }

  const parsedInput = useMemo(() => tryPrettyJSON(data?.modelInput ?? ''), [data?.modelInput])
  const parsedOutput = useMemo(() => tryPrettyJSON(data?.rawOutput ?? ''), [data?.rawOutput])

  const shownInput = prettyJSON && parsedInput.isJSON ? parsedInput.formatted : (data?.modelInput ?? '')
  const shownOutput = prettyJSON && parsedOutput.isJSON ? parsedOutput.formatted : (data?.rawOutput ?? '')

  const fullEnvelope = useMemo(() => {
    if (!data) return ''
    return JSON.stringify(
      {
        callId: data.callId,
        executionId: data.executionId,
        rootExecutionId: data.rootExecutionId,
        function: data.function,
        stage: data.stage,
        provider: data.provider,
        model: data.model,
        promptName: data.promptName || undefined,
        schemaName: data.schemaName || undefined,
        outcome: data.outcome,
        errorCode: data.errorCode || undefined,
        durationMs: data.durationMs,
        inputTokens: data.inputTokens,
        outputTokens: data.outputTokens,
        cost: data.cost,
        requestMeta: data.requestMeta,
        instructions: data.instructions,
        modelInput: parsedInput.isJSON ? JSON.parse(parsedInput.formatted) : data.modelInput,
        schema: data.schemaJson,
        rawOutput: parsedOutput.isJSON ? JSON.parse(parsedOutput.formatted) : data.rawOutput,
        errorDetail: data.errorDetail || undefined,
      },
      null,
      2,
    )
  }, [data, parsedInput, parsedOutput])

  const q = query.trim()
  const systemHits = useMemo(() => countHits(data?.instructions ?? '', q), [data?.instructions, q])
  const inputHits = useMemo(() => countHits(shownInput, q), [shownInput, q])
  const outputHits = useMemo(
    () => countHits(shownOutput, q) + countHits(data?.errorDetail ?? '', q),
    [shownOutput, data?.errorDetail, q],
  )
  const fullHits = useMemo(() => countHits(fullEnvelope, q), [fullEnvelope, q])

  const badge = data ? outcomeBadge(data.outcome) : null
  const searches = Array.isArray(data?.requestMeta?.searches)
    ? (data.requestMeta.searches as string[])
    : []
  const toolTraces = useMemo(
    () =>
      Array.isArray(data?.requestMeta?.toolTraces)
        ? (data!.requestMeta!.toolTraces as ToolTraceItem[])
        : [],
    [data],
  )
  const promptLayers = useMemo(() => {
    if (!data?.hasPayload) return []
    const cachePrefixBytes =
      typeof data.requestMeta?.cachePrefixBytes === 'number' ? data.requestMeta.cachePrefixBytes : 0
    return parsePromptSections({
      instructions: data.instructions ?? '',
      modelInput: data.modelInput ?? '',
      promptName: data.promptName,
      cachePrefixBytes,
      inputTokens: data.inputTokens,
      cachedInputTokens: data.cachedInputTokens,
      toolTraces,
    })
  }, [data, toolTraces])
  const activeLayer = useMemo(
    () => promptLayers.find((s) => s.id === selectedLayerId) ?? promptLayers[0] ?? null,
    [promptLayers, selectedLayerId],
  )
  const promptJSONStr = useMemo(() => {
    if (!data || data.promptJson === undefined || data.promptJson === null) return ''
    try {
      return JSON.stringify(data.promptJson, null, 2)
    } catch {
      return ''
    }
  }, [data])
  const schemaJSONStr = useMemo(() => {
    if (!data || data.schemaJson === undefined || data.schemaJson === null) return ''
    try {
      return JSON.stringify(data.schemaJson, null, 2)
    } catch {
      return ''
    }
  }, [data])

  const title = data
    ? `${functionLabel(data.function)}${data.stage && data.stage !== data.function ? ` · ${data.stage}` : ''}`
    : 'AI 调用请求体'

  return (
    <SideSheet
      title={title}
      className="obs-payload-sheet"
      onClose={onClose}
      top={
        data ? (
          <>
            <Tag tone="info">{data.model || '未记录模型'}</Tag>
            {badge && <Tag tone={badge.tone}>{badge.text}</Tag>}
            {data.truncated && <Tag tone="warning">超 512KB 已截断</Tag>}
          </>
        ) : undefined
      }
    >
      {phase === 'loading' && !data ? (
        <div className="mem-state" role="status">
          <Spinner /> 正在加载完整请求体与上下文…
        </div>
      ) : phase === 'failed' && !data ? (
        <div className="mem-state failed" role="alert">
          <span>没读到请求体：{problem}</span>
          <Button size="sm" icon={<RotateCw size={13} />} onClick={reload}>
            重试
          </Button>
        </div>
      ) : data ? (
        <div className="stack">
          {/* Meta summary strip */}
          <div className="obs-payload-meta">
            <div className="meta" style={{ marginTop: 0 }}>
              <span>调用 ID：<code>{data.callId.slice(0, 8)}</code></span>
              <span>渠道：{data.provider || '—'}</span>
              {data.promptName && <span>模板：{data.promptName}</span>}
              {data.schemaName && <span>Schema：{data.schemaName}</span>}
              <span>记账：{accountingLabel(data.accountingState)}</span>
              {data.inputTokens !== null && data.outputTokens !== null && (
                <span>Token：{formatTokens(data.inputTokens)} / {formatTokens(data.outputTokens)}</span>
              )}
              {data.cost !== null && <span>花费：{formatCost(data.cost)}</span>}
              {data.durationMs !== null && <span>耗时：{formatDurationMs(data.durationMs)}</span>}
              <span>时间：{formatTimestamp(data.createdAt, tz)}</span>
            </div>
            {data.errorCode && (
              <div className="obs-flow-warn" role="alert">
                <AlertTriangle size={13} />
                <span>异常码：{reasonLabel(data.errorCode)}</span>
              </div>
            )}
          </div>

          {!data.hasPayload ? (
            <div className="callout">
              <strong>未保存此调用的原始请求体与提示词</strong>
              <p className="small muted" style={{ margin: '4px 0 0' }}>
                此调用发生于开启请求体记录（迁移 068）之前，或已超过保留期（默认 30 天）/ 关联记忆已删除。上方已保留全部调用元信息与计费记录，新发起的前后台 AI 调用将自动记录完整请求体。
              </p>
            </div>
          ) : (
            <>
              {/* Search & Controls bar */}
              <div className="obs-payload-bar">
                <label className="search grow">
                  <Search size={14} />
                  <input
                    type="search"
                    placeholder="在提示词、上下文与输出中搜索关键字…"
                    aria-label="搜索请求体内容"
                    value={query}
                    onChange={(e) => setQuery(e.target.value)}
                  />
                </label>
                <Button
                  size="sm"
                  variant="quiet"
                  icon={<Code2 size={13} />}
                  onClick={() => setPrettyJSON((v) => !v)}
                >
                  {prettyJSON ? '显示原文' : '格式化 JSON'}
                </Button>
                <Button
                  size="sm"
                  variant="primary"
                  icon={copiedKey === '完整请求体 JSON' ? <Check size={13} /> : <Copy size={13} />}
                  onClick={() => void copyText('完整请求体 JSON', fullEnvelope)}
                >
                  复制完整 JSON
                </Button>
              </div>

              <Seg<PayloadTab>
                label="请求体内容分区"
                value={tab}
                onChange={setTab}
                items={[
                  { value: 'input', label: '完整上下文 / 输入', count: q ? inputHits : undefined },
                  { value: 'layers', label: 'Prompt 分层组装', count: promptLayers.length || undefined },
                  { value: 'system', label: 'System Prompt', count: q ? systemHits : undefined },
                  { value: 'output', label: '原始输出', count: q ? outputHits : undefined },
                  { value: 'full', label: '完整请求 JSON', count: q ? fullHits : undefined },
                ]}
              />

              {tab === 'layers' && (
                <div className="stack-sm">
                  {promptLayers.length === 0 ? (
                    <p className="small muted">未识别到可拆分的 Prompt 组装层。</p>
                  ) : (
                    <div className="obs-prompt-split compact">
                      <div className="obs-layer-stack" role="listbox" aria-label="Prompt 分层列表">
                        {promptLayers.map((sec) => {
                          const isSel = activeLayer?.id === sec.id
                          return (
                            <button
                              key={sec.id}
                              type="button"
                              role="option"
                              aria-selected={isSel}
                              className={`obs-layer-card${isSel ? ' active' : ''}`}
                              onClick={() => setSelectedLayerId(sec.id)}
                            >
                              <div className="obs-layer-card-top">
                                <span className="obs-layer-dot" style={{ background: promptLayerColor(sec.layer) }} />
                                <span className="obs-layer-tier">{sec.tierTag}</span>
                                <span className="obs-layer-name">{sec.shortLabel}</span>
                                <span className={`obs-cache-micro${sec.cached ? ' hit' : ''}`}>
                                  {sec.cached ? '缓存' : '实时'}
                                </span>
                              </div>
                              <div className="obs-layer-card-sub">
                                <span>~{formatTokens(sec.estTokens)} tok · {sec.pct}%</span>
                              </div>
                            </button>
                          )
                        })}
                      </div>
                      {activeLayer && (
                        <div className="obs-layer-preview">
                          <div className="obs-layer-preview-head">
                            <div>
                              <strong>{activeLayer.label}</strong>
                              <p className="tiny muted" style={{ margin: '2px 0 0' }}>
                                {activeLayer.note} · {formatBytes(activeLayer.bytes)}
                              </p>
                            </div>
                            <Button
                              size="sm"
                              variant="quiet"
                              icon={copiedKey === activeLayer.shortLabel ? <Check size={12} /> : <Copy size={12} />}
                              onClick={() => void copyText(activeLayer.shortLabel, activeLayer.text)}
                            >
                              复制本层
                            </Button>
                          </div>
                          <HighlightedPre text={activeLayer.text} query={query} />
                        </div>
                      )}
                    </div>
                  )}
                </div>
              )}

              {tab === 'input' && (
                <div className="stack-sm">
                  <div className="spread">
                    <span className="tiny muted">
                      实际发送给模型的上下文输入 · {formatBytes(new Blob([data.modelInput]).size)} · {data.modelInput.split('\n').length} 行
                    </span>
                    <Button
                      size="sm"
                      variant="quiet"
                      icon={copiedKey === '完整上下文' ? <Check size={12} /> : <Copy size={12} />}
                      onClick={() => void copyText('完整上下文', shownInput)}
                    >
                      复制输入
                    </Button>
                  </div>
                  {data.modelInput ? (
                    <HighlightedPre text={shownInput} query={query} />
                  ) : (
                    <p className="small muted">本次调用没有文本输入体。</p>
                  )}
                  {promptJSONStr && promptJSONStr.trim() !== shownInput.trim() && (
                    <Fold title="结构化原始 Prompt JSON" summary={formatBytes(new Blob([promptJSONStr]).size)}>
                      <HighlightedPre text={promptJSONStr} query={query} />
                    </Fold>
                  )}
                </div>
              )}

              {tab === 'system' && (
                <div className="stack-sm">
                  <div className="spread">
                    <span className="tiny muted">
                      模板：{data.promptName || '无'} · {formatBytes(new Blob([data.instructions]).size)} · {data.instructions.split('\n').length} 行
                    </span>
                    <Button
                      size="sm"
                      variant="quiet"
                      icon={copiedKey === 'System Prompt' ? <Check size={12} /> : <Copy size={12} />}
                      onClick={() => void copyText('System Prompt', data.instructions)}
                    >
                      复制 System Prompt
                    </Button>
                  </div>
                  {data.instructions ? (
                    <HighlightedPre text={data.instructions} query={query} />
                  ) : (
                    <p className="small muted">本次调用（如向量化或音频转写）未使用 System Prompt。</p>
                  )}
                  {schemaJSONStr && (
                    <Fold title={`输出 JSON Schema（${data.schemaName || 'structured'}）`} summary={formatBytes(new Blob([schemaJSONStr]).size)}>
                      <HighlightedPre text={schemaJSONStr} query={query} />
                    </Fold>
                  )}
                </div>
              )}

              {tab === 'output' && (
                <div className="stack-sm">
                  {data.errorDetail && (
                    <div className="obs-flow-warn" role="alert">
                      <AlertTriangle size={14} />
                      <div className="grow">
                        <strong>报错详情：</strong>
                        <span style={{ overflowWrap: 'anywhere' }}>{data.errorDetail}</span>
                      </div>
                    </div>
                  )}
          {searches.length > 0 && (
                    <div className="obs-flow-row">
                      <span className="tiny muted">联网搜索词：</span>
                      {searches.map((s, i) => (
                        <Tag key={i} tone="info">{s}</Tag>
                      ))}
                    </div>
                  )}
                  {toolTraces.length > 0 && (
                    <Fold title={`多轮工具与团队调用（${toolTraces.length} 步）`} defaultOpen>
                      <div className="stack-xs">
                        {toolTraces.map((tr, idx) => (
                          <div key={idx} className="obs-flow-row">
                            <Tag tone={tr.error ? 'warning' : 'info'}>
                              R{Math.max(tr.round ?? 1, 1)} · {tr.role || tr.tool}
                            </Tag>
                            <span className="small">
                              <code>{tr.tool}</code>
                              {tr.summary ? ` · ${tr.summary}` : ''}
                              {tr.query ? `（${tr.query}）` : ''}
                              {tr.error ? ` ⚠️ ${tr.error}` : ''}
                            </span>
                            {tr.durationMs ? <span className="tiny muted">{formatDurationMs(tr.durationMs)}</span> : null}
                          </div>
                        ))}
                      </div>
                    </Fold>
                  )}
                  <div className="spread">
                    <span className="tiny muted">
                      模型原始返回 · {formatBytes(new Blob([data.rawOutput]).size)} · {data.rawOutput ? data.rawOutput.split('\n').length : 0} 行
                    </span>
                    {data.rawOutput && (
                      <Button
                        size="sm"
                        variant="quiet"
                        icon={copiedKey === '模型原始输出' ? <Check size={12} /> : <Copy size={12} />}
                        onClick={() => void copyText('模型原始输出', shownOutput)}
                      >
                        复制输出
                      </Button>
                    )}
                  </div>
                  {data.rawOutput ? (
                    <HighlightedPre text={shownOutput} query={query} />
                  ) : (
                    <p className="small muted">本次调用无文本返回（如失败、中断或向量化调用）。</p>
                  )}
                </div>
              )}

              {tab === 'full' && (
                <div className="stack-sm">
                  <div className="spread">
                    <span className="tiny muted">完整请求/响应调试 JSON（含元信息、指令、输入、Schema 与输出）</span>
                    <Button
                      size="sm"
                      variant="quiet"
                      icon={copiedKey === '完整请求体 JSON' ? <Check size={12} /> : <Copy size={12} />}
                      onClick={() => void copyText('完整请求体 JSON', fullEnvelope)}
                    >
                      复制 JSON
                    </Button>
                  </div>
                  <HighlightedPre text={fullEnvelope} query={query} />
                </div>
              )}
            </>
          )}
        </div>
      ) : null}
    </SideSheet>
  )
}
