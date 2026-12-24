import { useCallback, useEffect, useState } from 'react'
import { api } from '../../../store/api'
import { DRAWER_LABEL, isReplayDetailKey, type ReplayDrawer } from './types'

type ProtectedDrawer = 'private' | 'vault'
type Citation = { title?: string; version: number; excerpt: string; stance: 'supports' | 'refutes' }
type Original = {
  kind: string
  drawer: ReplayDrawer
  version: number
  title?: string
  text: string
  sources: Citation[]
}
type GuardItem = { detailKey: string; kind: string; source: 'recorded' | 'current' }
type Guard = { recordedCount: number; currentCount: number; items: GuardItem[] }

function object(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}
function count(value: unknown): value is number {
  return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0
}
function text(value: unknown): value is string {
  return typeof value === 'string' && !!value.trim()
}

function original(raw: unknown, protectedDrawer?: ProtectedDrawer): Original | undefined {
  if (!object(raw) || !text(raw.kind) || !count(raw.version) || (!text(raw.text) && !text(raw.title))) return
  const { drawer, kind, version, title } = raw
  // Authorization is enforced by the server. Still reject a changed drawer
  // rather than displaying newly protected content through a regular request.
  if (protectedDrawer ? drawer !== protectedDrawer : drawer !== 'public' && drawer !== 'work') return
  const sources: Citation[] = []
  if (Array.isArray(raw.sources))
    for (const item of raw.sources) {
      if (
        !object(item) ||
        (!text(item.excerpt) && !text(item.title)) ||
        !count(item.version) ||
        (item.stance !== 'supports' && item.stance !== 'refutes')
      )
        continue
      sources.push({
        title: text(item.title) ? item.title : undefined,
        version: item.version,
        stance: item.stance,
        excerpt: text(item.excerpt) ? item.excerpt : '',
      })
    }
  return {
    drawer: drawer as ReplayDrawer,
    kind,
    version,
    title: text(title) ? title : undefined,
    text: text(raw.text) ? raw.text : '',
    sources,
  }
}

function guard(raw: unknown, drawer: ProtectedDrawer): Guard | undefined {
  if (
    !object(raw) ||
    raw.drawer !== drawer ||
    !count(raw.recordedCount) ||
    !count(raw.currentCount) ||
    !Array.isArray(raw.items)
  )
    return
  const items: GuardItem[] = []
  for (const item of raw.items) {
    if (
      !object(item) ||
      !isReplayDetailKey(item.detailKey) ||
      !text(item.kind) ||
      !Object.hasOwn(category, item.kind) ||
      (item.source !== 'current' && item.source !== 'recorded')
    )
      continue
    items.push({ detailKey: item.detailKey, kind: item.kind, source: item.source })
  }
  return { recordedCount: raw.recordedCount, currentCount: raw.currentCount, items }
}

type ReadState<T> = { value: T } | { status: number } | null

// The owner body exists only in the mounted reader. Never put it in the
// playback projection, history, browser storage, query string or export.
function useRead<T>(read: (signal: AbortSignal) => Promise<T | undefined>) {
  const [state, setState] = useState<ReadState<T>>(null)
  const [attempt, setAttempt] = useState(0)
  useEffect(() => {
    const controller = new AbortController()
    const { signal } = controller
    async function load() {
      if (signal.aborted) return
      try {
        const value = await read(signal)
        if (!signal.aborted) setState(value === undefined ? { status: 404 } : { value })
      } catch (error) {
        if (!signal.aborted) setState({ status: object(error) && count(error.status) ? error.status : 0 })
      }
    }
    queueMicrotask(load)
    return () => controller.abort()
  }, [read, attempt])
  return {
    state,
    retry: () => {
      setState(null)
      setAttempt((v) => v + 1)
    },
  }
}

function ReadStatus({ status, retry, list }: { status?: number; retry: () => void; list?: boolean }) {
  if (status === undefined) return <p role="status">{list ? '正在核对受保护的条目…' : '正在读取原文…'}</p>
  const message =
    status === 401
      ? '登录已失效，请重新登录。'
      : status === 403
        ? '当前账号无权查看这项内容。'
        : status === 404 || status === 409
          ? list
            ? '没有可核对的条目明细，仅能查看已记录的数量。'
            : '无法核对本次使用的原版本，记录可能已变更、删除或不再可见。'
          : '暂时无法读取，请检查连接后重试。'
  return (
    <div role="status">
      <p>{message}</p>
      {(!status || status >= 500 || status === 429) && (
        <button type="button" onClick={retry}>
          重试
        </button>
      )}
    </div>
  )
}

const path = (usageId: string) => '/v1/workspace/usage/calls/' + encodeURIComponent(usageId) + '/replay'

export function ReplayOriginal({
  usageId,
  detailKey,
  protectedDrawer,
}: {
  usageId: string
  detailKey: string
  protectedDrawer?: ProtectedDrawer
}) {
  const load = useCallback(
    async (signal: AbortSignal) => {
      if (!usageId || !isReplayDetailKey(detailKey)) return
      const body = protectedDrawer ? { detailKey, reveal: true } : { detailKey }
      return original(await api<unknown>(path(usageId) + '/memory', body, 'POST', { signal }), protectedDrawer)
    },
    [usageId, detailKey, protectedDrawer],
  )
  const { state, retry } = useRead(load)
  if (!state || 'status' in state) return <ReadStatus status={state?.status} retry={retry} />
  const doc = state.value
  return (
    <section className="rp-original" aria-label="记忆原文" data-privacy-drawer={doc.drawer}>
      <div className="mem-text">
        {doc.title && doc.title !== doc.text && <strong>{doc.title}</strong>}
        {doc.text ? <p className="rp-original-text">{doc.text}</p> : <p>此版本未保存可读正文。</p>}
        <span className="rp-provenance">
          {DRAWER_LABEL[doc.drawer]} · 版本 {doc.version}
        </span>
        {doc.sources.length > 0 && (
          <details>
            <summary>来源片段 · {doc.sources.length}</summary>
            {doc.sources.map((source, i) => (
              <div className="rp-source-citation" key={i}>
                <span className="rp-provenance">
                  {source.stance === 'supports' ? '支持' : '反驳'} · 版本 {source.version}
                </span>
                {source.title && <strong>{source.title}</strong>}
                <p>{source.excerpt || '来源仅有标题，未记录片段。'}</p>
              </div>
            ))}
          </details>
        )}
      </div>
    </section>
  )
}

const category: Record<string, string> = {
  claim: '记忆',
  source: '原件',
  entity: '实体',
  chunk: '片段',
  episode: '事件',
  summary: '摘要',
}

type Counts = { drawer: ProtectedDrawer; recordedCount: number; currentCount: number }
function GuardSummary({ drawer, recordedCount, currentCount }: Counts) {
  return (
    <>
      {recordedCount > 0 && (
        <p>
          当时过滤 {recordedCount} 次。{drawer === 'vault' ? '保险箱规则禁止外发。' : '隐私规则阻止后续使用。'}
        </p>
      )}
      {currentCount > 0 && <p>回看时隐藏 {currentCount} 条引用。当时是否拦截未知。</p>}
    </>
  )
}

function GuardContents({ usageId, drawer, data }: { usageId: string; drawer: ProtectedDrawer; data: Guard }) {
  const { items, recordedCount, currentCount } = data
  const [open, setOpen] = useState<Set<string>>(new Set())
  useEffect(() => {
    const hide = () => setOpen(new Set())
    const visibility = () => {
      if (document.hidden) hide()
    }
    document.addEventListener('visibilitychange', visibility)
    window.addEventListener('pagehide', hide)
    return () => {
      document.removeEventListener('visibilitychange', visibility)
      window.removeEventListener('pagehide', hide)
    }
  }, [])
  const all = items.length > 0 && items.every((item) => open.has(item.detailKey))
  const toggle = (id: string) =>
    setOpen((old) => {
      const next = new Set(old)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  return (
    <>
      <GuardSummary {...{ drawer, recordedCount, currentCount }} />
      {items.length ? (
        <>
          {items.length > 1 && (
            <div className="rp-guard-heading">
              <strong>可核对条目 · {items.length}</strong>
              <button type="button" onClick={() => setOpen(all ? new Set() : new Set(items.map((x) => x.detailKey)))}>
                {all ? '隐藏全部原文' : '查看全部原文'}
              </button>
            </div>
          )}
          <span className="rp-provenance">仅限授权查看，原文不送模型或导出。</span>
          {items.map((item, i) => {
            const shown = open.has(item.detailKey)
            return (
              <div key={item.source + item.detailKey} className="rp-guard-item">
                <div className="rp-guard-heading">
                  <span>
                    {i + 1} · {category[item.kind] ?? '条目'} · {item.source === 'recorded' ? '当时过滤' : '回看时隐藏'}
                  </span>
                  <button type="button" aria-expanded={shown} onClick={() => toggle(item.detailKey)}>
                    {shown ? '隐藏原文' : '查看原文'}
                  </button>
                </div>
                {shown && <ReplayOriginal usageId={usageId} detailKey={item.detailKey} protectedDrawer={drawer} />}
              </div>
            )
          })}
        </>
      ) : (
        <p>本次没有可核对的具体条目。统计次数无法还原原文。</p>
      )}
    </>
  )
}

function GuardList({ usageId, ...counts }: Counts & { usageId: string }) {
  const { drawer } = counts
  const load = useCallback(
    async (signal: AbortSignal) =>
      guard(await api<unknown>(path(usageId) + '/guard/' + drawer, undefined, 'GET', { signal }), drawer),
    [usageId, drawer],
  )
  const { state, retry } = useRead(load)
  return !state || 'status' in state ? (
    <>
      <GuardSummary {...counts} />
      <ReadStatus list status={state?.status} retry={retry} />
    </>
  ) : (
    <GuardContents usageId={usageId} drawer={drawer} data={state.value} />
  )
}

export function ProtectedMemories({ usageId, ...counts }: Counts & { usageId: string | null }) {
  return (
    <section className="rp-evidence rp-guard" aria-label="受保护的记忆">
      {usageId ? (
        <GuardList usageId={usageId} {...counts} key={usageId + counts.drawer} />
      ) : (
        <>
          <GuardSummary {...counts} />
          <p>离线回放不包含受保护的条目明细或原文。</p>
        </>
      )}
    </section>
  )
}

// A tool read is a terminal self-memory event. Query its own receipt only,
// never a present-day neighbouring entry or a similarly worded diary.
export function ReplayDiary({ usageId, round }: { usageId: string; round: number }) {
  const load = useCallback(
    async (signal: AbortSignal) => {
      if (!Number.isSafeInteger(round) || round < 1) return
      const result = await api<unknown>(path(usageId) + '/diary/' + round, undefined, 'GET', { signal })
      if (!object(result) || result.round !== round || !Array.isArray(result.items)) return
      const entries: { title?: string; version: number; text: string }[] = []
      for (const item of result.items) {
        if (!object(item) || !count(item.version) || item.version < 1 || !text(item.text)) return
        entries.push({ title: text(item.title) ? item.title : undefined, version: item.version, text: item.text })
      }
      return entries
    },
    [usageId, round],
  )
  const { state, retry } = useRead(load)
  return (
    <section className="rp-evidence rp-diary" aria-label="日记原文">
      <span className="rp-provenance">第 {round} 轮 · 助手日记</span>
      {!state || 'status' in state ? (
        <ReadStatus status={state?.status} retry={retry} />
      ) : state.value.length === 0 ? (
        <p>这次翻阅没有命中日记。</p>
      ) : (
        state.value.map((item, i) => (
          <div key={i} className="rp-original">
            {item.title && item.title !== item.text && <strong>{item.title}</strong>}
            <p className="rp-original-text">{item.text}</p>
            <span className="rp-provenance">自我记忆 · 版本 {item.version}</span>
          </div>
        ))
      )}
    </section>
  )
}
