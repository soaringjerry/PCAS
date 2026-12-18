import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { Link } from 'react-router'
import { AlertTriangle, ArrowUp, Check, Mic, Minus, Square, Undo2, X, Paperclip } from 'lucide-react'
import {
  isKnownCard,
  loadConversation,
  splitTitle,
  updateConversation,
  type DeskProgressResponse,
  type DeskTurn,
  type DeskTurnRequest,
  type DeskTurnResponse,
  type DeskTurnsResponse,
  type Receipt,
} from '../domain/desk'
import { findThing, thingTitle } from '../domain/things'
import type { RoleBadgeData } from '../domain/team'
import { api, APIError } from '../store/api'
import { useStore } from '../store/context'
import { useShell } from '../store/shell'
import { RoleBadge } from './RoleBadge'
import { SecretaryCards } from './SecretaryCards'
import { SourceSheet } from './SourceSheet'
import { useVoiceMemo } from './useVoiceMemo'
import { attachmentAccept, checkAttachment, uploadSecretaryAttachment, type SelectedAttachment } from '../domain/attachments'
import '../styles/secretary.css'

const MAX_LENGTH = 4000

/* ---------- Delivery, independent of whichever page is showing ---------- */

// Requests outlive the component that sent them: leaving the page must not
// turn an answer into a "retry", and coming back must not send it twice.
const inflight = new Map<string, Promise<DeskTurnResponse>>()

function deliver(key: string, request: DeskTurnRequest): Promise<DeskTurnResponse> {
  const existing = inflight.get(request.requestId)
  if (existing) return existing
  const p = api<DeskTurnResponse>('/v1/desk/turn', request)
    .then((r) => {
      updateConversation(key, (c) => ({ ...c, unanswered: c.unanswered.filter((u) => u.requestId !== request.requestId) }))
      return r
    })
    .finally(() => inflight.delete(request.requestId))
  inflight.set(request.requestId, p)
  return p
}

/* ---------- One conversation ---------- */

type Line =
  | { key: string; kind: 'turn'; turn: DeskTurn }
  | { key: string; kind: 'waiting'; request: DeskTurnRequest }
  | { key: string; kind: 'failed'; request: DeskTurnRequest; error: string; retry: boolean }

const turnLine = (turn: DeskTurn): Line => ({ key: turn.id, kind: 'turn', turn })

function failure(e: unknown): { error: string; retry: boolean } {
  if (!(e instanceof APIError)) return { error: '网络断了，没发出去', retry: true }
  // The server refused this exact request; repeating it cannot help.
  if (e.status === 400 || e.status === 409) return { error: e.message, retry: false }
  return { error: e.message, retry: true }
}

function ReceiptRow({ receipt, onEdit }: { receipt: Receipt; onEdit: (title: string) => void }) {
  const { state, tryUndo } = useStore()
  const [openSource, setOpenSource] = useState(false)
  const [undo, setUndo] = useState<{ busy?: boolean; done?: boolean; error?: string }>({ done: receipt.undone })
  const thing = receipt.thingId ? findThing(state, receipt.thingId) : undefined
  const title = thing && thingTitle(thing)
  const skipped = receipt.status === 'skipped'
  const hasCaptureError = receipt.op === 'capture' && Boolean(receipt.errorCode || receipt.reason)
  const parts = !undo.done && thing ? splitTitle(receipt.text, title) : null
  const text = parts ? (
    <>
      {parts[0]}
      <Link to={`/t/${thing!.id}`}>{parts[1]}</Link>
      {parts[2]}
    </>
  ) : !undo.done && thing ? (
    <Link to={`/t/${thing.id}`}>{receipt.text}</Link>
  ) : receipt.sourceId && !undo.done ? (
    <button type="button" className="sec-source" onClick={() => setOpenSource(true)}>{receipt.text}</button>
  ) : (
    receipt.text
  )

  return (
    <li className={`sec-receipt${skipped ? ' skipped' : ''}${undo.done ? ' undone' : ''}${hasCaptureError ? ' has-diag' : ''}`}>
      {openSource && receipt.sourceId && <SourceSheet id={receipt.sourceId} version={receipt.sourceVersion} onClose={() => setOpenSource(false)} />}
      <span className={`r-icon${hasCaptureError ? ' warn' : ''}`} aria-hidden="true">
        {undo.done ? <Undo2 size={13} /> : skipped ? <Minus size={13} /> : hasCaptureError ? <AlertTriangle size={12} /> : <Check size={13} strokeWidth={3} />}
      </span>
      <span className="r-text" title={receipt.reason ? `${receipt.text} · ${receipt.reason}` : receipt.text}>
        <span className="r-what">{text}</span>
        {skipped && receipt.reason && <span className="r-note"> · {receipt.reason}</span>}
      </span>
      {undo.done && <span className="r-note">已撤销</span>}
      {undo.error && (
        <span className="r-note r-error" role="alert">
          {undo.error}
        </span>
      )}
      {!skipped && !undo.done && (
        <span className="r-actions">
          {thing && title && (
            <button type="button" onClick={() => onEdit(title)}>
              改
            </button>
          )}
          {receipt.undoable && receipt.actionId && (
            <button
              type="button"
              disabled={undo.busy}
              onClick={async () => {
                setUndo({ busy: true })
                const outcome = await tryUndo(receipt.actionId!)
                if (outcome.ok || outcome.code === 'already_undone') setUndo({ done: true })
                else setUndo({ error: outcome.error })
              }}
            >
              撤销
            </button>
          )}
        </span>
      )}
      {hasCaptureError && (
        <div className="r-diag" role="note">
          {receipt.errorCode && (
            <span className="r-diag-code">
              错误代码：<code>{receipt.errorCode}</code>
            </span>
          )}
          {receipt.reason && <span className="r-diag-reason">{receipt.reason}</span>}
          <Link to="/observe?tab=usage" className="r-diag-link">
            查看调用日志 ›
          </Link>
        </div>
      )}
    </li>
  )
}

// What the server puts in place of an answer it has cleared; such a turn has nothing left to be out of date.
const CLEARED = ['（内容已删除）', '（这条回答依据的记忆已变更）']
const OUTDATED_WHY = '这条回答用到的资料后来改过，内容可能过时'

function WaitingStatus({ requestId }: { requestId: string }) {
  const [progress, setProgress] = useState<DeskProgressResponse | null>(null)

  useEffect(() => {
    let stopped = false
    const poll = async () => {
      try {
        const res = await api<DeskProgressResponse>(`/v1/desk/progress/${encodeURIComponent(requestId)}`)
        if (!stopped && res && (res.status || (res.steps && res.steps.length > 0))) {
          setProgress(res)
        }
      } catch {
        // Ignore transient polling errors while the turn request itself is active.
      }
    }
    const first = window.setTimeout(() => void poll(), 700)
    const timer = window.setInterval(() => void poll(), 1200)
    return () => {
      stopped = true
      window.clearTimeout(first)
      window.clearInterval(timer)
    }
  }, [requestId])

  const statusText = progress?.status?.trim() || '正在想…'
  const completedSteps = progress?.steps?.length ?? 0

  return (
    <p className={`sec-status${progress?.status ? ' live' : ''}`} role="status">
      <span className="sec-live-dot" aria-hidden="true" />
      <span>{statusText}</span>
      {completedSteps > 0 && <span className="sec-live-meta">已完成 {completedSteps} 步查证</span>}
    </p>
  )
}

function TurnView({ turn, last, onSend, onEdit }: { turn: DeskTurn; last: boolean; onSend: (text: string) => void; onEdit: (title: string) => void }) {
  const worldline = useShell().roster?.frontDoor.executionMode === 'worldline'
  const bubbles = (turn.bubbles ?? []).map((b) => b.trim()).filter(Boolean)
  const hasBubbles = bubbles.length >= 2
  // The model may come back with nothing to say or do; the turn must not look blank.
  const empty = !turn.reply && !hasBubbles && !turn.receipts?.length && !turn.ask && !(turn.cards ?? []).some(isKnownCard)
  return (
    <>
      {empty && <p className="sec-status">没听出要做什么，换个说法试试？</p>}
      {hasBubbles ? (
        <div className="sec-bubbles">
          {bubbles.map((bubble, i) => (
            <p key={i} className="sec-reply sec-bubble">
              {bubble}
            </p>
          ))}
        </div>
      ) : (
        turn.reply && <p className="sec-reply">{turn.reply}</p>
      )}
      {turn.correction && <p className="sec-reply sec-correction">{turn.correction}</p>}
      {turn.outdated && !CLEARED.includes(turn.reply) && (
        // A quiet note: the answer, its cards and its receipts stay exactly as they were.
        <p className="sec-outdated" title={OUTDATED_WHY}>
          依据已更新<span className="visually-hidden">：{OUTDATED_WHY}</span>
        </p>
      )}
      <SecretaryCards cards={turn.cards ?? []} />
      {turn.receipts?.length > 0 && (
        <ul className="sec-receipts">
          {turn.receipts.map((r, i) => (
            <ReceiptRow key={r.actionId ?? i} receipt={r} onEdit={onEdit} />
          ))}
        </ul>
      )}
      {turn.teamSummary && (
        <details className="sec-team-trace">
          <summary className="sec-team-summary">{worldline ? '查看后台处理经过' : turn.teamSummary}</summary>
          {worldline && <p>{turn.teamSummary}</p>}
          {turn.teamSteps && turn.teamSteps.length > 0 && (
            <ul className="sec-team-steps">
              {turn.teamSteps.map((step, idx) => (
                <li key={idx} className={`sec-team-step${step.error ? ' has-err' : ''}`}>
                  <span className="sec-team-round">R{Math.max(step.round || 1, 1)}</span>
                  <span className="sec-team-role">{step.roleName || step.role || step.tool}</span>
                  <span className="sec-team-detail">{step.summary || step.tool}</span>
                  {step.durationMs ? <span className="sec-team-dur">{step.durationMs}ms</span> : null}
                  {step.reason && <span className="sec-team-reason">原因：{step.reason}</span>}
                </li>
              ))}
            </ul>
          )}
          <Link to="/observe?view=orders" className="sec-team-link">
            去观测台查看完整调用轨迹 ›
          </Link>
        </details>
      )}
      {turn.ask && (
        <div className="sec-ask">
          <p>{turn.ask.question}</p>
          {last && turn.ask.options.length > 0 && (
            <div className="a-options">
              {turn.ask.options.map((option) => (
                <button key={option} type="button" onClick={() => onSend(option)}>
                  {option}
                </button>
              ))}
            </div>
          )}
        </div>
      )}
    </>
  )
}

/**
 * The front-desk secretary: one continuous conversation. Say something and
 * it gets done; each result comes back as a one-line receipt with 改 and 撤销.
 * The home page uses <Secretary />; a thing page passes its thing.
 * `variant="latest"` shows only the latest turn, with the rest one click away.
 */
export function Secretary({
  thingId,
  variant = 'full',
  speaker,
}: {
  thingId?: string
  variant?: 'full' | 'latest'
  speaker?: RoleBadgeData
}) {
  const key = thingId ?? 'desk'
  const { applyState, refresh } = useStore()
  const { draft, setDraft, prefill, onPrefill, agentFor } = useShell()
  const [draftState, setDraftState] = useState<{ key: string; text: string }>(() => ({ key, text: draft(key) }))
  const text = draftState.key === key ? draftState.text : draft(key)
  const updateText = (next: string) => {
    setDraftState({ key, text: next })
    setDraft(key, next)
  }
  const input = useRef<HTMLTextAreaElement>(null)
  const thread = useRef<HTMLOListElement>(null)
  const [reveal, setReveal] = useState(0)
  const [restored, setRestored] = useState(0)
  const [expanded, setExpanded] = useState(false)
  // Scrolled away from the first turn: the top edge fades instead of cutting a line in half.
  const [scrolled, setScrolled] = useState(false)
  const [lines, setLines] = useState<Line[]>(() =>
    loadConversation(key).unanswered.map((request): Line =>
      inflight.has(request.requestId)
        ? { key: request.requestId, kind: 'waiting', request }
        : { key: request.requestId, kind: 'failed', request, error: '上次没等到回复，原话还在', retry: true },
    ),
  )

  const follow = (requestId: string, p: Promise<DeskTurnResponse>, alive: { current: boolean }) => {
    p.then(
      (r) => {
        applyState(r.state)
        if (!alive.current) return
        setLines((ls) => {
          // A retried line whose answer was already restored appears once.
          if (ls.some((l) => l.key === r.turn.id)) return ls.filter((l) => l.key !== requestId)
          return ls.map((l) => (l.key === requestId ? turnLine(r.turn) : l))
        })
        setReveal((n) => n + 1)
      },
      (e: unknown) => {
        if (e instanceof APIError && e.status === 401) void refresh()
        if (!alive.current) return
        setLines((ls) => ls.map((l) => (l.key === requestId && l.kind !== 'turn' ? { key: requestId, kind: 'failed', request: l.request, ...failure(e) } : l)))
      },
    )
  }

  const [attachments, setAttachments] = useState<SelectedAttachment[]>([])
  const [attachmentError, setAttachmentError] = useState('')
  const [uploading, setUploading] = useState(false)
  const fileInput = useRef<HTMLInputElement>(null)
  const voice = useVoiceMemo((spoken) => {
    const next = text.trim() ? `${text.trim()} ${spoken}` : spoken
    updateText(next)
    requestAnimationFrame(() => {
      const el = input.current
      if (!el) return
      el.focus()
      el.setSelectionRange(el.value.length, el.value.length)
    })
  })
  const alive = useRef(true)
  useEffect(() => {
    alive.current = true
    return () => {
      alive.current = false
    }
  }, [])

  // Restore: pick up lines still in flight, and the conversation so far.
  useEffect(() => {
    const saved = loadConversation(key)
    for (const request of saved.unanswered) {
      const p = inflight.get(request.requestId)
      if (p) follow(request.requestId, p, alive)
    }
    if (!saved.conversationId) return
    const conversationId = saved.conversationId
    api<DeskTurnsResponse>(`/v1/desk/turns?conversationId=${encodeURIComponent(conversationId)}`).then(
      (r) => {
        if (!alive.current || loadConversation(key).conversationId !== conversationId) return
        setLines((ls) => [...r.turns.filter((t) => !ls.some((l) => l.key === t.id)).map(turnLine), ...ls])
        setRestored((n) => n + 1)
      },
      (e: unknown) => {
        if (e instanceof APIError && e.status === 404) updateConversation(key, (c) => ({ ...c, conversationId: null }))
      },
    )
    // Runs once per conversation key; `follow` only closes over stable store callbacks.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key])

  useLayoutEffect(
    () =>
      onPrefill((target, prefilled) => {
        if (target !== key) return
        setDraftState({ key, text: prefilled })
        input.current?.focus()
        // Wait for any prefilled draft to render, then keep the caret at its end.
        requestAnimationFrame(() => {
          const el = input.current
          if (!el) return
          el.focus()
          el.setSelectionRange(el.value.length, el.value.length)
        })
      }),
    [key, onPrefill],
  )

  // A restored conversation opens at its latest turn, without moving the page.
  useEffect(() => {
    const list = thread.current
    if (restored && list) list.scrollTop = list.scrollHeight
  }, [restored])

  // Bring the newest line into view after sending or when an answer lands.
  useEffect(() => {
    if (reveal) thread.current?.lastElementChild?.scrollIntoView({ block: 'nearest', behavior: 'smooth' })
  }, [reveal])

  const send = (said: string, attached?: DeskTurnRequest['attachments']) => {
    const words = said.trim()
    if ((!words && !attached?.length) || words.length > MAX_LENGTH) return
    const saved = loadConversation(key)
    const request: DeskTurnRequest = {
      requestId: crypto.randomUUID(),
      // A new conversation gets its ID here, so lines sent together share it.
      conversationId: saved.conversationId ?? crypto.randomUUID(),
      thingId: thingId ?? null,
      text: words,
      agentId: agentFor('desk'),
      ...(attached?.length ? { attachments: attached } : {}),
    }
    // Keep the words before anything goes out, so a lost connection loses nothing.
    updateConversation(key, (c) => ({ conversationId: c.conversationId ?? request.conversationId, unanswered: [...c.unanswered, request] }))
    setLines((ls) => [...ls, { key: request.requestId, kind: 'waiting', request }])
    setReveal((n) => n + 1)
    follow(request.requestId, deliver(key, request), alive)
  }

  const chooseAttachments = (files: File[]) => {
    if (uploading) return
    const reason = files.map(checkAttachment).find(Boolean)
    if (reason) { setAttachmentError(reason); return }
    if (attachments.length + files.length > 4) { setAttachmentError('一次最多带 4 个附件，请分次发送。'); return }
    setAttachments((old) => [...old, ...files.map((file) => ({ file, externalId: crypto.randomUUID() }))])
    setAttachmentError('')
  }

  const submit = async () => {
    if (uploading || (!text.trim() && !attachments.length) || text.trim().length > MAX_LENGTH) return
    if (!attachments.length) { send(text); updateText(''); return }
    setUploading(true); setAttachmentError('')
    try {
      const refs: NonNullable<DeskTurnRequest['attachments']> = []
      // Stable upload IDs preserve originals when an interrupted send is retried.
      for (const selected of attachments) refs.push(await uploadSecretaryAttachment(selected))
      send(text, refs)
      updateText('')
      setAttachments([])
    } catch (e) {
      setAttachmentError(e instanceof Error ? e.message : '附件没传好，请重试。')
    } finally { setUploading(false) }
  }

  const retry = (line: Extract<Line, { kind: 'failed' }>) => {
    setLines((ls) => ls.map((l) => (l.key === line.key ? { key: l.key, kind: 'waiting', request: line.request } : l)))
    follow(line.key, deliver(key, line.request), alive)
  }

  /** Takes an unanswered line back into the input to reword it. */
  const reword = (line: Extract<Line, { kind: 'failed' }>) => {
    updateConversation(key, (c) => ({ ...c, unanswered: c.unanswered.filter((u) => u.requestId !== line.key) }))
    setLines((ls) => ls.filter((l) => l.key !== line.key))
    prefill(key, line.request.text)
  }

  const end = () => {
    updateConversation(key, (c) => ({ ...c, conversationId: null }))
    // Answered turns go; anything still unanswered stays so no words are lost.
    setLines((ls) => ls.filter((l) => l.kind !== 'turn'))
    setExpanded(false)
    input.current?.focus()
  }

  const edit = (title: string) => prefill(key, `改一下：${title}，`)
  const lastTurn = [...lines].reverse().find((l) => l.kind === 'turn')?.key
  const tooLong = text.trim().length > MAX_LENGTH
  const folded = variant === 'latest' && !expanded
  // Folded, only the latest line shows, plus any line without an answer yet: still thinking, or unsent and needing the user.
  const shown = folded ? lines.filter((l, i) => i === lines.length - 1 || l.kind !== 'turn') : lines

  const hasPending = shown.some((l) => l.kind === 'turn' && l.turn.auditPending)
  useEffect(() => {
    if (!hasPending) return
    const { conversationId } = loadConversation(key)
    if (!conversationId) return
    const controller = new AbortController()
    let attempts = 0
    const poll = async () => {
      attempts++
      try {
        const result = await api<DeskTurnsResponse>(
          `/v1/desk/turns?conversationId=${encodeURIComponent(conversationId)}`, undefined, 'GET', { signal: controller.signal },
        )
        if (controller.signal.aborted || loadConversation(key).conversationId !== conversationId) return
        const completed = new Map(result.turns.filter((t) => !t.auditPending).map((t) => [t.id, t]))
        setLines((current) => current.map((line) => {
          const turn = completed.get(line.key)
          return line.kind === 'turn' && line.turn.auditPending && turn ? turnLine(turn) : line
        }))
      } catch {
        // A transient history error must leave the original reply intact.
      }
      if (!controller.signal.aborted && attempts < 4) timer = window.setTimeout(poll, 2000)
    }
    let timer = window.setTimeout(poll, 2000)
    return () => {
      controller.abort()
      window.clearTimeout(timer)
    }
  }, [key, hasPending, lastTurn])

  return (
    <section className={`sec ${thingId ? 'sec-thing' : 'sec-hall'}`} aria-label="秘书">
      {lines.length > 0 && (
        <div className="sec-thread">
          <button type="button" className="sec-close" aria-label="结束这次对话" title="结束这次对话（Esc）" onClick={end}>
            <X size={15} />
          </button>
          {variant === 'latest' && lines.length > 1 && (
            <button type="button" className="sec-expand" aria-expanded={expanded} onClick={() => setExpanded((v) => !v)}>
              {expanded ? '收起' : `展开对话（${lines.length} 轮）`}
            </button>
          )}
          <ol ref={thread} aria-live="polite" className={scrolled ? 'faded' : undefined} onScroll={(e) => setScrolled(e.currentTarget.scrollTop > 2)}>
            {shown.map((line) => (
              <li key={line.key} className={`sec-turn ${line.kind}`}>
                <p className="sec-said" title={line.kind === 'turn' ? line.turn.text : line.request.text}>
                  {line.kind === 'turn' ? line.turn.text : line.request.text}
                </p>
                {line.kind === 'waiting' && <WaitingStatus requestId={line.request.requestId} />}
                {line.kind === 'failed' && (
                  <p className="sec-status failed">
                    <span>{line.error}</span>
                    {line.retry && (
                      <button type="button" onClick={() => retry(line)}>
                        重试
                      </button>
                    )}
                    <button type="button" onClick={() => reword(line)}>
                      改
                    </button>
                  </p>
                )}
                {line.kind === 'turn' && <TurnView turn={line.turn} last={line.key === lastTurn} onSend={send} onEdit={edit} />}
              </li>
            ))}
          </ol>
        </div>
      )}
      {/* A solid dock under the input, so pinned at the bottom nothing shows through. */}
      <div className="sec-dock"
        onDragOver={(e) => { if (e.dataTransfer.types.includes('Files')) e.preventDefault() }}
        onDrop={(e) => { if (e.dataTransfer.files.length) { e.preventDefault(); chooseAttachments(Array.from(e.dataTransfer.files)) } }}
        onPaste={(e) => { if (e.clipboardData.files.length) { e.preventDefault(); chooseAttachments(Array.from(e.clipboardData.files)) } }}
      >
        {speaker && thingId && (
          <div className="sec-speaker-row">
            <RoleBadge role={speaker} compact showTitle />
            <span className="sec-speaker-hint">
              说说下一步，或一起改文档、查资料
            </span>
          </div>
        )}
        {attachments.length > 0 && <ul className="sec-attachments" aria-label="待发送的附件">
          {attachments.map((selected) => <li key={selected.externalId}><Paperclip size={14} aria-hidden="true" /><span>{selected.file.name}</span><button type="button" aria-label={`去掉附件：${selected.file.name}`} disabled={uploading} onClick={() => setAttachments((old) => old.filter((a) => a.externalId !== selected.externalId))}><X size={14} /></button></li>)}
        </ul>}
        <input ref={fileInput} type="file" multiple accept={attachmentAccept} className="visually-hidden" aria-label="选择附件" tabIndex={-1} onChange={(e) => { chooseAttachments(Array.from(e.currentTarget.files ?? [])); e.currentTarget.value = '' }} />
        <form
          className="sec-input"
          onSubmit={(e) => {
            e.preventDefault()
            void submit()
          }}
        >
          <button type="button" className="sec-attach" aria-label="添加附件" title="图片、PDF 或音频，20 MB 以内；也可以粘贴或拖进来" disabled={uploading} onClick={() => fileInput.current?.click()}><Paperclip size={18} /></button>
          <button
            type="button"
            className={`sec-attach sec-mic${voice.recording ? ' recording' : ''}`}
            aria-label={voice.recording ? '停止录音' : '语音输入'}
            aria-pressed={voice.recording}
            title={voice.recording ? '点此停止并转写' : '按住或点击语音输入，转写到当前输入框'}
            disabled={uploading || voice.transcribing}
            onClick={() => void voice.toggle()}
          >
            {voice.recording ? <Square size={15} /> : <Mic size={17} />}
          </button>
          <textarea
            ref={input}
            rows={1}
            disabled={uploading}
            value={text}
            onChange={(e) => updateText(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && (!e.shiftKey || e.metaKey || e.ctrlKey) && !e.nativeEvent.isComposing && e.keyCode !== 229) {
                e.preventDefault()
                void submit()
              } else if (e.key === 'Escape' && lines.some((l) => l.kind === 'turn')) {
                e.preventDefault()
                end()
              }
            }}
            placeholder={
              speaker
                ? thingId
                  ? `跟${speaker.name}说关于这件事的下一步…`
                  : `跟${speaker.name}说：排今天计划、拆步骤、记待办或查资料`
                : thingId
                  ? '关于这件事，说一句'
                  : '说一句：记事、问事、改安排都行'
            }
            aria-label="跟秘书说"
            aria-invalid={tooLong || undefined}
            autoComplete="off"
            enterKeyHint="send"
          />
          <button type="submit" className="sec-send" aria-label="发送" disabled={(!text.trim() && !attachments.length) || tooLong || uploading}>
            <ArrowUp size={18} strokeWidth={2.5} />
          </button>
        </form>
        {attachmentError && <p className="sec-hint" role="alert">{attachmentError}</p>}
        {voice.recording && <p className="sec-hint" role="status">正在录音，点方形按钮停止并转写…</p>}
        {voice.transcribing && <p className="sec-hint" role="status">正在转写语音…</p>}
        {uploading && <p className="sec-hint" role="status">正在上传附件…</p>}
        {tooLong && <p className="sec-hint">太长了，一次最多 {MAX_LENGTH} 字</p>}
      </div>
    </section>
  )
}
