import { AlertTriangle, CheckCheck, RotateCw, X } from 'lucide-react'
import { Button } from '../ui'
import type { Job } from '../../domain/types'

export function FailedJobsBanner({
  failedJobs, busyJobId, batchBusy,
  handleRetryJob, handleDismissJob, handleRetryAllFailed, handleDismissAllFailed,
}: {
  failedJobs: Job[]
  busyJobId: string | null
  batchBusy: 'retry' | 'dismiss' | null
  handleRetryJob: (jobId: string) => Promise<void>
  handleDismissJob: (jobId: string) => Promise<void>
  handleRetryAllFailed: () => Promise<void>
  handleDismissAllFailed: () => Promise<void>
}) {
  return (
    <section className="obs-alert-banner" role="alert" aria-label="后台失败任务提醒">
      <div className="obs-alert-banner-head">
        <div className="row" style={{ gap: 8 }}>
          <AlertTriangle size={16} />
          <strong>后台有 {failedJobs.length} 项任务卡住了</strong>
        </div>
        {failedJobs.length > 1 && (
          <div className="row" style={{ gap: 8 }}>
            <Button
              size="sm"
              disabled={batchBusy !== null || busyJobId !== null}
              icon={<RotateCw size={13} className={batchBusy === 'retry' ? 'obs-spin' : undefined} />}
              onClick={() => void handleRetryAllFailed()}
            >
              {batchBusy === 'retry' ? '重试中…' : '全部重试'}
            </Button>
            <Button
              size="sm"
              variant="quiet"
              disabled={batchBusy !== null || busyJobId !== null}
              icon={<CheckCheck size={13} />}
              onClick={() => void handleDismissAllFailed()}
            >
              全部忽略
            </Button>
          </div>
        )}
      </div>
      <div className="obs-alert-list">
        {failedJobs.map((job) => (
          <div key={job.id} className="obs-alert-row">
            <div className="grow" style={{ minWidth: 0 }}>
              <div className="obs-alert-title">{job.title}</div>
              <div className="obs-alert-sub">
                {(job.stage || job.errorCode) && <span className="obs-mono">[{[job.stage, job.errorCode].filter(Boolean).join(' · ')}] </span>}
                {job.detail || job.errorDetail}
                {job.recovery ? ` · ${job.recovery}` : ''}
              </div>
            </div>
            <div className="row" style={{ gap: 8, flexShrink: 0 }}>
              <Button
                size="sm"
                variant="primary"
                disabled={busyJobId === job.id || batchBusy !== null}
                icon={<RotateCw size={13} />}
                onClick={() => void handleRetryJob(job.id)}
              >
                {busyJobId === job.id ? '重试中…' : '重新运行'}
              </Button>
              <Button
                size="sm"
                variant="quiet"
                disabled={busyJobId === job.id || batchBusy !== null}
                icon={<X size={13} />}
                onClick={() => void handleDismissJob(job.id)}
              >
                忽略报错
              </Button>
            </div>
          </div>
        ))}
      </div>
    </section>
  )
}
