import { useMemo } from 'react'
import { AlertTriangle, Check, ChevronDown, ChevronsDownUp, ChevronsUpDown, Copy, Search, X } from 'lucide-react'
import { formatBytes, formatCost, formatTokens } from '../../domain/observe'
import { promptLayerColor } from '../../domain/observeStory'
import { Button, Spinner } from '../ui'
import { TraceRoundsTimeline } from './TraceRoundsTimeline'
import { roundHits } from './assemblyRounds'
import { countHits } from './traceWorkbenchHelpers'
import { WindowedHighlightedPre } from './WindowedHighlightedPre'
import type { TraceWorkbenchModel } from './useTraceWorkbench'

export function TracePromptPane({
  active, patchUI, copiedKey, copyText, resolvedCallId, payload, promptSections, schemaJSONStr,
  assemblyRounds, cachePrefixBytes, activeCachedTokens, activeCacheSavings, activeCacheHitPct,
}: TraceWorkbenchModel['prompt']) {
  const displayedSections = useMemo(() => {
    if (active.promptSort === 'cost') {
      return [...promptSections].sort((a, b) => b.estTokens - a.estTokens || b.bytes - a.bytes)
    }
    return promptSections
  }, [active.promptSort, promptSections])

  // Determine the single default auto-expanded layer (warning > search hit > L4c request > first).
  const q = active.query.trim()
  const defaultExpandedId = useMemo<string | null>(() => {
    if (displayedSections.length === 0) return null
    const warnHit = displayedSections.find((s) => Boolean(s.warning))
    if (warnHit) return warnHit.id
    if (q) {
      const searchHit = displayedSections.find((s) => countHits(s.text, q) > 0)
      if (searchHit) return searchHit.id
    }
    const req = displayedSections.find((s) => s.layer === 'request')
    if (req) return req.id
    return displayedSections[0].id
  }, [displayedSections, q])

  const isLayerExpanded = (id: string): boolean => {
    if (active.expandedLayers !== null) return Boolean(active.expandedLayers[id])
    return id === defaultExpandedId
  }

  const toggleLayer = (id: string) => {
    const base: Record<string, boolean> =
      active.expandedLayers !== null
        ? { ...active.expandedLayers }
        : defaultExpandedId
          ? { [defaultExpandedId]: true }
          : {}
    base[id] = !base[id]
    patchUI({ expandedLayers: base })
  }

  const allExpanded = useMemo(() => {
    if (displayedSections.length === 0) return false
    return displayedSections.every((s) =>
      active.expandedLayers !== null ? Boolean(active.expandedLayers[s.id]) : s.id === defaultExpandedId,
    )
  }, [active.expandedLayers, defaultExpandedId, displayedSections])

  const toggleExpandAll = () => {
    if (allExpanded) {
      patchUI({ expandedLayers: {} })
    } else {
      const next: Record<string, boolean> = {}
      for (const s of displayedSections) next[s.id] = true
      if (schemaJSONStr) next.__schema__ = true
      patchUI({ expandedLayers: next })
    }
  }

  const jumpToLayer = (id: string) => {
    const base: Record<string, boolean> =
      active.expandedLayers !== null
        ? { ...active.expandedLayers }
        : defaultExpandedId
          ? { [defaultExpandedId]: true }
          : {}
    base[id] = true
    patchUI({ expandedLayers: base })
    window.requestAnimationFrame(() => {
      document.getElementById(`obs-layer-${id}`)?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
    })
  }

  // Cache boundary index (between last cached prompt section and first non-cached section).
  const cacheBoundaryIndex = useMemo(() => {
    if (active.promptSort !== 'pos') return -1
    let lastCached = -1
    for (let i = 0; i < displayedSections.length; i++) {
      if (displayedSections[i].layer === 'tools') continue
      if (displayedSections[i].cached) lastCached = i
    }
    if (lastCached < 0 || lastCached >= displayedSections.length - 1) return -1
    return lastCached
  }, [active.promptSort, displayedSections])

  const cacheBoundaryEstimated = cachePrefixBytes <= 0

  const warningSections = useMemo(() => promptSections.filter((s) => Boolean(s.warning)), [promptSections])
  const totalSearchHits = useMemo(() => {
    if (!q) return 0
    return promptSections.reduce((sum, s) => sum + countHits(s.text, q), 0) + countHits(schemaJSONStr, q)
      + assemblyRounds.reduce((sum, turn) => sum + roundHits(turn, q), 0)
  }, [assemblyRounds, promptSections, q, schemaJSONStr])

  const minimapTotalTok = Math.max(
    displayedSections.reduce((sum, s) => sum + Math.max(s.estTokens, 1), 0),
    1,
  )

  if (payload.phase === 'failed') {
    return (
      <div className="obs-empty-callout" role="alert">
        <p className="obs-empty-title">无法加载此次调用的 Prompt</p>
        <p className="obs-meta-text">{payload.problem}</p>
        <Button size="sm" onClick={payload.reload}>重试</Button>
      </div>
    )
  }

  const emptyPrompt = promptSections.length === 0 && !schemaJSONStr && assemblyRounds.length === 0
  const blocked = payload.data?.errorCode === 'vault_cloud_blocked'
  const showMinimap = displayedSections.length > 1
  const multiSection = displayedSections.length + (schemaJSONStr ? 1 : 0) > 1
  return (
    <>
      {resolvedCallId && payload.phase === 'loading' && !payload.data ? (
        <div className="row obs-meta-text" style={{ padding: '20px 0' }}>
          <Spinner /> 正在加载 Prompt 各层组装内容…
        </div>
      ) : !resolvedCallId || !payload.data?.hasPayload || emptyPrompt ? (
        <div className="obs-empty-callout" role="status">
          <p className="obs-empty-title">
            {blocked ? '本次调用在发往云端前已被隐私闸门拦截' : '未保存此次调用的完整 Prompt 文本'}
          </p>
          <p className="obs-meta-text">
            {blocked
              ? '为保护保险库内容，系统未向云端发送请求，也未保存本次 Prompt 文本。可在下方「依据」或左侧其他步骤查看上下文。'
              : resolvedCallId
                ? '该调用可能早于请求体记录开启时间、已超过保留期，或属于无文本请求。'
                : '这条记录不含模型调用，可在「依据」页签查看关联上下文与执行改动。'}
          </p>
          <Button size="sm" variant="quiet" onClick={() => patchUI({ tab: 'evidence', mobilePane: 'evidence' })}>
            查看依据与结果 ›
          </Button>
        </div>
      ) : (
        <>
          {/* Slim Toolbar: Search + Sort (按位置 | 按花费) + Expand/Collapse All */}
          <div className="obs-prompt-toolbar">
            <label className="search grow">
              <Search size={15} />
              <input
                type="search"
                placeholder="在全部 Prompt 分层中搜索关键字（如记忆、项目、规则）…"
                aria-label="在 Prompt 组装层中搜索"
                value={active.query}
                onChange={(e) => patchUI({ query: e.target.value })}
              />
              {q && (
                <>
                  <span className="obs-search-hits obs-mono">
                    {totalSearchHits > 0 ? `${totalSearchHits} 处` : '无命中'}
                  </span>
                  <button
                    type="button"
                    className="obs-clear-btn"
                    aria-label="清空搜索"
                    onClick={() => patchUI({ query: '' })}
                  >
                    <X size={13} />
                  </button>
                </>
              )}
            </label>

            {showMinimap && (
              <div className="obs-sort-toggle" role="group" aria-label="Prompt 分层排序">
                <button
                  type="button"
                  className={`obs-sort-btn${active.promptSort === 'pos' ? ' active' : ''}`}
                  aria-pressed={active.promptSort === 'pos'}
                  onClick={() => patchUI({ promptSort: 'pos' })}
                >
                  按位置
                </button>
                <button
                  type="button"
                  className={`obs-sort-btn${active.promptSort === 'cost' ? ' active' : ''}`}
                  aria-pressed={active.promptSort === 'cost'}
                  onClick={() => patchUI({ promptSort: 'cost' })}
                >
                  按花费
                </button>
              </div>
            )}

            {multiSection && (
              <Button
                size="sm"
                variant="quiet"
                icon={allExpanded ? <ChevronsDownUp size={14} /> : <ChevronsUpDown size={14} />}
                onClick={toggleExpandAll}
              >
                {allExpanded ? '全部收起' : '全部展开'}
              </Button>
            )}
          </div>

          {assemblyRounds.length > 0 && (
            <TraceRoundsTimeline key={resolvedCallId} assemblyRounds={assemblyRounds} promptSections={promptSections}
              query={q} focusRound={active.focusRound} jumpToLayer={jumpToLayer} copyText={copyText} copiedKey={copiedKey} />
          )}

          {/* Honest Truncation / Budget Warning Strip (ONLY when real issues exist!) */}
          {(payload.data?.truncated || warningSections.length > 0) && (
            <div className="obs-prompt-warnings" role="status" aria-label="Prompt 截断与裁剪提示">
              {payload.data?.truncated && (
                <div className="obs-warn-line">
                  <AlertTriangle size={15} />
                  <span>
                    原始请求体超出保存上限已被<strong>截断</strong>，以下分层基于已保存部分解析。
                  </span>
                </div>
              )}
              {warningSections.map((sec) => (
                <div key={sec.id} className="obs-warn-line">
                  <AlertTriangle size={15} />
                  <span>
                    <strong>{sec.tierTag} · {sec.shortLabel}</strong>：{sec.warning}
                  </span>
                  <button type="button" className="obs-text-link" onClick={() => jumpToLayer(sec.id)}>
                    定位到该层
                  </button>
                </div>
              ))}
            </div>
          )}

          {/* Mobile Sticky Horizontal Stacked Minimap (hidden when <= 1 layer) */}
          {showMinimap && (
            <div className="obs-minimap-mobile" role="navigation" aria-label="Prompt 分层比例条">
              {displayedSections.map((sec) => {
                const w = Math.max(3, (sec.estTokens / minimapTotalTok) * 100)
                const hasHit = q ? countHits(sec.text, q) > 0 : false
                return (
                  <button
                    key={sec.id}
                    type="button"
                    className={`obs-mm-hseg${sec.cached ? ' cached' : ' dynamic'}${isLayerExpanded(sec.id) ? ' active' : ''}`}
                    style={{ width: `${w}%`, '--layer-color': promptLayerColor(sec.layer) } as React.CSSProperties}
                    title={`${sec.tierTag} ${sec.shortLabel} · ≈${formatTokens(sec.estTokens)} (${sec.pct}%)`}
                    aria-label={`跳到 ${sec.shortLabel}（约 ${formatTokens(sec.estTokens)} tok）`}
                    onClick={() => jumpToLayer(sec.id)}
                  >
                    {hasHit && <span className="obs-mm-tick hit" />}
                    {sec.warning && <span className="obs-mm-tick warn" />}
                  </button>
                )
              })}
            </div>
          )}

          {/* Desktop Left Vertical Minimap (only when >= 2 layers; height bounded to accordion height) + Continuous 48px Accordion Stack */}
          <div className={`obs-prompt-workbench${showMinimap ? '' : ' no-minimap'}`}>
            {showMinimap && (
              <div className="obs-minimap-track">
                <nav className="obs-minimap-rail" aria-label="Prompt 分层比例图">
                  {displayedSections.map((sec) => {
                    const flexGrow = Math.max(sec.estTokens, Math.round(minimapTotalTok * 0.04))
                    const hasHit = q ? countHits(sec.text, q) > 0 : false
                    const open = isLayerExpanded(sec.id)
                    return (
                      <button
                        key={sec.id}
                        type="button"
                        className={`obs-mm-vseg${sec.cached ? ' cached' : ' dynamic'}${open ? ' active' : ''}`}
                        style={{ flexGrow, '--layer-color': promptLayerColor(sec.layer) } as React.CSSProperties}
                        title={`${sec.tierTag} ${sec.shortLabel} · ≈${formatTokens(sec.estTokens)} tok (${sec.pct}%)${sec.cached ? ' · 缓存' : ' · 实时'}`}
                        aria-label={`跳到 ${sec.shortLabel}（约 ${formatTokens(sec.estTokens)} tok）`}
                        onClick={() => jumpToLayer(sec.id)}
                      >
                        {hasHit && <span className="obs-mm-tick hit" />}
                        {sec.warning && <span className="obs-mm-tick warn" />}
                      </button>
                    )
                  })}
                </nav>
              </div>
            )}

            <div className="obs-acc-list" role="list" aria-label="Prompt 组装分层">
              {displayedSections.map((sec, idx) => {
                const open = isLayerExpanded(sec.id)
                const hits = q ? countHits(sec.text, q) : 0
                const lineCount = sec.text.split('\n').length
                const showBoundaryAfter = idx === cacheBoundaryIndex
                return (
                  <div key={sec.id} className="obs-acc-item-wrap" role="listitem">
                    <div
                      id={`obs-layer-${sec.id}`}
                      className={`obs-acc-card${open ? ' open' : ''}${sec.warning ? ' has-warn' : ''}`}
                    >
                      <button
                        type="button"
                        className="obs-acc-head"
                        aria-expanded={open}
                        onClick={() => toggleLayer(sec.id)}
                      >
                        <span className="obs-acc-left">
                          <span
                            className="obs-layer-dot"
                            style={{ background: promptLayerColor(sec.layer) }}
                            aria-hidden="true"
                          />
                          <span className="obs-acc-tier obs-mono">{sec.tierTag}</span>
                          <span className="obs-acc-name">{sec.shortLabel}</span>
                          {sec.summaryTags.length > 0 && (
                            <span className="obs-acc-summary">{sec.summaryTags.slice(0, 2).join(' · ')}</span>
                          )}
                          {sec.warning && <span className="obs-acc-warn-badge">⚠ {sec.warning}</span>}
                          {hits > 0 && <span className="obs-acc-hit-badge">命中 {hits}</span>}
                        </span>

                        <span className="obs-acc-right">
                          <span className="obs-mono obs-acc-tok">
                            ≈{formatTokens(sec.estTokens)} ({sec.pct}%)
                          </span>
                          <span className={`obs-acc-cache${sec.cached ? ' hit' : ''}`}>
                            {sec.cached ? (sec.cacheEstimated ? '缓存(估)' : '缓存') : '实时'}
                          </span>
                          <ChevronDown size={15} className={`obs-chevron${open ? ' open' : ''}`} aria-hidden="true" />
                        </span>
                      </button>

                      {open && (
                        <div className="obs-acc-body">
                          <div className="obs-acc-meta-bar">
                            <span className="obs-meta-text">
                              {sec.note} · {formatBytes(sec.bytes)} · {lineCount.toLocaleString('zh-CN')} 行
                            </span>
                            <Button
                              size="sm"
                              variant="quiet"
                              icon={copiedKey === sec.id ? <Check size={13} /> : <Copy size={13} />}
                              onClick={() => void copyText(sec.id, sec.text)}
                            >
                              复制本层
                            </Button>
                          </div>
                          <WindowedHighlightedPre
                            text={sec.text}
                            query={active.query}
                            expanded={Boolean(active.expandedFullCode[sec.id])}
                            onExpand={() =>
                              patchUI({
                                expandedFullCode: { ...active.expandedFullCode, [sec.id]: true },
                              })
                            }
                          />
                        </div>
                      )}
                    </div>

                    {showBoundaryAfter && (
                      <div
                        className={`obs-cache-boundary${cacheBoundaryEstimated ? ' estimated' : ' exact'}`}
                        role="separator"
                      >
                        <span>
                          {cacheBoundaryEstimated
                            ? `缓存前缀线（按总命中率估算 · 约 ${activeCacheHitPct}% 命中）`
                            : `缓存前缀线 · 之上 ${activeCachedTokens ? formatTokens(activeCachedTokens) : `${activeCacheHitPct}%`} 命中${activeCacheSavings > 0.0001 ? `，省 ${formatCost(activeCacheSavings)}` : ''}`}
                        </span>
                      </div>
                    )}
                  </div>
                )
              })}

              {/* Schema Row inside Accordion */}
              {schemaJSONStr && (
                <div className="obs-acc-item-wrap" role="listitem">
                  <div
                    id="obs-layer-__schema__"
                    className={`obs-acc-card${isLayerExpanded('__schema__') ? ' open' : ''}`}
                  >
                    <button
                      type="button"
                      className="obs-acc-head"
                      aria-expanded={isLayerExpanded('__schema__')}
                      onClick={() => toggleLayer('__schema__')}
                    >
                      <span className="obs-acc-left">
                        <span className="obs-layer-dot" style={{ background: '#64748b' }} aria-hidden="true" />
                        <span className="obs-acc-tier obs-mono">Schema</span>
                        <span className="obs-acc-name">输出格式约束</span>
                        <span className="obs-acc-summary">{payload.data?.schemaName || 'structured'}</span>
                        {q && countHits(schemaJSONStr, q) > 0 && (
                          <span className="obs-acc-hit-badge">命中 {countHits(schemaJSONStr, q)}</span>
                        )}
                      </span>
                      <span className="obs-acc-right">
                        <span className="obs-mono obs-acc-tok">{formatBytes(new Blob([schemaJSONStr]).size)}</span>
                        <ChevronDown
                          size={15}
                          className={`obs-chevron${isLayerExpanded('__schema__') ? ' open' : ''}`}
                          aria-hidden="true"
                        />
                      </span>
                    </button>
                    {isLayerExpanded('__schema__') && (
                      <div className="obs-acc-body">
                        <div className="obs-acc-meta-bar">
                          <span className="obs-meta-text">强制约束模型返回合法的结构化字段</span>
                          <Button
                            size="sm"
                            variant="quiet"
                            icon={copiedKey === 'Schema' ? <Check size={13} /> : <Copy size={13} />}
                            onClick={() => void copyText('Schema', schemaJSONStr)}
                          >
                            复制 Schema
                          </Button>
                        </div>
                        <WindowedHighlightedPre
                          text={schemaJSONStr}
                          query={active.query}
                          expanded={Boolean(active.expandedFullCode.__schema__)}
                          onExpand={() =>
                            patchUI({
                              expandedFullCode: { ...active.expandedFullCode, __schema__: true },
                            })
                          }
                        />
                      </div>
                    )}
                  </div>
                </div>
              )}
            </div>
          </div>
        </>
      )}
    </>
  )
}
