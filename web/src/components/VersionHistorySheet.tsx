import { useState } from 'react'
import { History } from 'lucide-react'
import { formatDateTime } from '../domain/time'
import { useStore } from '../store/context'
import { useToast } from '../store/toast'
import {
  resolveConflict, restoreVersion, useConflicts, useVersionDiff, useVersions,
  type Attribution, type Conflict, type Resolution, type Version, type VersionTarget,
} from '../store/versions'
import { SideSheet } from './Overlay'
import { Button, Tag } from './ui'
import '../styles/version-history.css'

const actors = { user: '你', secretary: '秘书', deputy: '副手', ai: 'AI', system: '系统', import: '导入', mcp: 'MCP 终端' }
const objects = { work_item: '事项', project_handover: '项目交接', global_handover: '交接说明', claim: '记忆', entity: '实体', self_state: '心情与挂念', memory_privacy: '隐私锁抽屉' }
const reasons: Record<string, string> = {
  self_state_update: '编辑小卡', self_reset_since: '撤回近期记忆', self_reset_all: '清空自我记忆',
  baseline: '初始记录', handover_refresh: '刷新交接', insert: '新建', update: '更新',
  resolve_custom: '手动合并', resolve_incoming: '采用并发修改', retirement_change: '更新退役状态',
  entity_visibility: '调整可见性', undo_curation: '撤销整理',
}
const marks = { equal: '', add: '增', delete: '删', change: '改' }
const fields: Record<string, string> = {
  entityType: '实体类型', value: '记忆内容', name: '名称', predicate: '属性',
  disambiguation: '消歧信息', category: '分类', durable: '长期有效', memoryLayer: '记忆层',
  retired: '退役状态', retiredReason: '退役原因', retiredBy: '后续记忆',
  mood: '心情', recentSpark: '最近的灵感', bucketSummary: '心境摘要', concerns: '挂念', activeOpinions: '当前观点',
  title: '标题', status: '状态', due: '截止时间', scheduled: '安排时间', projectId: '所属项目',
  urgent: '紧急', estimatedHours: '预计小时', notes: '说明', body: '内容', goal: '目标', checklist: '子步骤',
  privacyDrawer: '所属抽屉', privacyManual: '手动锁定', sensitivityScore: '敏感度打分',
}

function Origin({ meta }: { meta: Attribution }) {
  return (
    <>
      <span className="vh-actor">{actors[meta.actor]}</span>
      {meta.reason && <span className="ver-by">{reasons[meta.reason] ?? meta.reason}</span>}
      {meta.triggerQuote && <span className="vh-quote">因这句话修改「{meta.triggerQuote}」</span>}
    </>
  )
}

function Resolver({ conflict: c, busy, onResolve }: {
  conflict: Conflict
  busy: boolean
  onResolve: (choice: Resolution, text?: string) => void
}) {
  const [editing, setEditing] = useState(false)
  const [text, setText] = useState(c.currentCandidate.text)
  return (
    <section className="vh-conflict stack-sm">
      <strong>待处理 · {fields[c.fieldPath.split('.')[0]] ?? c.fieldPath}</strong>
      <details><summary>查看第 {c.baseVersion} 版原文</summary><p>{c.baseText || '（空）'}</p></details>
      <div className="vh-pair">
        {[c.currentCandidate, c.incomingCandidate].map((candidate, i) => (
          <div className="vh-candidate" key={i}>
            <strong>{i === 0 ? 'A · 当前版本' : 'B · 并发修改候选'}</strong>
            <div className="row"><Origin meta={candidate} /></div>
            <p>{candidate.text || '（删除内容）'}</p>
          </div>
        ))}
      </div>
      <div className="row">
        <Button size="sm" disabled={busy} onClick={() => onResolve('current')}>保留当前</Button>
        <Button size="sm" disabled={busy} onClick={() => onResolve('incoming')}>采用此候选</Button>
        <Button size="sm" disabled={busy} aria-expanded={editing} onClick={() => setEditing(!editing)}>手动合并</Button>
      </div>
      {editing && <>
        {c.fieldPath === 'entityType' && <p className="ver-note">可选类型为 area、project、organization、person、place、topic。</p>}
        <textarea className="textarea" rows={5} aria-label="合并内容" value={text} onChange={(e) => setText(e.target.value)} />
        <Button size="sm" variant="primary" disabled={busy} onClick={() => onResolve('custom', text)}>保存合并</Button>
      </>}
    </section>
  )
}

function Comparison({ target, from, to }: { target: VersionTarget; from: number; to: number }) {
  const [read, retry] = useVersionDiff(target, from, to)
  if (read.phase === 'loading') return <p className="ver-note">正在比较…</p>
  if (read.phase === 'failed') return <p role="alert">{read.problem} <button className="act-btn" onClick={retry}>重试</button></p>
  return (
    <div className="diff" aria-label={from === to ? `第 ${to} 版原文` : `第 ${from} 版到第 ${to} 版的差异`}>
      {from !== to && read.value.every((c) => c.kind === 'equal') && <p className="ver-note">两版正文相同</p>}
      {read.value.map((c, i) => (
        <div className={`diff-block ${c.kind}`} key={i}>
          <span className="diff-mark">{marks[c.kind]}</span>
          <div className="diff-text">
            {c.kind === 'equal' ? c.after || ' ' : <>
              {c.kind !== 'add' && <del>{c.before || ' '}</del>}
              {c.kind !== 'delete' && <ins>{c.after || ' '}</ins>}
            </>}
          </div>
        </div>
      ))}
    </div>
  )
}

function Timeline({ target, versions, busy, restore }: {
  target: VersionTarget; versions: Version[]; busy: boolean; restore: (n: number) => void
}) {
  const latest = versions[0].version
  const [selected, select] = useState(latest)
  const [base, compare] = useState<number>()
  const from = base ?? (selected === latest ? Math.max(1, latest - 1) : latest)
  const zone = useStore().state.settings.timezone ?? 'UTC'
  return (
    <>
      <div className="row">
        <strong className="grow">第 {selected} 版{selected === latest && ' · 当前'}</strong>
        <Button size="sm" variant="primary" disabled={busy || selected === latest} onClick={() => restore(selected)}>退回此版本</Button>
      </div>
      <input className="vh-range" type="range" aria-label="选择版本" min={1} max={latest} value={selected} onChange={(e) => select(+e.target.value)} />
      <div className="row small muted">
        <label>比较第 <input aria-label="比较起始版本" type="number" min={1} max={latest} value={from}
          onChange={(e) => {
            const n = Number(e.target.value)
            if (Number.isFinite(n) && n >= 1) compare(Math.max(1, Math.min(latest, Math.trunc(n))))
          }} /> 版</label>
        <span>→ 第 {selected} 版</span>
        <button type="button" className="act-btn" onClick={() => compare(from === selected ? undefined : selected)}>{from === selected ? '看差异' : '看本版全文'}</button>
      </div>
      <Comparison target={target} from={from} to={selected} />
      <p className="ver-note">退回会存为新版本，已有记录都会保留。</p>
      {latest > versions.length && <p className="small muted">列表显示最近 {versions.length} 版，拖动滑块可查看全部 {latest} 版。</p>}
      <ol className="ver-list" aria-label="历史版本列表">
        {versions.map((v) => (
          <li key={v.version} className={`ver-row${v.version === selected ? ' picked' : ''}`}>
            <button type="button" className="ver-pick" aria-pressed={v.version === selected} onClick={() => select(v.version)}>
              <span className="ver-no">第 {v.version} 版</span>
              <time className="ver-when" dateTime={v.createdAt}>{formatDateTime(v.createdAt, zone)}</time>
              <span className="ver-by">增 {v.added} · 删 {v.deleted} · 改 {v.changed}</span>
              <Origin meta={v} />
            </button>
          </li>
        ))}
      </ol>
    </>
  )
}

type HistoryProps = VersionTarget & { label?: string; onChanged?: () => void }

export function VersionHistoryButton({ label = '历史版本', ...target }: HistoryProps) {
  const [open, setOpen] = useState(false)
  const { state } = useStore()
  const [conflicts, retry] = useConflicts(target, state.revision)
  const count = conflicts.phase === 'ready' ? conflicts.value.length : 0
  return (
    <>
      <button type="button" className="act-btn vh-button" onClick={() => { retry(); setOpen(true) }}>
        <History size={14} /> {label} {count > 0 && <Tag tone="warning">{count} 待处理</Tag>}
      </button>
      {open && <VersionHistorySheet key={target.id} target={target} onClose={() => setOpen(false)} onResolved={retry} conflicts={conflicts} />}
    </>
  )
}

export function VersionHistorySheet({ target, onClose, conflicts, onResolved }: {
  target: HistoryProps; onClose: () => void; conflicts: ReturnType<typeof useConflicts>[0]; onResolved: () => void
}) {
  const { state, refresh } = useStore()
  const toast = useToast()
  const [versions, retry] = useVersions(target, state.revision)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const save = async (write: () => Promise<unknown>, message: string) => {
    if (busy) return
    setBusy(true)
    setError('')
    try {
      await write()
      retry()
      onResolved()
      await refresh()
      target.onChanged?.()
      toast.show(message)
    } catch (e) {
      setError(e instanceof Error ? e.message : '操作失败，请重试')
    } finally {
      setBusy(false)
    }
  }
  return (
    <SideSheet title={`${objects[target.kind]} · 历史版本`} className="vh-sheet" onClose={onClose}>
      <div className="stack-sm">
        {error && <p className="form-error" role="alert">{error}</p>}
        {conflicts.phase === 'failed' && <p role="alert">冲突记录读取失败 <button className="act-btn" onClick={onResolved}>重试</button></p>}
        {conflicts.phase === 'ready' && conflicts.value.map((c) => (
          <Resolver key={c.id} conflict={c} busy={busy} onResolve={(choice, text) => void save(() => resolveConflict(c.id, choice, text), '已处理并发修改')} />
        ))}
        {versions.phase === 'loading' ? <p>正在读取版本…</p>
          : versions.phase === 'failed' ? <p role="alert">{versions.problem} <button className="act-btn" onClick={retry}>重试</button></p>
          : versions.value.length === 0 ? <p className="muted">还没有历史版本。</p>
          : <Timeline key={versions.value[0].version} target={target} versions={versions.value} busy={busy}
              restore={(n) => void save(() => restoreVersion(target, n), `已将第 ${n} 版存为新版本`)} />}
      </div>
    </SideSheet>
  )
}
