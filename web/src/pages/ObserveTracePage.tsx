import { useCallback, useMemo } from 'react'
import { useLocation, useNavigate, useParams, useSearchParams } from 'react-router'
import { ArrowLeft } from 'lucide-react'
import { TraceWorkbench } from '../components/observe/TraceWorkbench'
import type { TraceNavState } from '../components/observe/ObserveTodayView'
import { Button, Empty, Sheet, Spinner } from '../components/ui'
import { useUsageCallById, useUsageCallsByRun } from '../store/observe'
import '../styles/observe.css'

const VALID_TABS: Record<string, NonNullable<TraceNavState['initialTab']>> = {
  prompt: 'prompt',
  evidence: 'evidence',
  raw: 'raw',
  json: 'json',
  replay: 'replay',
  cache: 'cache',
}

export function ObserveTracePage() {
  const { usageId: pathUsageId } = useParams<{ usageId?: string }>()
  const [params] = useSearchParams()
  const location = useLocation()
  const navigate = useNavigate()

  const navState = (location.state as TraceNavState | null) ?? null
  const usageId = pathUsageId || params.get('usage') || ''
  const callId = params.get('call') || ''
  const runId = params.get('run') || ''
  const tabParam = params.get('tab') || ''
  const initialTab = VALID_TABS[tabParam] ?? navState?.initialTab
  const fromParam = params.get('from') || ''
  const backTo = navState?.backTo || (fromParam.startsWith('/') ? fromParam : '/observe')

  // Only invoke standalone call lookup when we don't already have a story from navigation state.
  const needStandaloneLookup = Boolean(usageId) && !navState?.story
  const lookedUp = useUsageCallById(usageId, needStandaloneLookup)
  const runCalls = useUsageCallsByRun(runId, Boolean(runId))

  const siblings = useMemo(() => navState?.siblings ?? [], [navState])
  const siblingIndex = useMemo(() => {
    if (siblings.length === 0) return -1
    if (navState?.story) {
      const byStory = siblings.findIndex((s) => s.id === navState.story?.id)
      if (byStory >= 0) return byStory
    }
    if (usageId) {
      const byUsage = siblings.findIndex((s) => s.usageId === usageId)
      if (byUsage >= 0) return byUsage
    }
    if (callId) {
      const byCall = siblings.findIndex((s) => s.callId === callId)
      if (byCall >= 0) return byCall
    }
    return -1
  }, [callId, navState, siblings, usageId])

  const handleBack = useCallback(() => {
    navigate(backTo)
  }, [backTo, navigate])

  const handleStepSibling = useCallback(
    (delta: -1 | 1) => {
      if (siblingIndex < 0) return
      const next = siblings[siblingIndex + delta]
      if (!next) return
      const qs = new URLSearchParams()
      if (next.callId) qs.set('call', next.callId)
      if (backTo && backTo !== '/observe') qs.set('from', backTo)
      const q = qs.toString()
      const nextUrl = next.usageId
        ? `/observe/trace/${encodeURIComponent(next.usageId)}${q ? `?${q}` : ''}`
        : `/observe/trace${q ? `?${q}` : ''}`
      const nextState: TraceNavState = {
        story: next.story,
        siblings,
        backTo,
        initialTab,
      }
      navigate(nextUrl, { replace: true, state: nextState })
    },
    [backTo, initialTab, navigate, siblingIndex, siblings],
  )

  const handleTraceExec = useCallback(
    (execId: string) => {
      navigate(`/observe?raw=1&exec=${encodeURIComponent(execId)}`)
    },
    [navigate],
  )

  const hasTarget = Boolean(usageId || callId || runId || navState?.story)

  if (!hasTarget) {
    return (
      <div className="page observe obs-trace-page">
        <div className="obs-today-col stack">
          <button type="button" className="obs-back-link" onClick={handleBack}>
            <ArrowLeft size={16} />
            <span>返回观察面板</span>
          </button>
          <Sheet pad>
            <Empty>未指定要查看的调用记录。请从观察面板「今天动态」选择任意一条执行进入解剖台。</Empty>
          </Sheet>
        </div>
      </div>
    )
  }

  if (runId && runCalls.phase === 'loading' && !runCalls.data) {
    return (
      <div className="page observe obs-trace-page">
        <div className="obs-today-col stack">
          <button type="button" className="obs-back-link" onClick={handleBack}>
            <ArrowLeft size={16} />
            <span>返回</span>
          </button>
          <Sheet pad>
            <p className="row obs-meta-text">
              <Spinner /> 正在调取副手任务 <span className="obs-mono">{runId.slice(0, 8)}</span> 的模型调用…
            </p>
          </Sheet>
        </div>
      </div>
    )
  }

  if (runId && runCalls.phase === 'failed') {
    return (
      <div className="page observe obs-trace-page">
        <div className="obs-today-col stack">
          <button type="button" className="obs-back-link" onClick={handleBack}>
            <ArrowLeft size={16} />
            <span>返回</span>
          </button>
          <div className="obs-problem" role="alert">
            <span>读取副手任务调用失败：{runCalls.problem}</span>
            <Button size="sm" onClick={runCalls.reload}>
              重试
            </Button>
          </div>
        </div>
      </div>
    )
  }

  if (runId && runCalls.phase === 'ready' && (runCalls.data?.length ?? 0) === 0) {
    return (
      <div className="page observe obs-trace-page">
        <div className="obs-today-col stack">
          <button type="button" className="obs-back-link" onClick={handleBack}>
            <ArrowLeft size={16} />
            <span>返回</span>
          </button>
          <Sheet pad>
            <Empty>
              副手任务 <span className="obs-mono">{runId.slice(0, 8)}</span> 暂无已记录的模型调用（可能为手动转交或尚未提交模型）。
            </Empty>
          </Sheet>
        </div>
      </div>
    )
  }

  if (needStandaloneLookup && lookedUp.phase === 'failed' && lookedUp.notFound && !callId) {
    return (
      <div className="page observe obs-trace-page">
        <div className="obs-today-col stack">
          <button type="button" className="obs-back-link" onClick={handleBack}>
            <ArrowLeft size={16} />
            <span>返回</span>
          </button>
          <Sheet pad>
            <Empty>
              未找到编号 <span className="obs-mono">{usageId.slice(0, 8)}</span> 的调用记录（可能已清理或无权限）。
            </Empty>
          </Sheet>
        </div>
      </div>
    )
  }

  return (
    <div className="page observe obs-trace-page">
      <TraceWorkbench
        key={initialTab}
        story={navState?.story ?? null}
        usageId={usageId || null}
        callId={callId || null}
        standaloneCall={lookedUp.data ?? null}
        runCalls={runId ? (runCalls.data ?? []) : []}
        runId={runId || null}
        initialTab={initialTab}
        siblings={siblings}
        siblingIndex={siblingIndex}
        onStepSibling={handleStepSibling}
        onBack={handleBack}
        onTraceExec={handleTraceExec}
      />
    </div>
  )
}
