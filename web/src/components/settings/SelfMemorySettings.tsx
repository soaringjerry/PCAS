import { useCallback, useEffect, useState } from 'react'
import { selfKindLabels, selfKinds, type SelfKind, type SelfMemory, type SelfSettings, type SelfStateCard } from '../../domain/self'
import { ago, formatDateTime } from '../../domain/time'
import { api } from '../../store/api'
import { useStore } from '../../store/context'
import { selfPath, useSelfAction } from '../../store/self'
import { useRead } from '../../store/studio'
import { useToast } from '../../store/toast'
import { SelfSource } from '../SelfHomeStrip'
import { VersionHistoryButton } from '../VersionHistorySheet'
import { Button, Field, Fold, Sheet, Switch, Tag } from '../ui'
import { CuriosityPanel, DreamPanel } from './SelfReviewPanels'

const statePath = selfPath + '/state'
const settingsPath = selfPath + '/settings'
const memoriesPath = selfPath + '/memories'

function CardEditor({ card, onClose, onSaved }: {
  card: SelfStateCard
  onClose: () => void
  onSaved: () => void
}) {
  const [mood, setMood] = useState(card.mood)
  const [recentSpark, setSpark] = useState(card.recentSpark)
  const [concerns, setConcerns] = useState(card.concerns ?? [])
  const [opinions, setOpinions] = useState(card.activeOpinions ?? [])
  const { busy, run } = useSelfAction()
  const save = () => run(async () => {
    await api(statePath, {
      mood, recentSpark,
      concerns: concerns.filter((c) => c.text.trim()),
      activeOpinions: opinions.filter((o) => o.text?.trim() || o.topic?.trim() || o.stance?.trim()),
    }, 'PUT')
    onSaved()
  })
  return (
    <div className="stack-sm">
      <Field label="心情"><input className="input" value={mood} maxLength={240} onChange={(e) => setMood(e.target.value)} /></Field>
      {concerns.map((c, i) => (
        <div className="row" key={i}>
          <input className="input grow" aria-label={'挂念 ' + (i + 1)} value={c.text} placeholder="挂念"
            onChange={(e) => setConcerns(concerns.with(i, { ...c, text: e.target.value }))} />
          <Button size="sm" variant="quiet" onClick={() => setConcerns(concerns.toSpliced(i, 1))}>移除挂念</Button>
        </div>
      ))}
      <div><Button size="sm" onClick={() => setConcerns([...concerns, { text: '' }])}>添加挂念</Button></div>
      {opinions.map((opinion, i) => (
        <div className="row" key={i}>
          {(['topic', 'stance', 'text'] as const).map((field) => {
            if (field === 'text' && opinion.text === undefined) return null
            if (field !== 'text' && opinion.text !== undefined && !opinion.topic && !opinion.stance) return null
            const label = { topic: '话题', stance: '立场', text: '观点' }[field]
            return <input key={field} className="input grow" aria-label={label + ' ' + (i + 1)} placeholder={label}
              value={opinion[field] ?? ''} onChange={(e) => setOpinions(opinions.with(i, { ...opinion, [field]: e.target.value }))} />
          })}
          <Button size="sm" variant="quiet" onClick={() => setOpinions(opinions.toSpliced(i, 1))}>移除观点</Button>
        </div>
      ))}
      <div><Button size="sm" onClick={() => setOpinions([...opinions, { topic: '', stance: '' }])}>添加观点</Button></div>
      <Field label="最近的灵感">
        <textarea className="textarea" value={recentSpark} maxLength={320} onChange={(e) => setSpark(e.target.value)} />
      </Field>
      <div className="row">
        <Button size="sm" variant="primary" disabled={busy} onClick={save}>保存小卡</Button>
        <Button size="sm" disabled={busy} onClick={onClose}>取消</Button>
      </div>
    </div>
  )
}

function StateCard({ revision }: { revision: number }) {
  const [read, refresh] = useRead(statePath, revision, () => api<SelfStateCard>(statePath))
  const [editing, setEditing] = useState(false)
  const zone = useStore().state.settings.timezone
  const card = read.phase === 'ready' ? read.value : null
  if (!card || typeof card.mood !== 'string') return (
    <div className="setting">{read.phase === 'loading' ? '正在读取小卡…' : <Button size="sm" onClick={refresh}>重新读取小卡</Button>}</div>
  )
  const saved = () => { setEditing(false); refresh() }
  return (
    <div className="sheet-pad stack-sm">
      {editing ? <CardEditor card={card} onClose={() => setEditing(false)} onSaved={saved} /> : <>
        <dl className="self-pairs">
          <dt>心情</dt><dd>{card.mood || '暂无'}</dd>
          <dt>挂念</dt><dd>{card.concerns?.map((c) => c.text).join('\n') || '暂无'}</dd>
          <dt>当前观点</dt><dd>{card.activeOpinions?.map((o) => o.text || [o.topic, o.stance].filter(Boolean).join(' · ')).join('\n') || '暂无'}</dd>
          <dt>最近的灵感</dt><dd>{card.recentSpark || '暂无'}</dd>
        </dl>
        <div className="row">
          <Button size="sm" onClick={() => setEditing(true)}>编辑小卡</Button>
          <VersionHistoryButton kind="self_state" id="self" onChanged={saved} />
        </div>
      </>}
      <div className="companion-note">
        <div className="small muted">近期心境摘要 · {card.bucketFrozenAt ? formatDateTime(card.bucketFrozenAt, zone) + ' 冻结' : '尚未冻结'}</div>
        {card.bucketSummary}
      </div>
    </div>
  )
}

function MemoryEntry({ item }: { item: SelfMemory }) {
  const zone = useStore().state.settings.timezone
  return (
    <article className="self-entry stack-sm">
      <div className="row" style={{ flexWrap: 'wrap' }}>
        <Tag tone="accent">{selfKindLabels[item.kind]}</Tag>
        {item.kind === 'curiosity_note' && <Tag>{item.sanitized ? '已净化' : '未净化'}</Tag>}
        {item.entities?.map((ent) => <Tag key={ent.id} tone="info">@{ent.name}</Tag>)}
        {item.createdAt && <time className="small muted" dateTime={item.createdAt}>{formatDateTime(item.createdAt, zone)}</time>}
      </div>
      <p>{item.text}</p>
      {item.kind === 'feedback_taste' && <dl className="self-pairs">
        <dt>起草</dt><dd>{item.draftExcerpt || '—'}</dd>
        <dt>你改成了</dt><dd>{item.ownerRevision || '—'}</dd>
        <dt>学到的分寸</dt><dd>{item.lesson || '—'}</dd>
      </dl>}
      {item.kind === 'curiosity_note' && <SelfSource url={item.sourceUrl} title={item.sourceTitle} />}
    </article>
  )
}

function AddMemory({ onSaved }: { onSaved: () => void }) {
  const [text, setText] = useState('')
  const [kind, setKind] = useState<SelfKind>('shared_experience')
  const { busy, run } = useSelfAction()
  return (
    <Fold title="手动添加记忆">
      <div className="stack-sm">
        <select className="input" aria-label="记忆类别" value={kind} onChange={(e) => setKind(e.target.value as SelfKind)}>
          {selfKinds.map((k) => <option key={k} value={k}>{selfKindLabels[k]}</option>)}
        </select>
        <textarea className="textarea" aria-label="第一人称记忆" placeholder="以她的口吻记下这段经历" value={text} onChange={(e) => setText(e.target.value)} />
        <Button size="sm" disabled={busy || !text.trim()} onClick={() => run(async () => {
          await api(memoriesPath, { text: text.trim(), kind })
          setText('')
          onSaved()
        })}>保存记忆</Button>
      </div>
    </Fold>
  )
}

function ResetMemory({ onReset }: { onReset: () => void }) {
  const [mode, setMode] = useState<'since' | 'all'>()
  const { busy, run } = useSelfAction()
  const toast = useToast()
  const reset = () => run(async () => {
    if (!mode) return
    const result = await api<{ withdrawn: number; restoredVersion: number }>(
      selfPath + '/reset', mode === 'since' ? { mode, since: ago(2) } : { mode },
    )
    setMode(undefined)
    onReset()
    if (typeof result?.withdrawn === 'number') {
      const outcome = result.restoredVersion ? '小卡已恢复至第 ' + result.restoredVersion + ' 版' : '小卡已清空'
      toast.show('已撤回 ' + result.withdrawn + ' 条自我记忆，' + outcome)
    }
  })
  return (
    <div className="self-entry stack-sm">
      <strong>后悔药</strong>
      {mode ? <>
        <p role="alert">
          {mode === 'all' ? '将撤回全部自我记忆并清空小卡。' : '将撤回过去 48 小时新增的自我记忆，并恢复此前的小卡。若没有更早版本，小卡将清空。'}
          你的事实档案和外部资料完全不受影响。小卡历史版本会保留，撤回的记忆无法在这里恢复。
        </p>
        <div className="row">
          <Button size="sm" variant="danger" disabled={busy} onClick={reset}>{mode === 'all' ? '确认清空' : '确认撤回'}</Button>
          <Button size="sm" disabled={busy} onClick={() => setMode(undefined)}>取消</Button>
        </div>
      </> : <div className="row">
        <Button size="sm" onClick={() => setMode('since')}>撤回最近 2 天</Button>
        <Button size="sm" variant="danger" onClick={() => setMode('all')}>清空全部自我记忆</Button>
      </div>}
    </div>
  )
}

function Memories({ revision, onReset }: { revision: number; onReset: () => void }) {
  const [kind, setKind] = useState<SelfKind | ''>('')
  const [search, setSearch] = useState('')
  const [q, setQuery] = useState('')
  useEffect(() => {
    const timer = window.setTimeout(() => setQuery(search.trim()), 220)
    return () => window.clearTimeout(timer)
  }, [search])
  const path = memoriesPath + '?' + new URLSearchParams({ kind, q, limit: '50' })
  const [read, retry] = useRead(path, revision, async () => (await api<{ items: SelfMemory[] }>(path)).items ?? [])
  return (
    <section className="section stack-sm">
      <h2 className="section-title">她的第一人称记忆</h2>
      <p className="companion-note">来源单独标记 · 挂载在共享人物与项目节点下（一跳即止、不当跳板外连）· 不混入你的客观画像与交接单</p>
      <Sheet>
        <div className="sheet-pad stack-sm">
          <div className="row" role="group" aria-label="筛选自我记忆">
            <Button size="sm" aria-pressed={!kind} onClick={() => setKind('')}>全部</Button>
            {selfKinds.map((k) => <Button key={k} size="sm" aria-pressed={kind === k} onClick={() => setKind(k)}>{selfKindLabels[k]}</Button>)}
          </div>
          <input className="input" type="search" aria-label="搜索自我记忆" placeholder="搜索自我记忆" value={search} onChange={(e) => setSearch(e.target.value)} />
        </div>
        <div className="self-entries" aria-live="polite">
          {read.phase === 'loading' ? <div className="self-entry muted">正在查找…</div>
            : read.phase === 'failed' ? <Button size="sm" onClick={retry}>重新读取记忆</Button>
            : read.value.length ? read.value.map((item) => <MemoryEntry key={item.id} item={item} />)
            : <div className="self-entry muted">暂无匹配的记忆。</div>}
        </div>
        <AddMemory onSaved={() => { setKind(''); setSearch(''); setQuery(''); retry() }} />
        <ResetMemory onReset={onReset} />
      </Sheet>
    </section>
  )
}

export function SelfMemorySettings() {
  const [read, retry] = useRead(settingsPath, 0, () => api<SelfSettings>(settingsPath))
  const [saved, setSaved] = useState<SelfSettings>()
  const [reset, setReset] = useState(0)
  const [revision, setRevision] = useState(0)
  const refresh = useCallback(() => setRevision((v) => v + 1), [])
  const { busy, run } = useSelfAction()
  const settings = saved ?? (read.phase === 'ready' ? read.value : null)
  if (!settings?.activeSkinId) return read.phase === 'loading' ? <p>正在读取设置…</p> : <Button onClick={retry}>重新读取自我意识设置</Button>

  const save = (patch: Partial<SelfSettings>) => run(async () => {
    // The endpoint replaces the entire record, including project skin bindings.
    const next = await api<SelfSettings>(settingsPath, { ...settings, ...patch }, 'PUT')
    if (!next?.activeSkinId) throw new Error('Missing settings')
    setSaved(next)
  })
  const controls = { settings, busy, save, refresh }
  const tailLabel = '把近期心境小摘要挂进对话动态尾部（每 6 小时冻结一次，不破前缀缓存）'
  return (
    <div className="stack companion-settings">
      <section className="section stack-sm">
        <h2 className="section-title">当前心情与挂念小卡</h2>
        <Sheet>
          <StateCard key={reset} revision={revision} />
          <div className="setting">
            <span className="setting-text">{tailLabel}</span>
            <Switch label={tailLabel} checked={settings.moodTailEnabled} disabled={busy} onChange={(moodTailEnabled) => save({ moodTailEnabled })} />
          </div>
        </Sheet>
      </section>
      <Memories key={reset} revision={revision} onReset={() => setReset((n) => n + 1)} />
      <DreamPanel {...controls} />
      <CuriosityPanel {...controls} />
    </div>
  )
}
