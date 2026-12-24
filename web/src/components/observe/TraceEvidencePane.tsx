import { useMemo } from 'react'
import { Link } from 'react-router'
import {
  AlertTriangle,
  ArrowUpRight,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Database,
  FileText,
  Film,
  GitBranch,
  Search,
  Sparkles,
  Undo2,
  X,
} from 'lucide-react'
import { formatHitPct, formatUSD } from '../../domain/team'
import { findThing, thingTitle } from '../../domain/things'
import { formatTimestamp } from '../../domain/time'
import {
  accountingLabel,
  canOfferUndo,
  formatBytes,
  formatDurationMs,
  formatTokens,
  functionLabel,
  gapLabel,
  planGroupLabel,
  recallDepthLabel,
  refKindLabel,
  toolActionLabel,
  toolErrorLabel,
  toolKindInfo,
  traceRoleLabel,
  type ActivityEvent,
} from '../../domain/observe'
import { Chip } from '../controls'
import { Markdown } from '../Markdown'
import { RoleBadge } from '../RoleBadge'
import { Button, Spinner, Tag } from '../ui'
import { refKey } from './traceWorkbenchHelpers'
import type { TraceWorkbenchModel } from './useTraceWorkbench'

function extractAnswerSignals(answer: string): string[] {
  if (!answer) return []
  const signals = new Set<string>()
  for (const m of answer.matchAll(/https?:\/\/[^\s)\]<>"']+/gi)) {
    signals.add(m[0].toLowerCase())
    const statusMatch = m[0].match(/status\/(\d{10,})/i)
    if (statusMatch) signals.add(statusMatch[1])
  }
  for (const m of answer.matchAll(/@([A-Za-z0-9_]{3,})/g)) {
    signals.add('@' + m[1].toLowerCase())
    signals.add(m[1].toLowerCase())
  }
  for (const m of answer.matchAll(/「([^」]{3,32})」|“([^”]{3,32})”/g)) {
    const phrase = (m[1] || m[2] || '').trim().toLowerCase()
    if (phrase.length >= 3) signals.add(phrase)
  }
  for (const m of answer.matchAll(/[A-Za-z][A-Za-z0-9_-]{3,}/g)) {
    const tok = m[0].toLowerCase()
    if (!['https', 'http', 'status', 'pcas'].includes(tok)) signals.add(tok)
  }
  return [...signals]
}

type EvidenceRefItem = TraceWorkbenchModel['evidence']['refs'][number]

function isXPostRef(ref: EvidenceRefItem): boolean {
  const t = (ref.text || '').toLowerCase()
  return t.includes('x.com/') || t.includes('twitter.com/') || /@[a-z0-9_]{3,}/.test(t) || t.includes('推文') || t.includes('点赞')
}

function isMailRef(ref: EvidenceRefItem): boolean {
  const t = (ref.text || '').toLowerCase()
  return t.includes('subject:') || t.includes('发件人') || t.includes('收件人') || t.includes('邮件') || /[a-z0-9._%+-]+@[a-z0-9.-]+\.[a-z]{2,}/.test(t)
}

export function TraceEvidencePane({
  active, patchUI, story, onTraceExec, state, tz, busyAction, handleUndo, setSourceRef,
  activeUsageId, trace, traceCall, payload, inv, toolTraces, toolRounds, cachePrefixBytes,
  refs, guidance, answerText, triggerText, execIdToTrace,
}: TraceWorkbenchModel['evidence']) {
  const depSet = useMemo(
    () => new Set(Array.isArray(trace.data?.turn?.dependencyKeys) ? trace.data.turn.dependencyKeys : []),
    [trace.data],
  )
  const rawDirectRefs = useMemo(() => refs.filter((r) => depSet.has(refKey(r))), [depSet, refs])

  // Detect bulk turns where dependencies dumped all retrieved refs (e.g. 239 == 239)
  // and narrow to refs whose URLs, @handles, or quoted terms actually appear in the answer.
  const isBulkUnnarrowed = refs.length > 3 && rawDirectRefs.length === refs.length
  const answerHitSet = useMemo(() => {
    const out = new Set<string>()
    if (!answerText) return out
    const signals = extractAnswerSignals(answerText)
    if (signals.length === 0) return out
    for (const r of refs) {
      const hay = (r.text || '').toLowerCase()
      if (!hay) continue
      if (signals.some((sig) => hay.includes(sig))) {
        out.add(refKey(r))
      }
    }
    return out
  }, [answerText, refs])

  const effectiveDirectSet = useMemo(() => {
    if (isBulkUnnarrowed) return answerHitSet
    if (depSet.size > 0) return depSet
    return answerHitSet
  }, [answerHitSet, depSet, isBulkUnnarrowed])

  const directRefs = useMemo(
    () => refs.filter((r) => effectiveDirectSet.has(refKey(r))),
    [effectiveDirectSet, refs],
  )
  const sourceRefs = useMemo(
    () => refs.filter((r) => r.kind === 'source' || r.kind === 'chunk' || (r.kind === 'episode' && Boolean(r.sourceId))),
    [refs],
  )
  const xRefs = useMemo(() => refs.filter(isXPostRef), [refs])
  const mailRefs = useMemo(() => refs.filter(isMailRef), [refs])

  const evidenceQuery = (active.evidenceQuery || '').trim().toLowerCase()
  const filteredRefs = useMemo(() => {
    const byTab =
      active.refFilter === 'direct'
        ? directRefs
        : active.refFilter === 'claim'
          ? refs.filter((r) => r.kind !== 'source')
          : active.refFilter === 'source'
            ? sourceRefs
            : active.refFilter === 'x'
              ? xRefs
              : active.refFilter === 'mail'
                ? mailRefs
                : refs
    const searched = evidenceQuery
      ? byTab.filter((r) => (r.text || '').toLowerCase().includes(evidenceQuery) || r.id.toLowerCase().includes(evidenceQuery))
      : byTab
    if (effectiveDirectSet.size === 0 || active.refFilter === 'direct') return searched
    return [...searched].sort((a, b) => Number(effectiveDirectSet.has(refKey(b))) - Number(effectiveDirectSet.has(refKey(a))))
  }, [active.refFilter, directRefs, effectiveDirectSet, evidenceQuery, mailRefs, refs, sourceRefs, xRefs])

  const activeRefs = useMemo(() => filteredRefs.filter((r) => !r.deleted), [filteredRefs])
  const deletedRefs = useMemo(() => filteredRefs.filter((r) => r.deleted), [filteredRefs])
  const longAnswer = Boolean(answerText && (answerText.length > 520 || answerText.split('\n').length > 10))
  const showDirectChip = directRefs.length > 0 && directRefs.length < refs.length

  return (
    <div className="obs-wb-pane stack">
      {trace.phase === 'loading' && !trace.data && activeUsageId && (
        <div className="row obs-meta-text">
          <Spinner /> 正在加载调用依据与执行结果…
        </div>
      )}

      {/* Error Resolution Guide */}
      {guidance && (
        <div
          className={`obs-guidance-card ${guidance.severity}`}
          role={guidance.severity === 'action' ? 'alert' : 'status'}
          aria-label="原因说明与处理建议"
        >
          <div className="obs-guidance-head">
            {guidance.severity === 'action' ? <AlertTriangle size={16} /> : <CheckCircle2 size={16} />}
            <strong>{guidance.headline}</strong>
          </div>
          <p className="obs-guidance-body">{guidance.whatHappened}</p>
          <p className="obs-guidance-action">
            <strong>建议处理：</strong>
            {guidance.actionText}
          </p>
          {guidance.linkTo && guidance.linkLabel && (
            <div style={{ marginTop: 6 }}>
              <Link className="obs-action-link" to={guidance.linkTo}>
                <span>{guidance.linkLabel}</span>
                <ArrowUpRight size={13} />
              </Link>
            </div>
          )}
        </div>
      )}

      {/* Question & Final Answer */}
      {(triggerText || answerText) && (
        <div className="obs-qa-prose stack">
          {triggerText && (
            <div className="obs-prose-block">
              <div className="obs-prose-head">
                <span className="obs-prose-label">触发输入</span>
                {traceCall?.tier && (
                  <span className="obs-plan-pill tier">
                    召回深度 {recallDepthLabel(traceCall.tier) || traceCall.tier}
                  </span>
                )}
              </div>
              <p className="obs-prose-text">「{triggerText}」</p>
              {trace.data?.planGroups && trace.data.planGroups.length > 0 && (() => {
                const groups = trace.data.planGroups
                const shownGroups = active.showAllPlanGroups ? groups : groups.slice(0, 8)
                const hiddenGroups = groups.length - shownGroups.length
                return (
                  <div className="obs-plan-pills" aria-label="激活检索分组">
                    {shownGroups.map((g) => (
                      <span key={g.key} className={`obs-plan-pill${g.kind === 'entity' ? ' entity' : ''}`}>
                        {planGroupLabel(g)}
                      </span>
                    ))}
                    {hiddenGroups > 0 && (
                      <button
                        type="button"
                        className="obs-plan-more"
                        onClick={() => patchUI({ showAllPlanGroups: true })}
                      >
                        +{hiddenGroups} 个分组
                      </button>
                    )}
                    {active.showAllPlanGroups && groups.length > 8 && (
                      <button
                        type="button"
                        className="obs-plan-more"
                        onClick={() => patchUI({ showAllPlanGroups: false })}
                      >
                        收起
                      </button>
                    )}
                  </div>
                )
              })()}
            </div>
          )}
          {answerText && (
            <div className="obs-prose-block answer">
              <div className="obs-prose-head">
                <span className="obs-prose-label">输出答复</span>
                {longAnswer && (
                  <button
                    type="button"
                    className="obs-text-link obs-collapse-btn"
                    aria-expanded={active.answerExpanded}
                    onClick={() => patchUI({ answerExpanded: !active.answerExpanded })}
                  >
                    {active.answerExpanded ? (
                      <>收起长文 <ChevronUp size={13} /></>
                    ) : (
                      <>展开全文 <ChevronDown size={13} /></>
                    )}
                  </button>
                )}
              </div>
              <div className={`obs-prose-text obs-prose-markdown${longAnswer && !active.answerExpanded ? ' collapsed' : ''}`}>
                <Markdown text={answerText} />
              </div>
            </div>
          )}
        </div>
      )}

      {/* Linear 4.0 Causal Funnel & Memory Grounding Section */}
      <section className="obs-evidence-section stack-sm" aria-label="记忆与原文依据">
        {refs.length > 0 ? (
          <>
            <div className="obs-ev-header">
              <p className="obs-evidence-lead">
                <Database size={16} />
                <span>
                  {!isBulkUnnarrowed && directRefs.length > 0 ? (
                    <>
                      这次它翻了你 <strong>{refs.length}</strong> 条记忆和资料，真正用来回答的是这{' '}
                      <strong>{directRefs.length}</strong> 条：
                    </>
                  ) : directRefs.length > 0 && directRefs.length < refs.length ? (
                    <>
                      本轮装入 <strong>{refs.length}</strong> 条候选上下文，答复正文直接命中{' '}
                      <strong>{directRefs.length}</strong> 条核心依据：
                    </>
                  ) : (
                    <>
                      这次它向模型装入了 <strong>{refs.length}</strong> 条记忆与原文上下文作为参考：
                    </>
                  )}
                </span>
              </p>

              {activeUsageId && (
                <button
                  type="button"
                  className="obs-ev-replay-jump"
                  onClick={() => patchUI({ tab: 'replay', mobilePane: 'replay' })}
                >
                  <Film size={13} />
                  <span>慢镜头星图回放</span>
                </button>
              )}
            </div>

            {refs.length > 1 && (
              <div className="obs-ev-funnel" aria-label="依据漏斗统计">
                <span className="obs-ev-stage">
                  <span className="obs-ev-stage-k">召回装入</span>
                  <strong className="obs-mono">{refs.length}</strong>
                </span>
                <span className="obs-ev-arrow" aria-hidden>→</span>
                <span className="obs-ev-stage">
                  <span className="obs-ev-stage-k">关联原文</span>
                  <strong className="obs-mono">{sourceRefs.length}</strong>
                </span>
                <span className="obs-ev-arrow" aria-hidden>→</span>
                <span className={`obs-ev-stage${directRefs.length > 0 ? ' hit' : ''}`}>
                  <span className="obs-ev-stage-k">{isBulkUnnarrowed ? '正文命中' : '直接用到'}</span>
                  <strong className="obs-mono">{directRefs.length}</strong>
                </span>
              </div>
            )}

            <div className="obs-ev-toolbar">
              <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                <Chip on={active.refFilter === 'all'} onToggle={() => patchUI({ refFilter: 'all' })}>
                  全部（{refs.length}）
                </Chip>
                {showDirectChip && (
                  <Chip on={active.refFilter === 'direct'} onToggle={() => patchUI({ refFilter: 'direct' })}>
                    {isBulkUnnarrowed ? `★ 答复命中（${directRefs.length}）` : `真正用到（${directRefs.length}）`}
                  </Chip>
                )}
                {xRefs.length > 0 && xRefs.length < refs.length && (
                  <Chip on={active.refFilter === 'x'} onToggle={() => patchUI({ refFilter: 'x' })}>
                    𝕏 帖子（{xRefs.length}）
                  </Chip>
                )}
                {mailRefs.length > 0 && mailRefs.length < refs.length && (
                  <Chip on={active.refFilter === 'mail'} onToggle={() => patchUI({ refFilter: 'mail' })}>
                    邮件（{mailRefs.length}）
                  </Chip>
                )}
                <Chip on={active.refFilter === 'claim'} onToggle={() => patchUI({ refFilter: 'claim' })}>
                  记忆
                </Chip>
                <Chip on={active.refFilter === 'source'} onToggle={() => patchUI({ refFilter: 'source' })}>
                  原文{sourceRefs.length > 0 ? `（${sourceRefs.length}）` : ''}
                </Chip>
              </div>

              {refs.length > 4 && (
                <div className="obs-ev-search-wrap">
                  <Search size={13} className="obs-ev-search-icon" aria-hidden />
                  <input
                    type="search"
                    className="obs-ev-search"
                    aria-label="搜索本次依据"
                    value={active.evidenceQuery || ''}
                    onChange={(e) => patchUI({ evidenceQuery: e.target.value, showAllActiveRefs: true })}
                    placeholder="搜关键词、@账号、链接…"
                  />
                  {active.evidenceQuery && (
                    <button
                      type="button"
                      className="obs-ev-search-clear"
                      aria-label="清空依据搜索"
                      onClick={() => patchUI({ evidenceQuery: '' })}
                    >
                      <X size={12} />
                    </button>
                  )}
                </div>
              )}
            </div>

            <div className="obs-refs-list">
              {activeRefs.length === 0 && evidenceQuery ? (
                <div className="obs-meta-text" style={{ padding: '12px 4px' }}>
                  没有匹配「{active.evidenceQuery}」的依据条目。
                </div>
              ) : (
                (active.showAllActiveRefs || Boolean(evidenceQuery) ? activeRefs : activeRefs.slice(0, 12)).map((ref) => {
                  const isDirect = effectiveDirectSet.has(refKey(ref))
                  const isX = isXPostRef(ref)
                  const isMail = !isX && isMailRef(ref)
                  const source =
                    ref.kind === 'source'
                      ? { id: ref.id, version: ref.version }
                      : (ref.kind === 'chunk' || ref.kind === 'episode') && ref.sourceId
                        ? { id: ref.sourceId, version: ref.sourceVersion ?? 1 }
                        : null
                  return (
                    <div key={refKey(ref)} className={`obs-ref-row${isDirect ? ' direct' : ''}`}>
                      <div className="grow stack-sm" style={{ gap: 4, minWidth: 0 }}>
                        <div className="obs-ref-meta-line">
                          {isDirect && (
                            <span className="obs-direct-pill">
                              <Sparkles size={10} />
                              <span>直接用到</span>
                            </span>
                          )}
                          {isX && <span className="obs-channel-pill">𝕏</span>}
                          {isMail && <span className="obs-channel-pill">邮件</span>}
                          <span className="obs-row-meta">{refKindLabel(ref.kind)}</span>
                          <span className="obs-row-meta obs-mono">v{ref.version}</span>
                        </div>
                        <div className="obs-ref-body">{ref.text || '（无预览文本）'}</div>
                      </div>
                      <div className="obs-ref-action">
                        {source ? (
                          <button type="button" className="obs-action-link" onClick={() => setSourceRef(source)}>
                            <FileText size={13} /> <span>看原文</span>
                          </button>
                        ) : ref.kind === 'claim' ? (
                          <Link className="obs-action-link" to={`/library?m=${encodeURIComponent(ref.id)}`}>
                            <span>看记忆</span> <ArrowUpRight size={13} />
                          </Link>
                        ) : null}
                      </div>
                    </div>
                  )
                })
              )}

              {!evidenceQuery && activeRefs.length > 12 && (
                <button
                  type="button"
                  className="obs-text-link obs-expand-refs-btn"
                  onClick={() => patchUI({ showAllActiveRefs: !active.showAllActiveRefs })}
                >
                  {active.showAllActiveRefs ? '收起部分引用' : `展开其余 ${activeRefs.length - 12} 条上下文引用`}
                </button>
              )}

              {deletedRefs.length > 0 && deletedRefs.length <= 3 &&
                deletedRefs.map((ref) => (
                  <div key={refKey(ref)} className="obs-ref-row deleted">
                    <div className="grow">
                      <span className="obs-meta-text">
                        {refKindLabel(ref.kind)} · v{ref.version} · 已删除（仅保留当时引用编号）
                      </span>
                    </div>
                  </div>
                ))}

              {deletedRefs.length > 3 && (
                <div className="stack-sm">
                  <button
                    type="button"
                    className="obs-text-link"
                    aria-expanded={active.showDeletedRefs}
                    onClick={() => patchUI({ showDeletedRefs: !active.showDeletedRefs })}
                  >
                    {active.showDeletedRefs
                      ? `收起 ${deletedRefs.length} 条已删除引用`
                      : `另有 ${deletedRefs.length} 条已归档/已删除引用，点开查看`}
                  </button>
                  {active.showDeletedRefs && (
                    <div className="obs-refs-list">
                      {deletedRefs.slice(0, 20).map((ref) => (
                        <div key={refKey(ref)} className="obs-ref-row deleted">
                          <span className="obs-meta-text obs-mono">
                            {refKindLabel(ref.kind)} · {ref.id.slice(0, 8)} · v{ref.version} · 已删除
                          </span>
                        </div>
                      ))}
                    </div>
                  )}
                </div>
              )}
            </div>
          </>
        ) : (
          <p className="obs-meta-text" style={{ margin: 0 }}>
            本次调用未记录单独的记忆引用依据。
          </p>
        )}
      </section>

      {/* Workspace Writeback Actions + Inline Undo */}
      {((Array.isArray(trace.data?.actions) ? trace.data.actions.length : 0) > 0 ||
        (story?.events.some((e) => e.kind === 'action') ?? false)) && (
        <section className="obs-evidence-section stack-sm" aria-label="工作区落地改动">
          <h3 className="obs-sub-heading">工作区落地改动</h3>
          <div className="obs-refs-list">
            {(Array.isArray(trace.data?.actions) ? trace.data.actions : []).map((act) => (
              <div key={act.id} className="obs-ref-row">
                <div className="grow">
                  <div className="obs-ref-body">
                    <Tag tone={act.undoneAt ? 'warning' : 'success'}>{act.undoneAt ? '已撤销' : '已写入'}</Tag>{' '}
                    {act.summary || functionLabel(act.source)}
                  </div>
                  <div className="obs-row-meta">影响 {act.changes} 行</div>
                </div>
                <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
                  {act.itemIds.map((id) => {
                    const found = findThing(state, id)
                    return found ? (
                      <Link key={id} className="obs-action-link" to={`/t/${id}`}>
                        <span>{thingTitle(found)}</span>
                        <ArrowUpRight size={13} />
                      </Link>
                    ) : (
                      <span key={id} className="obs-meta-text">
                        原事项已删除（{id.slice(0, 6)}）
                      </span>
                    )
                  })}
                  {!act.undoneAt && !act.expiredAt && (
                    <Button
                      size="sm"
                      variant="quiet"
                      disabled={busyAction}
                      icon={<Undo2 size={13} />}
                      onClick={() => void handleUndo(act.id)}
                    >
                      撤销
                    </Button>
                  )}
                </div>
              </div>
            ))}
            {(!trace.data || !Array.isArray(trace.data.actions) || trace.data.actions.length === 0) &&
              story?.events
                .filter((e): e is ActivityEvent => e.kind === 'action')
                .map((ev) => {
                  const itemIds = [...new Set([...(ev.evidence.items ?? []), ...(ev.evidence.thing ? [ev.evidence.thing] : [])])]
                  return (
                    <div key={ev.eventId} className="obs-ref-row">
                      <div className="grow obs-ref-body">
                        <Tag tone={ev.outcome === 'undone' ? 'warning' : 'success'}>
                          {ev.outcome === 'undone' ? '已撤销' : '已执行'}
                        </Tag>{' '}
                        {ev.summary || functionLabel(ev.function)}
                      </div>
                      <div className="row" style={{ gap: 8 }}>
                        {itemIds.map((id) => {
                          const found = findThing(state, id)
                          return found ? (
                            <Link key={id} className="obs-action-link" to={`/t/${id}`}>
                              <span>{thingTitle(found)}</span>
                              <ArrowUpRight size={13} />
                            </Link>
                          ) : (
                            <span key={id} className="obs-meta-text">
                              原事项已删除（{id.slice(0, 6)}）
                            </span>
                          )
                        })}
                        {canOfferUndo(ev) && (
                          <Button
                            size="sm"
                            variant="quiet"
                            disabled={busyAction}
                            icon={<Undo2 size={13} />}
                            onClick={() => void handleUndo(ev.eventId)}
                          >
                            撤销
                          </Button>
                        )}
                      </div>
                    </div>
                  )
                })}
          </div>
        </section>
      )}

      {/* Multi-turn Tool Investigation Rounds */}
      {toolRounds.length > 0 && (
        <section className="obs-evidence-section stack-sm" aria-label="多轮思考与工具查证">
          <h3 className="obs-sub-heading">
            多轮思考与团队查证（{toolRounds.length} 轮 · {toolTraces.length} 步）
          </h3>
          <div className="obs-refs-list">
            {toolRounds.map((grp) => (
              <div key={grp.round} className="obs-round-block">
                <div className="obs-row-meta" style={{ marginBottom: 6 }}>
                  <strong>第 {grp.round} 轮</strong> · {grp.steps.length} 步
                  {grp.totalMs > 0 ? ` · ${formatDurationMs(grp.totalMs)}` : ''}
                  {grp.errorCount > 0 ? ` · ${grp.errorCount} 步异常` : grp.hitCount > 0 ? ` · 命中 ${grp.hitCount} 条` : ''}
                </div>
                {grp.steps.map((st, idx) => {
                  const kindMeta = toolKindInfo(st.tool)
                  return (
                    <div key={`${grp.round}-${idx}-${st.tool}`} className={`obs-tool-step${st.error ? ' error' : ''}`}>
                      <div className={`obs-tool-line${st.error ? ' error' : ''}`}>
                        <span className={`obs-tool-kind-tag ${kindMeta.kind}`} title={kindMeta.hint}>
                          {kindMeta.badge}
                        </span>
                        <strong>{traceRoleLabel(st.role) || '团队'}</strong>
                        <span>{toolActionLabel(st.tool)}</span>
                        {st.query && <code className="obs-inline-code">{st.query}</code>}
                        <span className="grow obs-meta-text">
                          {st.error
                            ? `${toolErrorLabel(st.error)}（${st.error}）`
                            : st.summary || (st.count ? `返回 ${st.count} 条` : '已完成')}
                        </span>
                        {st.durationMs ? <span className="obs-mono obs-meta-text">{formatDurationMs(st.durationMs)}</span> : null}
                      </div>
                      {st.reason?.trim() ? (
                        <div className="obs-tool-reason">
                          <span className="obs-tool-reason-label">原因备注</span>
                          <span>{st.reason.trim()}</span>
                        </div>
                      ) : st.summary !== '跳过重复查询' ? (
                        <div className="obs-tool-reason missing">
                          <span className="obs-tool-reason-label">原因备注</span>
                          <span>模型未填写原因</span>
                        </div>
                      ) : null}
                      {st.error && st.errorDetail && (
                        <div className="obs-tool-error-detail obs-mono">
                          具体报错：{st.errorDetail}
                        </div>
                      )}
                    </div>
                  )
                })}
              </div>
            ))}
          </div>
        </section>
      )}

      {/* Order Routing & Itemized Cache Cost Receipt */}
      {story?.order && (
        <section className="obs-order-receipt-grid" aria-label="路由经过与费用明细">
          <div className="obs-prose-block">
            <div className="obs-prose-label">路由与团队经过</div>
            <div className="stack-sm" style={{ gap: 8 }}>
              {story.order.hops.map((hop, idx) => (
                <div key={idx} className="stack-sm" style={{ gap: 2 }}>
                  <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
                    <RoleBadge role={hop.role} compact />
                    <strong>{hop.label}</strong>
                    {hop.routingTier && (
                      <span className="obs-meta-text">
                        {hop.routingTier}
                        {hop.routingSticky ? ' · 缓存粘性' : ''}
                      </span>
                    )}
                    {hop.toolCalls && hop.toolCalls > 0 ? (
                      <span className="obs-meta-text">
                        多轮 {hop.toolRounds || 1} 轮 · {hop.toolCalls} 步
                      </span>
                    ) : null}
                  </div>
                  {hop.routingReason && <div className="obs-meta-text">路由决策：{hop.routingReason}</div>}
                </div>
              ))}
            </div>
          </div>

          <div className="obs-prose-block" aria-label="费用与缓存明细">
            <div className="obs-prose-label">费用与缓存明细</div>
            <div className="obs-receipt-row">
              <span>调用 / 总输入</span>
              <span className="obs-mono">
                {story.order.receipt.calls} 次 · {formatTokens(story.order.receipt.totalInputTokens)}（缓存{' '}
                {formatHitPct(story.order.receipt.cacheHitRatePct)}）
              </span>
            </div>
            <div className="obs-receipt-row">
              <span>未缓存原价</span>
              <span className="obs-mono">{formatUSD(story.order.receipt.grossCost)}</span>
            </div>
            <div className="obs-receipt-row saved">
              <span>Prompt 缓存减免</span>
              <span className="obs-mono">-{formatUSD(story.order.receipt.cacheSavings)}</span>
            </div>
            <div className="obs-receipt-row total">
              <span>本次实付</span>
              <span className="obs-mono">{formatUSD(story.order.receipt.netCost)}</span>
            </div>
          </div>
        </section>
      )}

      {/* Technical Metadata Footer */}
      {(inv || payload.data || execIdToTrace) && (
        <div className="obs-meta-footer">
          {inv?.promptName || payload.data?.promptName ? (
            <span>模板 <code>{inv?.promptName || payload.data?.promptName}</code></span>
          ) : null}
          {inv?.schemaName || payload.data?.schemaName ? (
            <span>Schema <code>{inv?.schemaName || payload.data?.schemaName}</code></span>
          ) : null}
          {inv?.accountingState || payload.data?.accountingState ? (
            <span>记账 {accountingLabel(inv?.accountingState || payload.data?.accountingState || '')}</span>
          ) : null}
          {cachePrefixBytes > 0 && <span>缓存前缀 {formatBytes(cachePrefixBytes)}</span>}
          {story?.at && <span>{formatTimestamp(story.at, tz)}</span>}
          {inv && Array.isArray(inv.gaps) && inv.gaps.length > 0 && (
            <span className="obs-warn-text">缺口：{inv.gaps.map((g) => gapLabel(g)).join('；')}</span>
          )}
          {execIdToTrace && onTraceExec && (
            <button type="button" className="obs-action-link" onClick={() => onTraceExec(execIdToTrace)}>
              <GitBranch size={13} />
              <span>追踪同次执行</span>
            </button>
          )}
        </div>
      )}
    </div>
  )
}
