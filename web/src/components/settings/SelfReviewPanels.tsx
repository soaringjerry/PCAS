import { useEffect, useState } from 'react'
import type { SelfSettings } from '../../domain/self'
import { api } from '../../store/api'
import { selfPath, useCuriosityStatus, useDreamStatus, useSelfAction } from '../../store/self'
import { useToast } from '../../store/toast'
import { SelfSource } from '../SelfHomeStrip'
import { Button, Field, Sheet, Switch, Tag } from '../ui'

interface Controls {
  settings: SelfSettings
  busy: boolean
  save: (patch: Partial<SelfSettings>) => Promise<void>
  refresh: () => void
}

const runLabels: Record<string, string> = {
  queued: '排队中',
  leased: '进行中',
  running: '进行中',
  done: '已完成',
  failed: '失败',
  blocked: '已暂停',
  skipped: '已跳过',
  budget_exhausted: '额度已用完',
}

// Manual runs can be queued. Refresh immediately and check for completion
// for a short period without leaving background polling on the settings page.
function useManualRun(path: string, reload: () => void, refresh: () => void) {
  const [request, setRequest] = useState(0)
  const { busy, run } = useSelfAction()
  const toast = useToast()
  useEffect(() => {
    if (!request) return
    const timers = [3000, 10000, 30000].map((delay) => window.setTimeout(() => {
      reload()
      refresh()
    }, delay))
    return () => timers.forEach((timer) => window.clearTimeout(timer))
  }, [request, reload, refresh])
  return {
    busy,
    start: (body: { topic?: string } = {}) => run(async () => {
      const result = await api<{ queued: number }>(selfPath + path, body)
      if (result?.queued === 0) {
        reload()
        toast.show('本次没有新增任务，请查看最近记录。')
        return
      }
      setRequest((n) => n + 1)
      reload()
      refresh()
      toast.show('请求已提交，可刷新查看最新进展。')
    }),
  }
}

export function DreamPanel({ settings, busy, save, refresh }: Controls) {
  const dream = useDreamStatus()
  const manual = useManualRun('/dream/run', dream.refresh, refresh)
  const feedback = useSelfAction()
  const review = dream.status?.latestReview ?? dream.status?.reviews?.[0] ?? dream.status
  return (
    <section className="section stack-sm">
      <div className="spread companion-row">
        <h2 className="section-title">夜间做梦复盘</h2>
        <Switch label="夜间做梦复盘" checked={settings.dreamEnabled} disabled={busy} onChange={(dreamEnabled) => save({ dreamEnabled })} />
      </div>
      <Sheet>
        <label className="setting">
          <span className="setting-text">每天复盘时间（工作区时区）</span>
          <select className="input companion-select" aria-label="复盘时间" value={settings.dreamHour} disabled={busy}
            onChange={(e) => save({ dreamHour: Number(e.target.value) })}>
            {Array.from({ length: 24 }, (_, h) => <option key={h} value={h}>{String(h).padStart(2, '0')}:00</option>)}
          </select>
        </label>
        <div className="setting">
          <div className="setting-text stack-sm" aria-live="polite">
            {review?.status ? <>
              <div className="row">{review.reviewDate} <Tag>{runLabels[review.status]}</Tag></div>
              <div className="small muted">日记 {review.diaryCount ?? review.selfClaimIds?.length ?? '—'} 条 · 矛盾 {review.contradictionCount ?? '—'} 处</div>
              {dream.status?.dailySummary && <p>{dream.status.dailySummary}</p>}
              {review.errorCode && <span className="small warn-text">{review.errorCode}</span>}
            </> : dream.status ? '暂无复盘记录' : '暂未取得复盘状态'}
          </div>
          <div className="row">
            <Button size="sm" variant="quiet" onClick={dream.refresh}>刷新复盘</Button>
            <Button size="sm" disabled={busy || manual.busy || review?.status === 'running'} onClick={() => manual.start()}>现在跑一次复盘</Button>
          </div>
        </div>
        {dream.questions.map((question) => (
          <article className="self-entry stack-sm" key={question.id}>
            <strong>{question.question}</strong>
            <dl className="self-pairs">
              <dt>之前记录</dt><dd>{question.earlierFact}</dd>
              <dt>今天提到</dt><dd>{question.todayStatement}</dd>
            </dl>
            <div className="row">
              <Button size="sm" disabled={feedback.busy} onClick={() => feedback.run(() => dream.answer(question.id, 'resolved'))}>已确认</Button>
              <Button size="sm" variant="quiet" disabled={feedback.busy} onClick={() => feedback.run(() => dream.answer(question.id, 'dismissed'))}>忽略</Button>
            </div>
          </article>
        ))}
      </Sheet>
    </section>
  )
}

function BudgetForm({ settings, busy, save }: Controls) {
  const [budget, setBudget] = useState(settings.curiosityDailyBudget.toFixed(2))
  const [runs, setRuns] = useState(String(settings.curiosityMaxRuns))
  const dirty = Number(budget) !== settings.curiosityDailyBudget || Number(runs) !== settings.curiosityMaxRuns
  return (
    <form className="self-budget" onSubmit={(e) => {
      e.preventDefault()
      void save({ curiosityDailyBudget: Number(budget), curiosityMaxRuns: Number(runs) })
    }}>
      <Field label="每日额度（美元）">
        <input className="input" type="number" inputMode="decimal" required min="0" max="2" step="0.01"
          value={budget} onChange={(e) => setBudget(e.target.value)} />
      </Field>
      <Field label="每日最多次数">
        <input className="input" type="number" inputMode="numeric" required min="0" max="10" step="1"
          value={runs} onChange={(e) => setRuns(e.target.value)} />
      </Field>
      <Button type="submit" size="sm" disabled={!dirty || busy}>保存额度与次数</Button>
    </form>
  )
}

export function CuriosityPanel(controls: Controls) {
  const { settings, busy, save, refresh } = controls
  const curiosity = useCuriosityStatus(true)
  const { status, nudges, respond } = curiosity
  const [topic, setTopic] = useState('')
  const manual = useManualRun('/curiosity/run', curiosity.refresh, refresh)
  const feedback = useSelfAction()
  const latest = status?.recentRuns?.[0]
  const result = latest?.status || status?.status
  const statusText = result
    ? [latest?.runDate, latest?.query, runLabels[result], latest?.errorCode || status?.errorCode].filter(Boolean).join(' · ')
    : status ? '暂无探索记录' : '暂未取得探索状态'
  const feedbackFor = (id: string, state: 'liked' | 'dismissed') => feedback.run(async () => {
    await respond(id, state)
    refresh()
  })
  return (
    <section className="section stack-sm">
      <div className="spread companion-row">
        <h2 className="section-title">零花钱好奇心只读沙盒</h2>
        <Switch label="启用好奇心" checked={settings.curiosityEnabled} disabled={busy} onChange={(curiosityEnabled) => save({ curiosityEnabled })} />
      </div>
      <Sheet>
        <div className="sheet-pad stack-sm">
          <BudgetForm key={settings.curiosityDailyBudget + '/' + settings.curiosityMaxRuns} {...controls} />
          <div className="companion-note stack-sm" aria-live="polite">
            <div className="spread companion-row">
              <span>今日已花 {status?.spentToday == null ? '—' : '$' + status.spentToday.toFixed(4)} / 额度 ${settings.curiosityDailyBudget.toFixed(2)}</span>
              <span>今日已逛 {status?.runsToday ?? '—'} / {settings.curiosityMaxRuns} 次</span>
            </div>
            {settings.curiosityDailyBudget > 0 && status?.spentToday != null &&
              <meter aria-label="今日花费" min={0} max={settings.curiosityDailyBudget} value={status.spentToday} />}
          </div>
          <div className="row">
            <input className="input grow" aria-label="探索主题" placeholder={settings.curiosityEnabled ? '探索主题（可选）' : '开启好奇心后可只读探索'} disabled={!settings.curiosityEnabled} value={topic} onChange={(e) => setTopic(e.target.value)} />
            <Button size="sm" disabled={busy || manual.busy || !settings.curiosityEnabled || result === 'queued'} onClick={() => manual.start(topic.trim() ? { topic: topic.trim() } : {})}>只读逛一次</Button>
          </div>
          <div className="spread companion-row">
            <span className="small muted">{statusText}</span>
            <Button size="sm" variant="quiet" onClick={curiosity.refresh}>刷新见闻</Button>
          </div>
        </div>
        {nudges.map((nudge) => (
          <article className="self-entry stack-sm" key={nudge.id}>
            <strong>{nudge.title}</strong>
            <p>{nudge.shareLine} <SelfSource url={nudge.sourceUrl} /></p>
            <div className="row">
              <Button size="sm" disabled={feedback.busy} onClick={() => feedbackFor(nudge.id, 'liked')}>喜欢</Button>
              <Button size="sm" variant="quiet" disabled={feedback.busy} onClick={() => feedbackFor(nudge.id, 'dismissed')}>不感兴趣</Button>
            </div>
          </article>
        ))}
      </Sheet>
    </section>
  )
}
