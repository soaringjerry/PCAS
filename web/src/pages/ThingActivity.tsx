import { useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { Copy, X } from 'lucide-react'
import { Markdown } from '../components/Markdown'
import { parseChecklist } from '../domain/agent'
import type { Thing } from '../domain/things'
import { formatAgo, formatShortWhen } from '../domain/time'
import type { Run } from '../domain/types'
import { useStore } from '../store/context'
import { useShell } from '../store/shell'
import { useToast } from '../store/toast'
import { api } from '../store/api'
import { useArrive } from './useArrive'

/* ---------- 动态: everything that happened, newest first ---------- */

/** Where a summary is kept: a project remembers it, which the status block is then written from; a task's notes and an idea's body are added to. */
const summaryInto = { project: { label: '记进项目记忆', done: '已记进项目记忆' }, task: { label: '追加到说明', done: '已追加到说明' }, idea: { label: '追加到想法', done: '已追加到想法' } } as const

/** What putting a result into the thing does, decided from the result itself; the button says it. */
function adoptAs(thing: Thing, run: Run): { as: 'doc' | 'subtasks' | 'progress'; label: string; done: string } {
  const n = parseChecklist(run.output ?? '').length
  if (n > 0) return thing.kind === 'task' ? { as: 'subtasks', label: `加入 ${n} 个子任务`, done: `已加入 ${n} 个子任务` } : { as: 'subtasks', label: `创建 ${n} 件待办`, done: `已创建 ${n} 件待办` }
  if (run.kind === 'summary') return { as: 'progress', ...summaryInto[thing.kind] }
  // A revision is the whole new text of the document it was asked to change.
  if (run.kind === 'revise') return { as: 'doc', label: '存为新版本', done: '已存为新版本' }
  return { as: 'doc', label: '保存为文档', done: '已保存为文档' }
}

function adoptedLine(thing: Thing, run: Run): string {
  if (run.adopted?.as === 'subtasks') {
    const n = parseChecklist(run.output ?? '').length
    return n ? (thing.kind === 'task' ? `已加入 ${n} 个子任务` : `已创建 ${n} 件待办`) : '已创建待办'
  }
  if (run.kind === 'revise') return '已存为新版本'
  return run.adopted?.as === 'progress' ? summaryInto[thing.kind].done : '已保存为文档'
}

function failureText(run: Run): string {
  const error = (run.error ?? run.output ?? '').toLowerCase()
  if (error.includes('budget')) return '超过今天的额度'
  if (error.includes('timeout') || error.includes('deadline')) return '等太久没回应'
  if (error.includes('unavailable') || error.includes('not configured')) return '这个副手现在连不上'
  return '出了点问题'
}

/** Runs a click's work once: the button stays disabled until it settles, so a paid request is never sent twice. */
function useBusy(): [boolean, (work: () => Promise<unknown>) => Promise<void>] {
  const [busy, setBusy] = useState(false)
  const lock = useRef(false)
  return [
    busy,
    async (work) => {
      if (lock.current) return
      lock.current = true
      setBusy(true)
      try {
        await work()
      } finally {
        lock.current = false
        setBusy(false)
      }
    },
  ]
}

function Handoff({ run }: { run: Run }) {
  const { dispatch } = useStore()
  const toast = useToast()
  const [pasted, setPasted] = useState('')
  const [brief, setBrief] = useState(false)
  const [busy, guard] = useBusy()
  return (
    <div className="act-detail stack-sm">
      {run.staleContext && <p className="small muted">记忆或授权已经变化，请重新生成交接内容。</p>}
      <p className="small muted">这个副手要你手动转交：复制下面的内容发给它，再把回答贴回来。保存后，回答会自动放进这件事（子任务、文档或说明）。</p>
      <div className="row">
        <button
          type="button"
          className="btn btn-sm"
          disabled={run.staleContext}
          onClick={() => {
            void navigator.clipboard?.writeText(run.brief).then(
              () => toast.show('复制好了'),
              () => toast.show('复制失败，可以展开手动选'),
            )
          }}
        >
          <Copy size={14} />
          复制给它的内容
        </button>
        <button type="button" className="link-btn" onClick={() => setBrief((v) => !v)}>
          {brief ? '收起' : '看一眼'}
        </button>
      </div>
      {brief && <pre className="act-brief">{run.brief}</pre>}
      <textarea className="textarea" value={pasted} onChange={(e) => setPasted(e.target.value)} placeholder="把它的回答贴在这里" aria-label="贴回回答" style={{ minHeight: 120 }} />
      <div className="row">
        <button
          type="button"
          className="btn btn-primary btn-sm"
          disabled={!pasted.trim() || run.staleContext || busy}
          onClick={() => guard(() => dispatch({ type: 'pasteRunResult', id: run.id, output: pasted.trim() }))}
        >
          保存并加入这件事
        </button>
      </div>
    </div>
  )
}

/** What the work was done from: which version of which document, and which status block. */
function RunUsed({ run }: { run: Run }) {
  const { state } = useStore()
  const docs = run.documentVersions ?? []
  const handover = run.projectHandoverWrittenAt
  if (docs.length === 0 && !handover) return null
  return (
    <p className="act-used">
      用了
      {docs.map((d) => {
        const doc = state.docs.find((doc) => doc.id === d.documentId)
        return (
          <Link key={`${d.documentId}@${d.version}`} to={`/t/${doc?.thingId ?? run.thingId}?doc=${encodeURIComponent(d.documentId)}&v=${d.version}`}>
            「{doc?.title ?? '文档'}」第 {d.version} 版
          </Link>
        )
      })}
      {handover && <span>写于 {formatShortWhen(handover, state.settings.timezone ?? 'UTC')} 的现状</span>}
    </p>
  )
}

function RunRow({ thing, run, asked }: { thing: Thing; run: Run; asked: boolean }) {
  const { state, dispatchUndoable, undo, runAgent } = useStore()
  const { agentFor } = useShell()
  const toast = useToast()
  const [busy, guard] = useBusy()
  const [shown, setShown] = useState(asked)
  const row = useArrive<HTMLLIElement>(asked)
  const rowClass = `card act-run${asked ? ' asked' : ''}`
  const used = <RunUsed run={run} />
  const agent = state.agents.find((a) => a.id === run.agentId)
  // Which model did it is a detail; it stays in the tooltip.
  const who = (
    <span className="act-who who-deputy" title={agent?.name}>
      副手
    </span>
  )
  const when = <span className="act-when">{formatAgo(run.finishedAt ?? run.createdAt, state.settings.timezone ?? 'UTC')}</span>
  const traceCall = run.agentId !== 'manual' && (
    <Link className="act-btn" to={`/observe?tab=usage&run=${encodeURIComponent(run.id)}`} title="查看这次副手任务的模型调用、花费与引用依据">
      看调用
    </Link>
  )
  const look = run.output && (
    <button type="button" className="act-btn" aria-expanded={shown} onClick={() => setShown((v) => !v)}>
      {shown ? '收起' : '看结果'}
    </button>
  )
  const output = shown && run.output && (
    <div className="act-detail">
      <Markdown text={run.output} />
    </div>
  )

  if (run.adopted) {
    const actionId = run.adopted.actionId
    return (
      <li ref={row} className={rowClass}>
        <div className="act-line">
          {who}
          <span className="act-text">{adoptedLine(thing, run)}</span>
          {actionId && (
            <button type="button" className="act-btn" disabled={busy} onClick={() => guard(() => undo(actionId))}>
              撤销
            </button>
          )}
          {look}
          {traceCall}
          {when}
        </div>
        {used}
        {output}
      </li>
    )
  }

  if (run.status === 'running') {
    return (
      <li ref={row} className={rowClass}>
        <div className="act-line">
          {who}
          <span className="act-text working">正在做：{run.prompt}</span>
          {when}
        </div>
        {used}
      </li>
    )
  }

  if (run.status === 'waiting') {
    return (
      <li ref={row} className={rowClass}>
        <div className="act-line">
          {who}
          <span className="act-text">等你转交：{run.prompt}</span>
          <button
            type="button"
            className="act-btn icon"
            aria-label="不转交了"
            title="不转交了"
            onClick={() => dispatchUndoable({ type: 'discardRun', id: run.id }, '不转交了')}
          >
            <X size={14} />
          </button>
          {when}
        </div>
        {used}
        <Handoff run={run} />
      </li>
    )
  }

  if (run.status === 'failed') {
    const retryAgent = state.agents.find((a) => a.id === agentFor(thing.id) && a.enabled && a.id !== run.agentId)
    const retry = (agentId: string) => guard(() => runAgent({ thingId: run.thingId, agentId, kind: run.kind, prompt: run.prompt }))
    return (
      <li ref={row} className={rowClass}>
        <div className="act-line">
          {who}
          <span className="act-text failed" title={run.error ?? run.output}>
            没做成：{failureText(run)}
          </span>
          <button type="button" className="act-btn" disabled={busy} onClick={() => retry(run.agentId)}>
            重试
          </button>
          {retryAgent && (
            <button type="button" className="act-btn" disabled={busy} onClick={() => retry(retryAgent.id)}>
              换 {retryAgent.name} 重试
            </button>
          )}
          {traceCall}
          {when}
        </div>
        {used}
      </li>
    )
  }

  if (run.status !== 'done' || !run.output) return null
  // Finished but not in the thing: it was undone, or what it relied on has changed since.
  const choice = adoptAs(thing, run)
  return (
    <li ref={row} className={rowClass}>
      <div className="act-line">
        {who}
        <span className="act-text">{run.prompt}</span>
        {run.staleContext ? (
          <>
            <span className="act-note">依据变了，结果可能过时</span>
            <button
              type="button"
              className="act-btn"
              disabled={busy}
              onClick={() =>
                guard(async () => {
                  if (await runAgent({ thingId: run.thingId, agentId: run.agentId, kind: run.kind, prompt: run.prompt })) toast.show('已让副手重新生成')
                })
              }
            >
              重新生成
            </button>
          </>
        ) : (
          <button
            type="button"
            className="act-btn"
            disabled={busy}
            onClick={() => guard(() => dispatchUndoable({ type: 'adoptRun', id: run.id, as: choice.as, text: run.output! }, choice.done))}
          >
            {choice.label}
          </button>
        )}
        {look}
        {traceCall}
        {when}
      </div>
      {used}
      {output}
    </li>
  )
}

const actorText: Record<string, string> = { user: '你', secretary: '秘书', assistant: '副手', system: '系统', ai: '副手', import: '导入' }

function actorTone(by?: string): string {
  if (by === 'secretary') return 'who-secretary'
  if (by === 'assistant' || by === 'ai') return 'who-deputy'
  if (by === 'system' || by === 'import') return 'who-system'
  return 'who-user'
}

function RetainedWriting({ id }: { id: string }) {
  const [writing, setWriting] = useState<{ field: string; text: string; reason: string }[] | null>(null)
  const [error, setError] = useState('')
  return (
    <li className="act-row retained">
      <div className="act-line">
        <span className="act-who who-system">旧版</span>
        <span className="act-text">旧版文字的来源无法分开，已保留供你检查。副手不会使用这些文字。</span>
        {!writing && (
          <button
            type="button"
            className="act-btn"
            onClick={async () => {
              try {
                setWriting(await api(`/v1/workspace/items/${id}/retained-writing`))
                setError('')
              } catch (e) {
                setError(e instanceof Error ? e.message : '文字暂时无法读取')
              }
            }}
          >
            查看
          </button>
        )}
      </div>
      {error && <p role="alert">{error}</p>}
      {writing?.map((part) => (
        <div key={part.field} className="act-detail">
          <p className="small muted">{part.reason}</p>
          <pre className="act-brief">{part.text}</pre>
        </div>
      ))}
    </li>
  )
}

const FOLD = 10

/** The one place that says what happened: edits, the secretary's and assistants' work, and how an idea evolved. */
export function Activity({ thing }: { thing: Thing }) {
  const { state } = useStore()
  const [params] = useSearchParams()
  const askedRun = params.get('run')
  // A link to one piece of work must find it, however far back it is.
  const [all, setAll] = useState(Boolean(askedRun))
  const history = thing.kind === 'task' ? thing.item.history : thing.kind === 'idea' ? thing.item.evolution : []
  type Entry = { key: string; at: string; run?: Run; by?: string; summary?: string }
  const entries: Entry[] = [
    ...state.runs.filter((r) => r.thingId === thing.id).map((run) => ({ key: run.id, at: run.finishedAt ?? run.createdAt, run })),
    // An assistant's own edits are its adopted result, which the run's line already shows with 【撤销】.
    ...history.filter((h) => (h.by as string) !== 'assistant').map((h, i) => ({ key: `h-${i}`, at: h.at, by: h.by as string, summary: h.summary })),
  ].sort((a, b) => b.at.localeCompare(a.at))
  const hidden = all ? 0 : Math.max(0, entries.length - FOLD)
  const retained = thing.item.hasRetainedWriting

  return (
    <section className="section">
      <div className="section-label">
        动态{entries.length > 0 && <span className="faint"> · {entries.length} 条</span>}
      </div>
      {entries.length === 0 && !retained ? (
        <div className="activity-card empty">
          <p className="act-empty">对秘书说一句，结果会出现在这里</p>
        </div>
      ) : (
        <div className="activity-card">
          <ol className="record activity">
            {entries.slice(0, entries.length - hidden).map((e) =>
              e.run ? (
                <RunRow key={e.key === askedRun ? `${e.key}@asked` : e.key} thing={thing} run={e.run} asked={e.key === askedRun} />
              ) : (
                <li key={e.key} className="act-row">
                  <div className="act-line">
                    <span className={`act-who ${actorTone(e.by)}`}>{actorText[e.by ?? 'user'] ?? '你'}</span>
                    <span className="act-text">{e.summary}</span>
                    <span className="act-when">{formatAgo(e.at, state.settings.timezone ?? 'UTC')}</span>
                  </div>
                </li>
              ),
            )}
            {hidden > 0 && (
              <li className="act-row">
                <button type="button" className="act-more" onClick={() => setAll(true)}>
                  更早的 {hidden} 条
                </button>
              </li>
            )}
            {retained && (all || hidden === 0) && <RetainedWriting id={thing.id} />}
          </ol>
        </div>
      )}
    </section>
  )
}
