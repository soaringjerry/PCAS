import { SourceSheet } from '../components/SourceSheet'
import { api } from '../store/api'
import { useCallback, useEffect, useState } from 'react'
import { Link } from 'react-router'
import { ChevronRight, Upload } from 'lucide-react'
import { SideSheet } from '../components/Overlay'
import { Button, Sheet, Tag } from '../components/ui'
import { sourceStatusLabel } from '../domain/labels'
import { formatAgo, formatShortWhen } from '../domain/time'
import type { Source } from '../domain/types'
import { useStore } from '../store/context'

const sourceKindMark: Record<Source['kind'], string> = { said: '说', note: '记', capture: '记', telegram: 'T', import: '聊', email: '邮', connector: '接', file: '文' }
const sourceKindText: Record<Source['kind'], string> = { said: '你在这里说过的每一句', note: '手动添加记忆时写下的', capture: '随手记下的', telegram: '发给机器人的消息', import: '导入的聊天记录', email: '同步或导入的邮件', connector: '实时接入通道同步的内容', file: '单份资料' }
const roleText: Record<string, string> = { user: '你', assistant: 'AI', system: '系统', tool: '工具' }

interface SourceItem { id: string; title: string; excerpt: string; role?: string; at: string }

/** The originals behind one library entry, newest first, a page at a time. */
function SourceGroupSheet({ group, onOpen, onClose }: { group: Source; onOpen: (id: string) => void; onClose: () => void }) {
  const { state } = useStore()
  const [items, setItems] = useState<SourceItem[]>([])
  const [next, setNext] = useState('')
  const [busy, setBusy] = useState(true)
  const [error, setError] = useState('')
  const [typed, setTyped] = useState('')
  const [find, setFind] = useState('')
  // Search a moment after typing stops, not on every key.
  useEffect(() => {
    const t = window.setTimeout(() => setFind(typed.trim()), 300)
    return () => window.clearTimeout(t)
  }, [typed])
  const load = useCallback(async (cursor: string) => {
    setBusy(true); setError('')
    try {
      const page = await api<{ items: SourceItem[]; next: string }>(`/v1/workspace/source-groups/${encodeURIComponent(group.id)}/items?limit=50${find ? `&q=${encodeURIComponent(find)}` : ''}${cursor ? `&cursor=${encodeURIComponent(cursor)}` : ''}`)
      setItems((old) => (cursor ? [...old, ...page.items] : page.items))
      setNext(page.next)
    } catch (e) { setError(e instanceof Error ? e.message : '没读到，请重试') } finally { setBusy(false) }
  }, [group.id, find])
  // The list is fetched after the sheet opens; nothing is shown from a previous entry.
  // eslint-disable-next-line react-hooks/set-state-in-effect
  useEffect(() => { void load('') }, [load])
  return (
    <SideSheet title={group.name} top={<span className="tiny muted">共 {group.itemCount} 条，新的在前</span>} onClose={onClose}>
      {group.itemCount > 10 && <input className="input" type="search" aria-label="在这里面搜" placeholder="搜这里面的字…" value={typed} onChange={(e) => setTyped(e.target.value)} />}
      <div className="list">
        {items.map((item) => (
          <button key={item.id} type="button" className="item source-item" onClick={() => onOpen(item.id)} aria-label={`查看原文：${[item.title, item.excerpt].filter(Boolean).join(' · ')}`}>
            <div className="grow stack-sm" style={{ gap: 4 }}>
              <span className="item-title">{item.excerpt || item.title || '（没有文字）'}</span>
              <div className="meta" style={{ marginTop: 0 }}>
                {item.role && roleText[item.role] && <span>{roleText[item.role]}</span>}
                {group.kind === 'import' && item.title && <span>{item.title}</span>}
                <span>{formatShortWhen(item.at, state.settings.timezone ?? 'UTC')}</span>
              </div>
            </div>
            <ChevronRight size={14} />
          </button>
        ))}
      </div>
      {error && <p className="form-error" role="alert">{error}</p>}
      {!busy && !error && items.length === 0 && <p className="hall-empty">{find ? '没有搜到。' : '这里现在没有内容。'}</p>}
      {(next || busy) && <Button disabled={busy} onClick={() => void load(next)}>{busy ? '正在读取…' : '再看 50 条'}</Button>}
    </SideSheet>
  )
}

export function SourcesTab() {
  const [sourceId, setSourceId] = useState<string | null>(null)
  const [group, setGroup] = useState<Source | null>(null)
  const { state } = useStore()
  const failed = state.jobs.filter((j) => j.status === 'failed').length
  const active = state.jobs.filter((j) => j.status === 'running' || j.status === 'queued' || j.status === 'waiting').length
  return (
    <div className="stack">
      <div className="spread">
        <p className="small muted">资料从哪来。同一个出处的合在一起，点开再逐条看。</p>
        <Link className="btn btn-primary btn-sm" to="/inputs?tab=import">
          <Upload size={14} /> 导入资料
        </Link>
      </div>
      {sourceId && <SourceSheet id={sourceId} onClose={() => setSourceId(null)} />}
      {group && <SourceGroupSheet group={group} onOpen={setSourceId} onClose={() => setGroup(null)} />}
      {state.sources.length === 0 && <p className="hall-empty">还没有资料。跟秘书说话、导入聊天记录或文件之后，会出现在这里。</p>}
      <div className="sources-grid">
        {state.sources.map((s) => (
          <button key={s.id} type="button" className="source-card" onClick={() => (s.single ? setSourceId(s.id) : setGroup(s))} aria-label={s.single ? `查看原文：${s.name}` : `查看：${s.name}，共 ${s.itemCount} 条`}>
            <div className="source-card-head">
              <span className={`stamp kind-${s.kind}`}>{sourceKindMark[s.kind] ?? s.name.slice(0, 1)}</span>
              <div className="grow">
                <div className="source-name">{s.name}</div>
                <div className="tiny muted">{sourceKindText[s.kind]}</div>
              </div>
              {s.status !== 'connected' && <Tag tone={sourceStatusLabel[s.status].tone}>{sourceStatusLabel[s.status].text}</Tag>}
            </div>
            {s.note && <p className="source-note">{s.note}</p>}
            <div className="source-card-foot">
              {!s.single && <span>{s.itemCount} 条</span>}
              {s.lastSyncAt && <span>{s.single ? `${formatAgo(s.lastSyncAt, state.settings.timezone ?? 'UTC')}更新` : `最近 ${formatAgo(s.lastSyncAt, state.settings.timezone ?? 'UTC')}`}</span>}
              <span className="source-open">
                {s.single ? '查看原文' : '逐条查看'}
                <ChevronRight size={13} />
              </span>
            </div>
          </button>
        ))}
      </div>

      {(failed > 0 || active > 0 || state.jobs.length > 0) && (
        <Sheet>
          <div className="setting">
            <div className="setting-text">
              <div className="ink">
                {failed > 0 ? `后台处理有 ${failed} 项失败` : active > 0 ? `后台正在处理 ${active} 项资料` : '后台处理记录与阶段状态'}
              </div>
              <div className="small muted">后台任务队列、小时限额与失败重试已统一归入观察面板。</div>
            </div>
            <Link className="btn btn-sm" to="/observe?tab=background">
              去观察面板查看
            </Link>
          </div>
        </Sheet>
      )}
    </div>
  )
}
