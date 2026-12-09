import { useState } from 'react'
import { Link } from 'react-router'
import { ArrowUpRight, CheckCheck, RotateCw, X } from 'lucide-react'
import { jobStatusLabel, sourceStatusLabel, triggerLabel } from '../../domain/labels'
import { connectorLabel, coverageGapLabel, functionLabel, importBatchStateLabel, reasonLabel } from '../../domain/observe'
import { formatAgo, formatWhen } from '../../domain/time'
import { useStore } from '../../store/context'
import { useBackgroundHealth, useInputCoverage } from '../../store/observe'
import { useToast } from '../../store/toast'
import { SourceSheet } from '../SourceSheet'
import { Button, Empty, Fold, Progress, Sheet, Spinner, Tag } from '../ui'

const jobRank = { failed: 0, running: 1, waiting: 2, queued: 3, done: 4 } as const
const DONE_PAGE_SIZE = 20
const CONNECTOR_COLORS = [
  'var(--chart-1)',
  'var(--chart-2)',
  'var(--chart-3)',
  'var(--chart-4)',
  'var(--chart-5)',
  'var(--chart-6)',
] as const

export function ObserveBackgroundTab() {
  const { state, dispatch } = useStore()
  const toast = useToast()
  const tz = state.settings.timezone ?? 'UTC'
  const health = useBackgroundHealth(true)
  const coverage = useInputCoverage(true)
  const [doneShown, setDoneShown] = useState(0)
  const [showIdleStages, setShowIdleStages] = useState(false)
  const [sourceId, setSourceId] = useState<string | null>(null)
  const [retryingId, setRetryingId] = useState<string | null>(null)
  const [dismissingId, setDismissingId] = useState<string | null>(null)
  const [retryingAll, setRetryingAll] = useState(false)
  const [dismissingAll, setDismissingAll] = useState(false)

  const finishedJobs = state.jobs.filter((j) => j.status === 'done')
  const finishedCount = finishedJobs.length
  const failedJobs = state.jobs.filter((j) => j.status === 'failed')
  const failedCount = failedJobs.length
  const runningCount = state.jobs.filter((j) => j.status === 'running' || j.status === 'queued' || j.status === 'waiting').length
  const activeJobs = state.jobs.filter((j) => j.status !== 'done').sort((a, b) => jobRank[a.status] - jobRank[b.status])
  const visibleDoneJobs = doneShown > 0 ? finishedJobs.slice(0, doneShown) : []
  const jobs = [...activeJobs, ...visibleDoneJobs]
  const remainingDone = finishedCount - visibleDoneJobs.length
  const attentionSources = state.sources.filter((s) => s.status === 'failed' || s.status === 'syncing' || s.status === 'unverified')

  const totalDeferred = health.data?.stages.reduce((sum, s) => sum + s.deferred, 0) ?? 0
  const totalStageFailures = health.data?.stages.reduce((sum, s) => sum + s.failure, 0) ?? 0
  const totalOverflow = health.data?.overflow.reduce((sum, o) => sum + o.count, 0) ?? 0

  const sortedStages = [...(health.data?.stages ?? [])].sort(
    (a, b) => (b.failure - a.failure) || (b.deferred - a.deferred) || (b.calls - a.calls) || (b.success - a.success),
  )
  const activeStages = sortedStages.filter((s) => s.failure > 0 || s.deferred > 0 || s.calls > 0 || s.success > 0 || s.overflow > 0)
  const idleStages = sortedStages.filter((s) => s.failure === 0 && s.deferred === 0 && s.calls === 0 && s.success === 0 && s.overflow === 0)
  const stagesToRender = activeStages.length > 0 ? (showIdleStages ? [...activeStages, ...idleStages] : activeStages) : sortedStages

  const handleRetry = async (jobId: string) => {
    setRetryingId(jobId)
    await dispatch({ type: 'retryJob', id: jobId })
    setRetryingId(null)
    health.reload()
    coverage.reload()
  }

  const handleDismiss = async (jobId: string) => {
    setDismissingId(jobId)
    const ok = await dispatch({ type: 'dismissJob', id: jobId })
    setDismissingId(null)
    if (ok) toast.show('已忽略该条报错，原资料已保留')
    health.reload()
    coverage.reload()
  }

  const handleRetryAll = async () => {
    setRetryingAll(true)
    for (const j of failedJobs) {
      await dispatch({ type: 'retryJob', id: j.id })
    }
    setRetryingAll(false)
    toast.show(`已将 ${failedJobs.length} 项失败任务重新排队`)
    health.reload()
    coverage.reload()
  }

  const handleDismissAll = async () => {
    setDismissingAll(true)
    let cleared = 0
    for (const j of failedJobs) {
      if (await dispatch({ type: 'dismissJob', id: j.id })) cleared++
    }
    setDismissingAll(false)
    if (cleared > 0) toast.show(`已忽略 ${cleared} 项历史报错，所有原资料保持完好`)
    health.reload()
    coverage.reload()
  }

  return (
    <div className="stack">
      <div className="obs-toolbar">
        <span className="small muted">最近 1 小时各后台阶段执行情况与队列恢复；延后等待、正常预算裁剪与真实失败分开显示。</span>
        <Button
          size="sm"
          variant="quiet"
          disabled={health.phase === 'loading' || coverage.phase === 'loading'}
          icon={<RotateCw size={13} className={health.phase === 'loading' || coverage.phase === 'loading' ? 'obs-spin' : undefined} />}
          onClick={() => {
            health.reload()
            coverage.reload()
          }}
        >
          {health.phase === 'loading' ? '刷新中…' : '刷新健康状态'}
        </Button>
      </div>

      <div className="obs-overview" role="group" aria-label="后台状态概览">
        <div className={`obs-tile${failedCount > 0 ? ' danger' : ''}`}>
          <span className="k">队列失败任务</span>
          <span className="v">{failedCount} 项</span>
          <span className="d">{failedCount > 0 ? '可在下方原地重试' : '当前没有卡住的任务'}</span>
        </div>
        <div className="obs-tile">
          <span className="k">进行 / 排队中</span>
          <span className="v">{runningCount} 项</span>
          <span className="d">已完成 {finishedCount} 项</span>
        </div>
        <div className={`obs-tile${totalDeferred > 0 ? ' warn' : ''}`}>
          <span className="k">近 1 小时延后等待</span>
          <span className="v">{totalDeferred} 次</span>
          <span className="d">受小时限额或日预算保护</span>
        </div>
        <div className={`obs-tile${totalStageFailures > 0 ? ' danger' : ''}`}>
          <span className="k">近 1 小时阶段失败</span>
          <span className="v">{totalStageFailures} 次</span>
          <span className="d">
            {totalOverflow > 0
              ? `另有 ${totalOverflow.toLocaleString('zh-CN')} 次正常预算裁剪`
              : state.organize
                ? `整理进度 ${state.organize.done}/${state.organize.total}`
                : '按阶段限流运行'}
          </span>
        </div>
      </div>

      {health.phase === 'failed' && (
        <div className="obs-problem" role="alert">
          <span>{health.problem}</span>
          <Button size="sm" onClick={health.reload}>
            重试
          </Button>
        </div>
      )}

      <Sheet
        title={<h3>后台在做的事</h3>}
        aside={
          failedCount > 0 ? (
            <div className="row" style={{ gap: 6 }}>
              {failedCount > 1 && (
                <Button
                  size="sm"
                  disabled={retryingAll || dismissingAll || retryingId !== null || dismissingId !== null}
                  icon={<RotateCw size={13} className={retryingAll ? 'obs-spin' : undefined} />}
                  onClick={() => void handleRetryAll()}
                >
                  {retryingAll ? '正在全部重试…' : `全部重试（${failedCount}）`}
                </Button>
              )}
              <Button
                size="sm"
                variant="quiet"
                disabled={retryingAll || dismissingAll || retryingId !== null || dismissingId !== null}
                icon={<CheckCheck size={13} />}
                onClick={() => void handleDismissAll()}
              >
                {dismissingAll ? '正在忽略…' : failedCount > 1 ? `全部忽略（${failedCount}）` : '忽略报错'}
              </Button>
            </div>
          ) : (
            <span className="tiny muted">和你的待办分开；失败任务可原地重试或忽略</span>
          )
        }
      >
        {jobs.length === 0 ? (
          <Empty>现在没有在做或卡住的后台任务。</Empty>
        ) : (
          <div className="list">
            {jobs.map((job) => (
              <div key={job.id} className="item">
                <div className="grow stack-sm" style={{ gap: 4 }}>
                  <div className="spread">
                    <span className="item-title">{job.title}</span>
                    <Tag tone={jobStatusLabel[job.status].tone}>{jobStatusLabel[job.status].text}</Tag>
                  </div>
                  <div className="meta" style={{ marginTop: 0 }}>
                    <span>{triggerLabel[job.trigger]}</span>
                    <span>{job.detail}</span>
                    {job.nextRunAt && job.status !== 'done' && <span>下次：{formatWhen(job.nextRunAt, tz)}</span>}
                  </div>
                  {job.status === 'running' && job.progress !== undefined && <Progress value={job.progress} />}
                  {job.status === 'failed' && (
                    <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                      {job.recovery && <span className="small">建议：{job.recovery}</span>}
                      <Button
                        size="sm"
                        disabled={retryingId === job.id || dismissingId === job.id}
                        icon={<RotateCw size={13} />}
                        onClick={() => void handleRetry(job.id)}
                      >
                        {retryingId === job.id ? '正在重试…' : '重试'}
                      </Button>
                      <Button
                        size="sm"
                        variant="quiet"
                        disabled={retryingId === job.id || dismissingId === job.id}
                        icon={<X size={13} />}
                        onClick={() => void handleDismiss(job.id)}
                      >
                        {dismissingId === job.id ? '忽略中…' : '忽略报错'}
                      </Button>
                    </div>
                  )}
                </div>
              </div>
            ))}
          </div>
        )}
        {finishedCount > 0 && (
          <div className="obs-done-controls row">
            {doneShown === 0 ? (
              <button
                type="button"
                className="fact add"
                aria-expanded={false}
                onClick={() => setDoneShown(DONE_PAGE_SIZE)}
              >
                已完成 {finishedCount} 项，点开看
              </button>
            ) : (
              <>
                {remainingDone > 0 && (
                  <button
                    type="button"
                    className="fact add"
                    onClick={() => setDoneShown((n) => n + DONE_PAGE_SIZE)}
                  >
                    再看 {Math.min(DONE_PAGE_SIZE, remainingDone)} 项（还剩 {remainingDone} 项）
                  </button>
                )}
                <button
                  type="button"
                  className="fact"
                  aria-expanded={true}
                  onClick={() => setDoneShown(0)}
                >
                  收起已完成的
                </button>
              </>
            )}
          </div>
        )}
      </Sheet>

      <Sheet title={<h3>受限阶段每小时健康（近 1 小时）</h3>} aside={<span className="tiny muted">成功、延后等待与失败分开统计</span>}>
        {health.phase === 'loading' && !health.data && (
          <div className="sheet-pad">
            <p className="row muted">
              <Spinner /> 正在读取阶段健康…
            </p>
          </div>
        )}
        {health.data && health.data.stages.length === 0 && <Empty>暂无已登记的受限后台阶段。</Empty>}
        {health.data && stagesToRender.length > 0 && (
          <div className="list">
            {stagesToRender.map((s) => {
              const deferredEntries = Object.entries(s.deferredBy ?? {})
              const ratio = s.hourlyBudget > 0 ? Math.min(1, s.calls / s.hourlyBudget) : 0
              return (
                <div key={s.stage} className="item">
                  <div className="grow obs-stage-row">
                    <div className="spread">
                      <span className="item-title">
                        {functionLabel(s.stage)}
                        <span className="obs-mono muted aside">{s.stage}</span>
                      </span>
                      <div className="obs-stage-nums">
                        <Tag tone={s.success > 0 ? 'success' : 'neutral'}>成功 {s.success}</Tag>
                        <Tag tone={s.deferred > 0 ? 'warning' : 'neutral'}>延后等待 {s.deferred}</Tag>
                        <Tag tone={s.failure > 0 ? 'danger' : 'neutral'}>失败 {s.failure}</Tag>
                        {s.overflow > 0 && <Tag tone="neutral">预算裁剪 {s.overflow}</Tag>}
                      </div>
                    </div>
                    <div className={`obs-stage-budget${ratio >= 0.95 ? ' danger' : ratio >= 0.7 ? ' warn' : ''}`}>
                      <span>
                        小时调用 {s.calls} / {s.hourlyBudget}
                      </span>
                      <Progress value={ratio} />
                      <span className="obs-share-pill">{Math.round(ratio * 100)}%</span>
                    </div>
                    {deferredEntries.length > 0 && (
                      <div className="small muted">
                        延后原因：{deferredEntries.map(([r, n]) => `${reasonLabel(r)}（${n}）`).join('、')}
                      </div>
                    )}
                    {s.lastFailure && <div className="small warn-text">近 1 小时最近失败：{reasonLabel(s.lastFailure)}</div>}
                    {(s.withdrawn.deadlines > 0 || s.withdrawn.requirements > 0) && (
                      <div className="tiny muted">
                        重整理撤回：期限 {s.withdrawn.deadlines} · 助手要求 {s.withdrawn.requirements}
                      </div>
                    )}
                  </div>
                </div>
              )
            })}
          </div>
        )}
        {activeStages.length > 0 && idleStages.length > 0 && (
          <div className="obs-done-controls row">
            <button
              type="button"
              className="fact"
              aria-expanded={showIdleStages}
              onClick={() => setShowIdleStages((v) => !v)}
            >
              {showIdleStages ? '收起空闲阶段' : `其余 ${idleStages.length} 个阶段近 1 小时无调用`}
            </button>
          </div>
        )}
      </Sheet>

      {health.data && health.data.overflow.length > 0 && (
        <Sheet>
          <Fold title="近 1 小时预算与上下文裁剪记录" summary={`${totalOverflow.toLocaleString('zh-CN')} 次（正常上下文配额保护，非异常）`}>
            <ul className="obs-gaps">
              {health.data.overflow.map((o, i) => (
                <li key={`${o.stage}:${o.reason}:${i}`}>
                  {functionLabel(o.stage)}：{reasonLabel(o.reason)}（× {o.count.toLocaleString('zh-CN')}）
                </li>
              ))}
            </ul>
          </Fold>
        </Sheet>
      )}

      {coverage.data && typeof coverage.data.sourcesTotal === 'number' && (
        <Sheet
          title={<h3>输入覆盖度与缺口</h3>}
          aside={
            <Link className="obs-link-pill" to="/library?tab=sources">
              全部来源（{(coverage.data.sourcesTotal ?? 0).toLocaleString('zh-CN')}）
              <ArrowUpRight size={12} />
            </Link>
          }
        >
          <div className="sheet-pad stack-sm">
            <div className="meta" style={{ marginTop: 0 }}>
              <span>有效来源：{(coverage.data.sourcesTotal ?? 0).toLocaleString('zh-CN')} 条</span>
              <span>含附件：{(coverage.data.attachmentsTotal ?? 0).toLocaleString('zh-CN')} 个</span>
              {(coverage.data.redactedAttachments ?? 0) > 0 && (
                <Tag tone="warning">已移除原附件 {coverage.data.redactedAttachments} 个</Tag>
              )}
              {(coverage.data.sourceJobsQueued ?? 0) > 0 && (
                <Tag tone="info">待处理来源任务 {coverage.data.sourceJobsQueued} 项</Tag>
              )}
              {(coverage.data.sourceJobsFailed ?? 0) > 0 && (
                <Tag tone="danger">来源异常 {coverage.data.sourceJobsFailed} 项</Tag>
              )}
            </div>
            {(coverage.data.connectors ?? []).length > 0 && (() => {
              const connectors = coverage.data.connectors ?? []
              const sumTotal = Math.max(
                coverage.data.sourcesTotal ?? 0,
                connectors.reduce((acc, c) => acc + (c.total ?? 0), 0),
                1,
              )
              return (
                <>
                  <div className="obs-mix-bar" role="img" aria-label="各渠道输入来源占比">
                    {connectors.slice(0, 8).map((c, idx) => {
                      const pct = ((c.total ?? 0) / sumTotal) * 100
                      if (pct <= 0) return null
                      return (
                        <span
                          key={c.connector}
                          className="obs-mix-seg"
                          style={{ width: `${Math.max(2, pct)}%`, background: CONNECTOR_COLORS[idx % CONNECTOR_COLORS.length] }}
                          title={`${connectorLabel(c.connector)}：${(c.total ?? 0).toLocaleString('zh-CN')} 条（${Math.round(pct)}%）`}
                        />
                      )
                    })}
                  </div>
                  <div className="obs-cov-grid">
                    {connectors.map((c, idx) => {
                      const share = Math.round(((c.total ?? 0) / sumTotal) * 100)
                      const color = CONNECTOR_COLORS[idx % CONNECTOR_COLORS.length]
                      return (
                        <div key={c.connector} className="obs-cov-cell">
                          <div className="obs-cov-head">
                            <span className="obs-cov-name">
                              <i className="obs-legend-dot" style={{ background: color }} />
                              {connectorLabel(c.connector)}
                            </span>
                            <span className="obs-share-pill">{share}%</span>
                          </div>
                          <span className="obs-cov-num">{(c.total ?? 0).toLocaleString('zh-CN')} 条</span>
                          <span className="tiny muted">
                            {(c.attachments ?? 0) > 0 ? `附件 ${c.attachments} · ` : ''}
                            最近 {formatAgo(c.latestAt, tz)}
                          </span>
                        </div>
                      )
                    })}
                  </div>
                </>
              )
            })()}
            {(coverage.data.importBatches ?? []).length > 0 && (
              <div className="stack-sm">
                <div className="tiny muted">历史导入批次</div>
                {(coverage.data.importBatches ?? []).map((b) => {
                  const st = importBatchStateLabel[b.state] ?? { text: b.state, tone: 'neutral' as const }
                  const total = Math.max(b.total ?? 0, (b.stored ?? 0) + (b.leftOut ?? 0), 1)
                  const storedPct = Math.min(100, Math.round(((b.stored ?? 0) / total) * 100))
                  const leftOutPct = Math.min(100 - storedPct, Math.round(((b.leftOut ?? 0) / total) * 100))
                  return (
                    <div key={b.id} className="obs-ref-card">
                      <div className="grow stack-sm" style={{ gap: 5 }}>
                        <div className="row" style={{ gap: 6 }}>
                          <span className="item-title">{b.name}</span>
                          <Tag tone={st.tone}>{st.text}</Tag>
                          {(b.leftOut ?? 0) > 0 && <Tag tone="warning">未导入 {b.leftOut} 条</Tag>}
                        </div>
                        <div className="obs-mix-bar" aria-hidden="true">
                          {storedPct > 0 && (
                            <span className="obs-mix-seg" style={{ width: `${storedPct}%`, background: 'var(--chart-3)' }} />
                          )}
                          {leftOutPct > 0 && (
                            <span className="obs-mix-seg" style={{ width: `${Math.max(3, leftOutPct)}%`, background: 'var(--chart-4)' }} />
                          )}
                        </div>
                        <div className="tiny muted">
                          已存 {(b.stored ?? 0).toLocaleString('zh-CN')} / 总计 {(b.total ?? 0).toLocaleString('zh-CN')}（{storedPct}%）
                          {b.errorCode ? ` · ${reasonLabel(b.errorCode)}` : ''}
                        </div>
                      </div>
                      <span className="obs-event-time">{formatAgo(b.updatedAt, tz)}</span>
                    </div>
                  )
                })}
              </div>
            )}
            {(coverage.data.gaps ?? []).length > 0 && (
              <Fold title="覆盖缺口明细" summary={`${(coverage.data.gaps ?? []).length} 条可查看原文`}>
                <div className="stack-sm" style={{ marginTop: 8 }}>
                  {(coverage.data.gaps ?? []).map((g, i) => (
                    <div key={`${g.sourceId}:${g.reason}:${i}`} className="obs-ref-card">
                      <div className="grow stack-sm" style={{ gap: 2 }}>
                        <div className="row" style={{ gap: 6 }}>
                          <Tag tone={g.reason === 'attachment_redacted' ? 'warning' : 'danger'}>
                            {coverageGapLabel(g.reason, g.errorCode)}
                          </Tag>
                          <span className="tiny muted">{connectorLabel(g.connector)}</span>
                        </div>
                        <div className="obs-ref-text">{g.title || g.sourceId.slice(0, 8)}</div>
                      </div>
                      <div className="row" style={{ gap: 6, flexShrink: 0 }}>
                        {g.jobId && (
                          <>
                            <Button
                              size="sm"
                              disabled={retryingId === g.jobId || dismissingId === g.jobId}
                              icon={<RotateCw size={12} />}
                              onClick={() => void handleRetry(g.jobId!)}
                            >
                              重试
                            </Button>
                            <Button
                              size="sm"
                              variant="quiet"
                              disabled={retryingId === g.jobId || dismissingId === g.jobId}
                              icon={<X size={12} />}
                              onClick={() => void handleDismiss(g.jobId!)}
                            >
                              忽略
                            </Button>
                          </>
                        )}
                        <Button size="sm" variant="quiet" onClick={() => setSourceId(g.sourceId)}>
                          查看原文
                        </Button>
                      </div>
                    </div>
                  ))}
                </div>
              </Fold>
            )}
          </div>
        </Sheet>
      )}

      {attentionSources.length > 0 && (
        <Sheet
          title={<h3>需要留意的输入来源</h3>}
          aside={
            <Link className="obs-link-pill" to="/library?tab=sources">
              全部来源
              <ArrowUpRight size={12} />
            </Link>
          }
        >
          <div className="list">
            {attentionSources.map((src) => (
              <div key={src.id} className="item">
                <div className="grow stack-sm" style={{ gap: 2 }}>
                  <div className="spread">
                    <span className="item-title">{src.name}</span>
                    <Tag tone={sourceStatusLabel[src.status].tone}>{sourceStatusLabel[src.status].text}</Tag>
                  </div>
                  {src.note && <div className="small muted">{src.note}</div>}
                  <div className="meta" style={{ marginTop: 0 }}>
                    {!src.single && <span>{src.itemCount} 条</span>}
                    {src.lastSyncAt && <span>更新于 {formatAgo(src.lastSyncAt, tz)}</span>}
                  </div>
                </div>
                {src.single ? (
                  <Button size="sm" variant="quiet" onClick={() => setSourceId(src.id)}>
                    查看原文
                  </Button>
                ) : (
                  <Link className="btn btn-quiet btn-sm" to="/library?tab=sources">
                    去来源列表
                  </Link>
                )}
              </div>
            ))}
          </div>
        </Sheet>
      )}

      {sourceId && <SourceSheet id={sourceId} onClose={() => setSourceId(null)} />}
    </div>
  )
}
