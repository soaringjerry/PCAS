import { lazy, Suspense, useEffect, useRef, useState } from 'react'
import { Link } from 'react-router'
import { ArrowLeft, ArrowUpRight, ChevronLeft, ChevronRight, Download, Film, Layers, RotateCcw } from 'lucide-react'
import { SourceSheet } from '../SourceSheet'
import { Button, Spinner, Tag } from '../ui'
import { useTraceWorkbench, type WorkbenchTab, type MobilePane, type TraceWorkbenchProps } from './useTraceWorkbench'
import { TraceCallTree } from './TraceCallTree'
import { TracePromptPane } from './TracePromptPane'
import { TraceEvidencePane } from './TraceEvidencePane'
import { TraceRawPane, TraceJsonPane } from './TraceRawPane'

export type { TraceWorkbenchProps, WorkbenchTab } from './useTraceWorkbench'

// Observe v4 panes load only when their tab is opened.
const ReplayPane = lazy(() => import('./replay/ReplayPane'))
const CacheXRayPane = lazy(() => import('./cache/CacheXRayPane'))

/** Full-Screen Observation Trace Workbench (P4):
 *  - Left 272px Unified Call Tree = Timing Waterfall (click any hop/specialist/selfcheck to swap Prompt)
 *  - Right wide pane: 组装 (Cache X-ray + Minimap + 48px Accordion + honest ≈ + Cache Boundary + truncated alert + 200-line windowing)
 *    | 依据 (plain-language memory lead + refs + writeback undo + error guide)
 *    | 输入输出 | 完整 JSON | 回放 */
export function TraceWorkbench(props: TraceWorkbenchProps) {
  const [showCalls,setShowCalls]=useState(false)
  const {
    active, patchUI, story, siblings, siblingIndex, onStepSibling, onBack,
    busyAction, undoActionId, handleUndo, downloadJSON, sourceRef, setSourceRef,
    activeDiagnostic, headline, isSmoke, telemetryParts, effectiveTab, effectiveMobilePane, promptSections, refs,
    tree, prompt, evidence, raw, json,
  } = useTraceWorkbench(props)

  const cacheSection = useRef<HTMLElement>(null)
  useEffect(() => {
    const section = cacheSection.current
    if (!active.focusCache || !section) return
    section.focus({ preventScroll: true })
    section.scrollIntoView({ block: 'start' })
  }, [active.focusCache, active.key, tree.resolvedCallId])

  return (
    <section className="obs-trace-wb" aria-label="全屏执行与 Prompt 组装解剖台">
      {/* Top Sticky Bar */}
      <header className="obs-trace-header">
        <div className="obs-trace-head-left">
          <button type="button" className="obs-back-link" onClick={onBack}>
            <ArrowLeft size={16} />
            <span>返回</span>
          </button>
          <div className="obs-trace-title-block">
            <div className="obs-trace-title-line">
              {isSmoke && <Tag tone="info">测试</Tag>}
              <h1 className="obs-trace-title">{headline}</h1>
              {story?.order?.orderCode && (
                <span className="obs-inline-code obs-mono">{story.order.orderCode}</span>
              )}
              {story?.hasIssue && <Tag tone="danger">{story.verdictLabel}</Tag>}
            </div>
            {telemetryParts.length > 0 && (
              <div className="obs-trace-telemetry obs-mono">{telemetryParts.join(' · ')}</div>
            )}
          </div>
        </div>

        <div className="obs-trace-head-actions">
          {(story?.order?.shopId || story?.order?.itemIds?.[0]) && (
            <Link className="obs-action-link" to={`/t/${story.order.shopId || story.order.itemIds[0]}`}>
              <span>打开事项</span>
              <ArrowUpRight size={13} />
            </Link>
          )}
          {undoActionId && (
            <Button
              size="sm"
              variant="quiet"
              disabled={busyAction}
              icon={<RotateCcw size={13} />}
              onClick={() => void handleUndo(undoActionId)}
            >
              撤销这一步
            </Button>
          )}
          <Button size="sm" variant="quiet" icon={<Download size={13} />} onClick={downloadJSON}>
            导出 JSON
          </Button>
          {siblings.length > 1 && onStepSibling && siblingIndex >= 0 && (
            <div className="obs-trace-stepper obs-desktop-only" aria-label="上下条切换">
              <span className="obs-mono obs-meta-text">
                {siblingIndex + 1} / {siblings.length}
              </span>
              <Button
                size="sm"
                variant="quiet"
                aria-label="上一条"
                disabled={siblingIndex <= 0}
                icon={<ChevronLeft size={15} />}
                onClick={() => onStepSibling(-1)}
              />
              <Button
                size="sm"
                variant="quiet"
                aria-label="下一条"
                disabled={siblingIndex >= siblings.length - 1}
                icon={<ChevronRight size={15} />}
                onClick={() => onStepSibling(1)}
              />
            </div>
          )}
        </div>
      </header>
      {activeDiagnostic && (
        <section className="obs-trace-diagnostic" aria-label="失败步骤诊断">
          <div>
            <strong>{[activeDiagnostic.stage, [activeDiagnostic.provider, activeDiagnostic.model].filter(Boolean).join('/')].filter(Boolean).join(' · ') || '执行异常'}</strong>
            <div>报错详情：{activeDiagnostic.message}</div>
            {activeDiagnostic.errorDetail && !activeDiagnostic.message?.includes(activeDiagnostic.errorDetail) && (
              <div className="obs-mono">{activeDiagnostic.errorDetail}</div>
            )}
          </div>
          {activeDiagnostic.callId && (activeDiagnostic.callId !== tree.resolvedCallId ||
            (activeDiagnostic.hasPayload !== false && (effectiveTab !== 'raw' || active.rawPane !== 'output'))) && (
            <Button size="sm" variant="quiet" onClick={() => patchUI({
              selectedCallId: activeDiagnostic.callId, expandedLayers: null,
              tab: 'raw', mobilePane: 'raw', rawPane: 'output',
            })}>
              {activeDiagnostic.callId !== tree.resolvedCallId ? '定位失败步骤' : '查看原始输出'}
            </Button>
          )}
        </section>
      )}

      <div className="obs-mobile-wb-tabs" role="tablist" aria-label="解剖视图切换">
        {(
          [
            { key: 'tree', label: '经过' },
            { key: 'prompt', label: `组装${promptSections.length > 0 ? ` (${promptSections.length})` : ''}` },
            { key: 'evidence', label: '依据' },
            { key: 'raw', label: '原文' },
            { key: 'replay', label: '回放' },
          ] as Array<{ key: MobilePane; label: string }>
        ).map((item) => (
          <button
            key={item.key}
            type="button"
            role="tab"
            aria-selected={effectiveMobilePane === item.key}
            className={`obs-sub-tab${effectiveMobilePane === item.key ? ' active' : ''}`}
            onClick={() => {
              patchUI({
                mobilePane: item.key,
                tab: item.key === 'tree' ? active.tab : item.key,
              })
            }}
          >
            {item.label}
          </button>
        ))}
      </div>

      {/* Main 2-Column Workbench Body */}
      <div className={`obs-wb-grid ${effectiveTab==='replay'&&!showCalls?'rp-wide':''} mobile-pane-${effectiveMobilePane}`}>
        <div className="obs-wb-left"><TraceCallTree {...tree} /></div>

        <div className="obs-wb-right">
          <div className="obs-wb-tabs obs-desktop-only" role="tablist" aria-label="解剖详情页签">
            {effectiveTab==='replay'&&<button type="button" className="obs-sub-tab rp-calls" aria-pressed={showCalls} onClick={()=>setShowCalls(!showCalls)}>{showCalls?<ChevronLeft size={14}/>:<ChevronRight size={14}/>}调用树</button>}
            {(
              [
                { key: 'prompt', label: '组装', count: promptSections.length > 0 ? promptSections.length : undefined },
                { key: 'evidence', label: '依据', count: refs.length > 0 ? refs.length : undefined },
                { key: 'raw', label: '输入输出' },
                { key: 'json', label: '完整 JSON' },
                { key: 'replay', label: '回放' },
              ] as Array<{ key: WorkbenchTab; label: string; count?: number }>
            ).map((t) => (
              <button
                key={t.key}
                type="button"
                role="tab"
                aria-selected={effectiveTab === t.key}
                className={`obs-sub-tab${effectiveTab === t.key ? ' active' : ''}`}
                onClick={() => patchUI({ tab: t.key, mobilePane: t.key === 'json' ? 'raw' : t.key })}
              >
                {t.key === 'prompt' && <Layers size={14} />}
                {t.key === 'replay' && <Film size={14} />}
                <span>{t.label}</span>
                {t.count !== undefined && <span className="obs-sub-count">{t.count}</span>}
              </button>
            ))}
          </div>

          <div className="obs-wb-content">
            {effectiveTab === 'prompt' && (
              <div className="obs-wb-pane stack">
                {tree.resolvedCallId && (
                  <section className="cx-section" ref={cacheSection} tabIndex={-1} aria-label="缓存 X 光">
                    <Suspense fallback={<div className="row obs-meta-text" role="status"><Spinner /> 正在载入缓存诊断…</div>}>
                      <CacheXRayPane callId={tree.resolvedCallId} embedded showDiffInitially={active.focusCache} />
                    </Suspense>
                  </section>
                )}
                <TracePromptPane {...prompt} />
              </div>
            )}
            {effectiveTab === 'evidence' && <TraceEvidencePane {...evidence} />}
            {effectiveTab === 'raw' && <TraceRawPane {...raw} />}
            {effectiveTab === 'json' && <TraceJsonPane {...json} />}
            {effectiveTab === 'replay' && (
              <Suspense fallback={<div className="obs-empty-callout" role="status"><Spinner /> 正在载入…</div>}>
                <ReplayPane
                  usageId={tree.activeUsageId}
                  conversation={tree.trace.data?.call?.id === tree.activeUsageId &&
                    (tree.trace.data?.call?.purpose === 'secretary' || tree.trace.data?.call?.purpose === 'secretary.answer') &&
                    tree.trace.data?.call.turnId === tree.trace.data?.turn?.id ? tree.trace.data?.turn : undefined}
                  promptSections={promptSections}
                  assemblyRounds={prompt.assemblyRounds}
                  onOpenRoundInAssembly={(round) => patchUI({ tab: 'prompt', mobilePane: 'prompt', focusRound: round, query: '' })}
                  onOpenCacheXRay={() => patchUI({ tab: 'prompt', mobilePane: 'prompt', focusCache: true })}
                />
              </Suspense>
            )}
          </div>
        </div>
      </div>

      {/* Mobile Sticky Prev/Next Footer */}
      {siblings.length > 1 && onStepSibling && siblingIndex >= 0 && (
        <div className="obs-mobile-wb-footer">
          <Button
            size="sm"
            variant="quiet"
            disabled={siblingIndex <= 0}
            icon={<ChevronLeft size={15} />}
            onClick={() => onStepSibling(-1)}
          >
            上一条
          </Button>
          <span className="obs-mono obs-meta-text">
            {siblingIndex + 1} / {siblings.length}
          </span>
          <Button
            size="sm"
            variant="quiet"
            disabled={siblingIndex >= siblings.length - 1}
            onClick={() => onStepSibling(1)}
          >
            下一条 <ChevronRight size={15} />
          </Button>
        </div>
      )}

      {sourceRef && <SourceSheet id={sourceRef.id} version={sourceRef.version} onClose={() => setSourceRef(null)} />}
    </section>
  )
}
