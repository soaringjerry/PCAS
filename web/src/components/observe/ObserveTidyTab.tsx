import { useMemo, useState } from 'react'
import { Link } from 'react-router'
import { ArrowUpRight, RotateCw, Undo2 } from 'lucide-react'
import { allThings, findThing, thingTitle, type Thing } from '../../domain/things'
import { formatShortWhen } from '../../domain/time'
import { tidyClassLabel, tidyDecisionLabel, type TidyDecisionKind } from '../../domain/observe'
import { useStore } from '../../store/context'
import { useTidyDecisions } from '../../store/observe'
import { useToast } from '../../store/toast'
import { Chip } from '../controls'
import { Button, Empty, Sheet, Spinner, Tag } from '../ui'
import { TidyDonutChart } from './ObserveCharts'

type TidyFilter = 'all' | TidyDecisionKind | 'auto'

const creationByLabel: Record<string, string> = {
  background_extraction: '对话自动提取',
  background_topic: '主题聚合建项目',
  background_tidy: '后台日程收拾',
}

function autoCreatedThings(things: Thing[]): Thing[] {
  return things
    .filter((t) => t.item.creation && t.item.creation.by !== 'secretary')
    .sort((a, b) => (b.item.updatedAt ?? '').localeCompare(a.item.updatedAt ?? ''))
}

export function ObserveTidyTab() {
  const { state, undo } = useStore()
  const toast = useToast()
  const tz = state.settings.timezone ?? 'UTC'
  const [filter, setFilter] = useState<TidyFilter>('all')
  const [undoingId, setUndoingId] = useState<string | null>(null)

  const apiFilter: TidyDecisionKind | 'all' = filter === 'auto' ? 'all' : filter
  const tidy = useTidyDecisions(apiFilter, true)
  const autoThings = useMemo(() => autoCreatedThings(allThings(state)), [state])

  const handleUndo = async (actionId: string, label: string) => {
    setUndoingId(actionId)
    const ok = await undo(actionId)
    setUndoingId(null)
    if (ok) {
      toast.show(label)
      tidy.reload()
    }
  }

  const counts = tidy.counts
  const convertedCount = (counts?.task ?? 0) + (counts?.idea ?? 0)

  return (
    <div className="stack">
      <div className="obs-raw-summary-line">
        <span>
          已复查日程 <strong>{counts ? counts.total : '—'}</strong> 条 · 移出{' '}
          <strong>{counts ? counts.drop : '—'}</strong> · 转为待办/想法{' '}
          <strong>{counts ? convertedCount : '—'}</strong> · 自动建项 <strong>{autoThings.length}</strong> 项
          {counts && counts.undone > 0 ? ` · 已放回 ${counts.undone} 条` : ''}
        </span>
        <Button
          size="sm"
          variant="quiet"
          aria-label={tidy.phase === 'loading' ? '刷新中' : '刷新'}
          disabled={tidy.phase === 'loading'}
          icon={<RotateCw size={14} className={tidy.phase === 'loading' ? 'obs-spin' : undefined} />}
          onClick={tidy.reload}
        />
      </div>

      {tidy.phase === 'failed' && (
        <div className="obs-problem" role="alert">
          <span>{tidy.problem}</span>
          <Button size="sm" onClick={tidy.reload}>
            重试
          </Button>
        </div>
      )}

      <TidyDonutChart counts={counts} activeFilter={filter} onSelectFilter={(next) => setFilter(next)} />

      <div className="obs-filters" role="group" aria-label="按收拾结果筛选">
        <Chip on={filter === 'all'} onToggle={() => setFilter('all')}>
          全部日程复查{counts ? `（${counts.total}）` : ''}
        </Chip>
        <Chip on={filter === 'drop'} onToggle={() => setFilter(filter === 'drop' ? 'all' : 'drop')}>
          已移出{counts ? `（${counts.drop}）` : ''}
        </Chip>
        <Chip on={filter === 'keep'} onToggle={() => setFilter(filter === 'keep' ? 'all' : 'keep')}>
          留着观察{counts ? `（${counts.keep}）` : ''}
        </Chip>
        <Chip on={filter === 'task'} onToggle={() => setFilter(filter === 'task' ? 'all' : 'task')}>
          建成待办{counts ? `（${counts.task}）` : ''}
        </Chip>
        <Chip on={filter === 'idea'} onToggle={() => setFilter(filter === 'idea' ? 'all' : 'idea')}>
          建成想法{counts ? `（${counts.idea}）` : ''}
        </Chip>
        <Chip on={filter === 'auto'} onToggle={() => setFilter(filter === 'auto' ? 'all' : 'auto')}>
          系统自动建项（{autoThings.length}）
        </Chip>
      </div>

      {filter === 'auto' ? (
        <Sheet title={<h3>系统自动产生的事项</h3>} aside={<span className="obs-meta-text">{autoThings.length} 项</span>}>
          {autoThings.length === 0 ? (
            <Empty>当前没有由后台自动产生的待办、想法或项目。</Empty>
          ) : (
            <div className="list">
              {autoThings.map((thing) => {
                const creation = thing.item.creation!
                const actionId = creation.actionId
                const kindText = thing.kind === 'project' ? '项目' : thing.kind === 'idea' ? '想法' : '待办'
                return (
                  <div key={thing.id} className="item">
                    <div className="grow stack-sm" style={{ gap: 6 }}>
                      <div className="obs-event-head">
                        <div className="obs-event-title">
                          <Tag tone="info">{kindText}</Tag>
                          <span className="obs-meta-text">{creationByLabel[creation.by] ?? creation.by}</span>
                          <Link className="item-title" to={`/t/${thing.id}`}>
                            {thingTitle(thing)}
                          </Link>
                        </div>
                        <span className="obs-row-time obs-row-when">{formatShortWhen(thing.item.updatedAt, tz)}</span>
                      </div>
                      {creation.source?.excerpt && <div className="obs-row-meta">依据：{creation.source.excerpt}</div>}
                      <div className="obs-event-actions">
                        <Link className="obs-action-link" to={`/t/${thing.id}`}>
                          <span>打开事项</span>
                          <ArrowUpRight size={13} />
                        </Link>
                        {creation.memoryIds && creation.memoryIds.length > 0 && (
                          <Link className="obs-action-link" to={`/library?m=${encodeURIComponent(creation.memoryIds[0])}`}>
                            <span>查看依据记忆</span>
                            <ArrowUpRight size={13} />
                          </Link>
                        )}
                        {actionId && (
                          <Button
                            size="sm"
                            variant="quiet"
                            disabled={undoingId === actionId}
                            icon={<Undo2 size={13} />}
                            onClick={() => void handleUndo(actionId, '已撤销这项自动创建')}
                          >
                            {undoingId === actionId ? '正在撤销…' : '撤销创建'}
                          </Button>
                        )}
                      </div>
                    </div>
                  </div>
                )
              })}
            </div>
          )}
        </Sheet>
      ) : (
        <Sheet
          title={<h3>后台日程收拾记录</h3>}
          aside={<span className="obs-meta-text">显示 {tidy.items.length} / {tidy.total} 条</span>}
        >
          {tidy.phase === 'loading' && tidy.items.length === 0 && (
            <div className="sheet-pad">
              <p className="row obs-meta-text">
                <Spinner /> 正在读取日程收拾记录…
              </p>
            </div>
          )}
          {tidy.phase === 'ready' && tidy.items.length === 0 && (
            <Empty>这个分类下还没有后台日程收拾记录。</Empty>
          )}
          {tidy.items.length > 0 && (
            <div className="list">
              {tidy.items.map((item) => {
                const badge = tidyDecisionLabel[item.decision]
                const linkedThing = item.itemId ? findThing(state, item.itemId) : undefined
                const heading = item.entryTitle || item.title || item.claimText || '未命名日程'
                return (
                  <div key={item.id} className="item">
                    <div className="grow stack-sm" style={{ gap: 6 }}>
                      <div className="obs-event-head">
                        <div className="obs-event-title">
                          <Tag tone={badge.tone}>{badge.text}</Tag>
                          <span className="obs-meta-text">{tidyClassLabel[item.class] ?? item.class}</span>
                          {item.undone && <Tag tone="warning">已放回</Tag>}
                          <span className="item-title">{heading}</span>
                        </div>
                        <span className="obs-row-time obs-row-when">{formatShortWhen(item.at, tz)}</span>
                      </div>
                      {item.reason && <div className="obs-row-meta">理由：{item.reason}</div>}
                      {item.claimText && item.claimText !== heading && (
                        <div className="obs-row-meta">原记忆：{item.claimText}</div>
                      )}
                      <div className="obs-event-actions">
                        <Link className="obs-action-link" to={`/library?m=${encodeURIComponent(item.claimId)}`}>
                          <span>查看原记忆（v{item.claimVersion}）</span>
                          <ArrowUpRight size={13} />
                        </Link>
                        {item.itemId &&
                          (linkedThing ? (
                            <Link className="obs-action-link" to={`/t/${item.itemId}`}>
                              <span>事项：{thingTitle(linkedThing)}</span>
                              <ArrowUpRight size={13} />
                            </Link>
                          ) : (
                            <span className="obs-meta-text">原事项已删除（{item.itemId.slice(0, 6)}）</span>
                          ))}
                        {item.undoable && item.actionId && (
                          <Button
                            size="sm"
                            variant="quiet"
                            disabled={undoingId === item.actionId}
                            icon={<Undo2 size={13} />}
                            onClick={() => void handleUndo(item.actionId!, '已放回原状态')}
                          >
                            {undoingId === item.actionId ? '正在放回…' : '放回去'}
                          </Button>
                        )}
                      </div>
                    </div>
                  </div>
                )
              })}
            </div>
          )}
          {tidy.hasMore && (
            <div className="obs-page-footer row">
              <Button size="sm" disabled={tidy.more === 'loading'} onClick={tidy.loadMore}>
                {tidy.more === 'loading' ? '正在加载…' : `再看更多（共 ${tidy.total} 条）`}
              </Button>
              {tidy.more === 'failed' && (
                <span className="obs-warn-text" role="alert">
                  {tidy.moreProblem}
                </span>
              )}
            </div>
          )}
        </Sheet>
      )}
    </div>
  )
}
