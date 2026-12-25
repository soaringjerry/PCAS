import { useStore } from '../store/context'
import { useToast } from '../store/toast'
import { formatTimestamp } from '../domain/time'
import type { PrivacyDrawer } from '../domain/types'
import { MemorySummary } from './MemorySummary'
import { ConversationContext } from './ConversationContext'
import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { CircleAlert, Download, FileText } from 'lucide-react'
import { api } from '../store/api'
import { SideSheet } from './Overlay'
import { Seg, Spinner, Tag } from './ui'

const DRAWER_LABELS: Record<PrivacyDrawer, string> = { public: '公开', work: '工作', private: '私人', vault: '保险箱' }

// How a text that was read out of an original came to be, in plain words.
const READ_BY: Record<string, string> = { vision: '模型读图', transcript: '录音转写', ocr: '图片识别', extracted: '文件提取' }

/** Where the cited passage sits in the text; nothing when it is not there word for word, or is all there is. */
function locate(text: string, excerpt?: string): [string, string, string] | null {
  const passage = excerpt?.replace(/^[…\s]+|[…\s]+$/g, '')
  if (!passage) return null
  const at = text.indexOf(passage)
  if (at < 0 || passage.length >= text.trim().length) return null
  return [text.slice(0, at), passage, text.slice(at + passage.length)]
}

/** The text itself, scrolling inside the sheet and opened at the cited passage. */
function Words({ text, excerpt }: { text: string; excerpt?: string }) {
  const box = useRef<HTMLPreElement>(null)
  const parts = locate(text, excerpt)
  useLayoutEffect(() => {
    const el = box.current
    const mark = el?.querySelector('mark')
    // A couple of lines stay above the passage, so it reads in context.
    if (el && mark) el.scrollTop += mark.getBoundingClientRect().top - el.getBoundingClientRect().top - 48
  }, [text, excerpt])
  return <pre ref={box} className="source-text source-words" tabIndex={0}>{parts ? <>{parts[0]}<mark>{parts[1]}</mark>{parts[2]}</> : text}</pre>
}

interface SourceResult { context?: { conversation?: string }; derived: { id: string; version: number }[]; source: { id: string; version: number; title: string; text: string; recorded_at: string; has_attachment: boolean; attachment_missing: boolean; representation: string; privacy_drawer?: PrivacyDrawer; privacy_manual?: boolean; sensitivity_score?: number }; processing: { id: string; stage: string; state: string; error_code?: string; method?: string }[] }
/**
 * The library opens a record with its version, processing state and summary.
 * Opened from a conversation (`conversation` given), it shows what was said and
 * little else: the text first, at the passage the card quoted when it has one.
 */
export function SourceSheet({ id, version, onClose, conversation }: { id: string; version?: number; onClose: () => void; conversation?: { excerpt?: string; requireConversation?: boolean } }) {
  const { state, dispatch } = useStore()
  const toast = useToast()
  const [data, setData] = useState<SourceResult | null>(null)
  const [error, setError] = useState('')
  const [derived, setDerived] = useState<{ id: string; version: number } | null>(null)
  const load = useCallback(() => {
    let alive = true
    api<SourceResult>(`/v1/memory/sources/${encodeURIComponent(id)}${version ? `?version=${version}` : ''}`)
      .then((res) => { if (alive) setData(res) }).catch((e: Error) => { if (alive) setError(e.message) })
    return () => { alive = false }
  }, [id, version])
  useEffect(() => load(), [load])
  const handleDrawerChange = (drawer: PrivacyDrawer) => {
    if (!data) return
    const wasVault = data.source.privacy_drawer === 'vault'
    void dispatch({ type: 'setMemoryPrivacyDrawer', id: data.source.id, drawer }).then((ok) => {
      if (!ok) return
      setData((cur) => cur ? { ...cur, source: { ...cur.source, privacy_drawer: drawer, privacy_manual: true } } : cur)
      toast.show(wasVault && drawer !== 'vault' ? `已移入「${DRAWER_LABELS[drawer]}」抽屉，并重新排队处理` : `已移入「${DRAWER_LABELS[drawer]}」抽屉`)
      load()
    })
  }
  const methods = [...new Set(data?.processing.map((job) => job.method).filter((method): method is string => !!method) ?? [])]
  const pending = data?.processing.filter((job) => job.state !== 'done') ?? []
  if (conversation && (!conversation.requireConversation || data?.context?.conversation)) {
    const readBy = data && data.source.representation !== 'original' ? READ_BY[data.source.representation] : undefined
    return <SideSheet title={data?.source.title || '原话'} onClose={onClose} top={data && <span className="tiny muted">记录于 {formatTimestamp(data.source.recorded_at, state.settings.timezone ?? 'UTC')}</span>}>
      {error && <p className="form-error" role="alert"><CircleAlert size={14} />{error}</p>}
      {!data && !error && <p className="row muted"><Spinner />读取中…</p>}
      {data && <div className="source-read">
        {data.source.text ? <Words text={data.source.text} excerpt={conversation.excerpt} /> : <p className="tiny muted">这份原件里没有能直接显示的文字。</p>}
        {data.context?.conversation && <ConversationContext key={`${id}:${data.source.version}`} id={id} version={data.source.version} />}
        {data.source.attachment_missing && <p className="callout callout-danger" role="alert"><CircleAlert size={15} />原件现在打不开，这段文字代替不了原件；请检查附件存放的地方。</p>}
        {data.source.representation !== 'original' && <p className="callout">这段文字是从原件里读出来的{readBy ? `（${readBy}）` : ''}，可能有出入，请对照原件。</p>}
        {(data.source.has_attachment && !data.source.attachment_missing || data.derived.length > 0) && <div className="row">
          {data.source.has_attachment && !data.source.attachment_missing && <a className="btn btn-sm" href={`/v1/memory/sources/${id}/attachment?version=${data.source.version}`}><Download size={14} />下载原件</a>}
          {data.derived.map((ref) => <button type="button" className="btn btn-sm" key={ref.id} onClick={() => setDerived(ref)}><FileText size={14} />看从原件里读出来的文字</button>)}
        </div>}
      </div>}
      {derived && <SourceSheet id={derived.id} version={derived.version} conversation={conversation} onClose={() => setDerived(null)} />}
    </SideSheet>
  }
  return <SideSheet title={data?.source.title ?? '来源原文'} onClose={onClose} top={data && <><Tag>第 {data.source.version} 版</Tag><span className="tiny muted">记录于 {formatTimestamp(data.source.recorded_at, state.settings.timezone ?? 'UTC')}</span></>}>
    {error && <p className="form-error" role="alert"><CircleAlert size={14} />{error}</p>}
    {!data && !error && <p className="row muted"><Spinner />读取中…</p>}
    {data && <div className="stack">
      {data.source.privacy_drawer && (
        <div className="stack-sm">
          <div className="spread" style={{ gap: 8, flexWrap: 'wrap' }}>
            <h3 className="sheet-subtitle" style={{ margin: 0 }}>隐私锁抽屉</h3>
            <div className="row small muted" style={{ gap: 6 }}>
              {typeof data.source.sensitivity_score === 'number' && (
                <span>敏感分 {data.source.sensitivity_score.toFixed(2)}</span>
              )}
              {data.source.privacy_manual && <Tag tone="info">手动锁定</Tag>}
            </div>
          </div>
          <Seg<PrivacyDrawer>
            label="来源隐私抽屉"
            value={data.source.privacy_drawer}
            onChange={handleDrawerChange}
            items={[
              { value: 'public', label: '公开' },
              { value: 'work', label: '工作' },
              { value: 'private', label: '私人' },
              { value: 'vault', label: '保险箱' },
            ]}
          />
          {data.source.privacy_drawer === 'vault' && (
            <p className="tiny muted">保险箱内容严禁发往云端模型，仅限本地模型处理；如需改由云端处理，切回「私人」或「工作」抽屉后系统会自动重新排队。</p>
          )}
        </div>
      )}
      {methods.length > 0 && <p className="note">读取方式：{methods.map((method) => READ_BY[method] ?? method).join('、')}</p>}
      {(pending.length > 0 || data.source.attachment_missing || data.source.representation !== 'original') && <div className="stack-sm">
        {pending.length > 0 && <div className="row">{pending.map((job) => <Tag key={job.id} tone={job.error_code ? 'danger' : 'info'}>{job.stage}：{job.state}{job.error_code ? `（${job.error_code}）` : ''}</Tag>)}</div>}
        {data.source.attachment_missing && <p className="callout callout-danger" role="alert"><CircleAlert size={15} />原件当前不可用，解析文本不能代替原件；请核对附件存储。</p>}
        {data.source.representation !== 'original' && <p className="callout">这是解析文本（{data.source.representation}），请结合原件核对。</p>}
      </div>}
      {(data.source.has_attachment && !data.source.attachment_missing || data.derived.length > 0) && <div className="row">
        {data.source.has_attachment && !data.source.attachment_missing && <a className="btn btn-sm" href={`/v1/memory/sources/${id}/attachment?version=${data.source.version}`}><Download size={14} />下载原件</a>}
        {data.derived.map((ref) => <button type="button" className="btn btn-sm" key={ref.id} onClick={() => setDerived(ref)}><FileText size={14} />展开解析文本</button>)}
      </div>}
      <MemorySummary id={data.source.id} version={data.source.version} />
      {data.context?.conversation && <ConversationContext key={`${id}:${data.source.version}`} id={id} version={data.source.version} />}
      <details><summary>展开原文</summary><pre className="source-text">{data.source.text}</pre></details></div>}
    {derived && <SourceSheet id={derived.id} version={derived.version} onClose={() => setDerived(null)} />}
  </SideSheet>
}
