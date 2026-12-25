import { VersionHistoryButton } from '../components/VersionHistorySheet'
import { useEffect, useRef, useState } from 'react'
import { CircleAlert, Trash2 } from 'lucide-react'
import { Checkbox, Chip } from '../components/controls'
import { EventTime, Fade, FromLine, Groups, Mentions, ProjectLink, SaidAt, TrustMark } from '../components/Marks'
import { ConfirmModal, SideSheet } from '../components/Overlay'
import { Button, Seg, Spinner, Tag } from '../components/ui'
import { memoryKindLabel } from '../domain/labels'
import { formatAgo } from '../domain/time'
import type { Memory, MemoryGroup, MemoryMention, PrivacyDrawer } from '../domain/types'
import { useStore } from '../store/context'
import { useMemory, useMergedInto } from '../store/memories'
import { useToast } from '../store/toast'
import { hasEventTime, categoryOf } from './libraryMemory'

const actor: Record<string, string> = { user: '你', ai: 'AI', import: '导入', system: '系统', mcp: 'MCP 终端', secretary: '秘书', deputy: '副手' }

export function MemorySheet({ memory, entity, group, onClose, onPick, onPickGroup, onDeleted, onOpen, onRestored, showMerged = false }: {
  memory: Memory
  /** The person or place the list is narrowed to, if any. */
  entity: string
  /** The group the list is narrowed to, if any. */
  group: string
  onClose: () => void
  onPick: (mention: MemoryMention) => void
  onPickGroup: (group: MemoryGroup) => void
  onDeleted: () => void
  /** Opens another memory in this one's place: the one that replaced it, say. */
  onOpen?: (id: string) => void
  /** After this memory, or one merged into it, was brought back. */
  onRestored?: (id: string) => void
  /** Start at the memories merged into this one. */
  showMerged?: boolean
}) {
  const { state, dispatch } = useStore()
  const toast = useToast()
  const [draft, setText] = useState<string>()
  const draftVersion = useRef(memory.recordVersion)
  const text = draft ?? memory.text
  const [reason, setReason] = useState('')
  const [deleting, setDeleting] = useState(false)
  const [includeSources, setIncludeSources] = useState(false)
  const runs = state.runs.filter((r) => r.contextMemoryIds.includes(memory.id))
  const samples = state.samples.filter((s) => s.origin.memoryId === memory.id)
  const changed = text.trim() !== memory.text
  const mentions = memory.mentions ?? []
  const people = mentions.filter((m) => m.role === 'person')
  const places = mentions.filter((m) => m.role === 'place')
  const others = mentions.filter((m) => m.role !== 'person' && m.role !== 'place')
  const groups = memory.groups ?? []
  const category = categoryOf(memory)

  return (
    <SideSheet
      title={category ?? memoryKindLabel[memory.kind]}
      onClose={onClose}
      top={
        <>
          {memory.shortCode && <Tag>{memory.shortCode}</Tag>}
          <TrustMark memory={memory} />
          {memory.epistemic === 'confirmed' && <Tag tone="success">已确认</Tag>}
          <ProjectLink id={memory.projectId} />
          <VersionHistoryButton kind="claim" id={memory.id} onChanged={() => { setText(undefined); setReason('') }} />
        </>
      }
    >
      <div className="stack">
        {memory.retired && (
          <div className="mem-retired">
            <RetiredNote memory={memory} onOpen={onOpen} />
            <RestoreButton id={memory.id} onRestored={onRestored} />
          </div>
        )}
        <div className="stack-sm">
          <textarea className="textarea" style={{ minHeight: 84 }} value={text} onChange={(e) => {
            if (draft === undefined) draftVersion.current = memory.recordVersion
            setText(e.target.value)
          }} aria-label="内容" />
          {memory.contextDependent && <p className="callout">这条记忆含有指代，请在「从哪来的」里查看当时对话，核对对象和限定。</p>}
          {changed && (
            <input className="input" value={reason} onChange={(e) => setReason(e.target.value)} placeholder="为什么改？（会记成一次纠正）" />
          )}
          <div className="row">
            <Button
              size="sm"
              variant="primary"
              disabled={!changed || !text.trim()}
              onClick={async () => {
                if (!(await dispatch({ type: 'editMemory', id: memory.id, expectedClaimVersion: draftVersion.current, text: text.trim(), reason: reason.trim() }))) return
                setText(undefined)
                setReason('')
                toast.show(draftVersion.current === memory.recordVersion ? '改好了，旧版本也留着' : '已保存，请在历史版本中查看修改和冲突')
              }}
            >
              存为新版本
            </Button>
            {memory.epistemic !== 'confirmed' && !changed && (
              <Button size="sm" onClick={() => dispatch({ type: 'confirmMemory', id: memory.id })}>
                没错
              </Button>
            )}
          </div>
          <div className="row small muted">
            <Fade value={memory.exposure} />
            <Button size="sm" variant="quiet" onClick={() => dispatch({ type: 'pinMemory', id: memory.id })}>{memory.pinned ? '取消固定保留' : '固定保留'}</Button>
            <span>{memory.exposure < 0.4 ? '很久没用到，已经变淡，但还在' : `最近用到：${formatAgo(memory.lastUsedAt, state.settings.timezone ?? 'UTC')}`}</span>
          </div>
        </div>

        {(hasEventTime(memory) || memory.expressedAt || mentions.length > 0 || groups.length > 0) && (
          <dl className="mem-facts">
            {groups.length > 0 && (
              <div>
                <dt>分组</dt>
                <dd className="mem-marks"><Groups groups={groups} active={group} onPick={onPickGroup} /></dd>
              </div>
            )}
            {hasEventTime(memory) && (
              <div>
                <dt>说的是哪天的事</dt>
                <dd><EventTime bare from={memory.eventFrom} to={memory.eventTo} precision={memory.eventPrecision} /></dd>
              </div>
            )}
            {memory.expressedAt && (
              <div>
                <dt>什么时候说的</dt>
                <dd><SaidAt full at={memory.expressedAt} /></dd>
              </div>
            )}
            {people.length > 0 && (
              <div>
                <dt>提到的人</dt>
                <dd className="mem-marks"><Mentions mentions={people} active={entity} onPick={onPick} /></dd>
              </div>
            )}
            {places.length > 0 && (
              <div>
                <dt>地点</dt>
                <dd className="mem-marks"><Mentions mentions={places} active={entity} onPick={onPick} /></dd>
              </div>
            )}
            {others.length > 0 && (
              <div>
                <dt>还提到</dt>
                <dd className="mem-marks"><Mentions mentions={others} active={entity} onPick={onPick} /></dd>
              </div>
            )}
          </dl>
        )}

        <div className="stack-sm">
          <div className="spread" style={{ gap: 8, flexWrap: 'wrap' }}>
            <h3 className="sheet-subtitle" style={{ margin: 0 }}>隐私锁抽屉</h3>
            <div className="row small muted" style={{ gap: 6 }}>
              {typeof memory.sensitivityScore === 'number' && (
                <span>敏感分 {memory.sensitivityScore.toFixed(2)}</span>
              )}
              {memory.privacyManual && <Tag tone="info">手动锁定</Tag>}
              {memory.privacyManual && (
                <VersionHistoryButton kind="memory_privacy" id={memory.id} onChanged={() => undefined} />
              )}
            </div>
          </div>
          <Seg<PrivacyDrawer>
            label="隐私抽屉"
            value={memory.privacyDrawer ?? 'work'}
            onChange={(drawer) => {
              void dispatch({ type: 'setMemoryPrivacyDrawer', id: memory.id, drawer }).then((ok) => {
                if (ok) toast.show(`已移入「${{ public: '公开', work: '工作', private: '私人', vault: '保险箱' }[drawer]}」抽屉`)
              })
            }}
            items={[
              { value: 'public', label: '公开' },
              { value: 'work', label: '工作' },
              { value: 'private', label: '私人' },
              { value: 'vault', label: '保险箱' },
            ]}
          />
          {memory.privacyDrawer === 'vault' && (
            <p className="tiny muted">保险箱内容严禁发往公网云端 API 或写进外发邮件，仅限本地/内网模型或离线手动交接使用。</p>
          )}
        </div>

        <div className="stack-sm">
          <h3 className="sheet-subtitle">谁能看到</h3>
          <div className="row" style={{ gap: 6 }}>
            {state.agents.map((agent) => {
              const on = memory.visibleTo.includes(agent.id)
              return (
                <Chip
                  key={agent.id}
                  on={on}
                  onToggle={() =>
                    dispatch({
                      type: 'setMemoryVisibility',
                      id: memory.id,
                      agentIds: on ? memory.visibleTo.filter((a) => a !== agent.id) : [...memory.visibleTo, agent.id],
                    })
                  }
                >
                  {agent.name}
                </Chip>
              )
            })}
          </div>
        </div>

        <div className="stack-sm">
          <h3 className="sheet-subtitle">改过的版本</h3>
          <ol className="timeline">
            {memory.versions.map((v, i) => (
              <li key={`${v.at}-${i}`}>
                <span className={`tl-dot${i === memory.versions.length - 1 ? ' done' : ''}`}>{i + 1}</span>
                <div>
                  <div className={i === memory.versions.length - 1 ? 'ink' : 'faint'} style={i === memory.versions.length - 1 ? undefined : { textDecoration: 'line-through' }}>
                    {v.text}
                  </div>
                  <div className="tl-when">
                    {actor[v.by]} · {formatAgo(v.at, state.settings.timezone ?? 'UTC')}
                    {v.reason && ` · “${v.reason}”`}
                  </div>
                </div>
              </li>
            ))}
          </ol>
        </div>

        {(memory.mergedFrom ?? 0) > 0 && <MergedInto memory={memory} focus={showMerged} onRestored={onRestored} />}

        {memory.sources.length > 0 && (
          <div className="stack-sm">
            <h3 className="sheet-subtitle">从哪来的</h3>
            {memory.sources.map((s, i) => (
              <FromLine key={i} source={s} />
            ))}
          </div>
        )}

        <div className="stack-sm">
          <p className="small muted">
            AI 用过它 {runs.length} 次，{samples.length} 条训练样本来自它。
          </p>
          <div>
            <Button size="sm" variant="danger" icon={<Trash2 size={14} />} onClick={() => setDeleting(true)}>
              删掉这条
            </Button>
          </div>
        </div>
      </div>

      {deleting && (
        <ConfirmModal
          title="删掉这条记忆？"
          onClose={() => setDeleting(false)}
          onConfirm={async () => {
            if (!(await dispatch({ type: 'deleteMemory', id: memory.id, includeSources }))) return
            onDeleted()
            onClose()
            toast.show('删掉了')
          }}
        >
          <p className="muted">删除这条结构化记忆及其派生内容。保留的原文仍可被检索。</p>
          <Checkbox checked={includeSources} onChange={(e) => setIncludeSources(e.target.checked)}>
            同时删除来源原文及从这些来源提取的其他记忆
          </Checkbox>
          {(runs.length > 0 || samples.length > 0) && (
            <p className="small muted">
              {runs.length > 0 && `${runs.length} 次相关 AI 结果及由其采纳的副本会删除。`}
              {samples.length > 0 && `${samples.length} 条由它来的训练样本会删除。`}
            </p>
          )}
        </ConfirmModal>
      )}
    </SideSheet>
  )
}

/** Brings a replaced or merged memory back among the current ones; the toast can take that back. */
export function RestoreButton({ id, onRestored }: { id: string; onRestored?: (id: string) => void }) {
  const { dispatchUndoable } = useStore()
  const [busy, setBusy] = useState(false)
  return (
    <Button
      size="sm"
      disabled={busy}
      onClick={async (e) => {
        e.stopPropagation()
        setBusy(true)
        const ok = await dispatchUndoable({ type: 'restoreMemory', id }, '恢复了，它回到现在的记忆里')
        setBusy(false)
        if (ok) onRestored?.(id)
      }}
    >
      恢复
    </Button>
  )
}

/** Which memory took this one's place, or took it in. */
export function RetiredNote({ memory, onOpen }: { memory: Memory; onOpen?: (id: string) => void }) {
  const by = useMemory(memory.retiredBy ?? null)
  return (
    <p className="mem-retired-by">
      <span>{memory.retired === 'duplicate' ? '和这条说的是一回事，已经并进去：' : '被后来的这条替代：'}</span>
      {by.memory ? (
        onOpen ? (
          <button type="button" className="link-btn" onClick={(e) => { e.stopPropagation(); onOpen(by.memory!.id) }}>{by.memory.text}</button>
        ) : (
          <span className="ink">{by.memory.text}</span>
        )
      ) : (
        <span className="muted">{by.phase === 'loading' ? '读取中…' : by.phase === 'failed' ? `没读出来（${by.problem}）` : '那条已经不在了'}</span>
      )}
    </p>
  )
}

/** The memories that were merged into this one, each with what was originally said. */
function MergedInto({ memory, focus, onRestored }: { memory: Memory; focus: boolean; onRestored?: (id: string) => void }) {
  const merged = useMergedInto(memory.id)
  const top = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (focus) top.current?.scrollIntoView({ block: 'start' })
  }, [focus])
  return (
    <div className="stack-sm" ref={top} role="group" aria-label={`合并了 ${memory.mergedFrom} 条`}>
      <h3 className="sheet-subtitle">合并了 {memory.mergedFrom} 条</h3>
      <p className="small muted">这几条和它说的是一回事，所以只留了这一条。并错了的可以恢复。</p>
      {merged.phase === 'loading' && <p className="row muted"><Spinner />读取中…</p>}
      {merged.phase === 'failed' && (
        <p className="form-error" role="alert">
          <CircleAlert size={14} />并进来的那几条没读出来：{merged.problem}{' '}
          <button type="button" className="link-btn" onClick={merged.retry}>再读一次</button>
        </p>
      )}
      {merged.phase === 'ready' && merged.items.length === 0 && <p className="small muted">并进来的那几条已经不在了。</p>}
      <ul className="mem-merged">
        {merged.items.map((m) => (
          <li key={m.id}>
            <div className="mem-merged-head">
              <span className="ink">{m.text}</span>
              <RestoreButton id={m.id} onRestored={onRestored} />
            </div>
            {m.sources.map((s, i) => (
              <FromLine key={i} source={s} />
            ))}
          </li>
        ))}
      </ul>
    </div>
  )
}
