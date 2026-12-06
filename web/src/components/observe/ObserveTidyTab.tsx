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
      <div className="obs-toolbar">
        <span className="small muted">跨日期集中复核后台日程清理判定与系统自动建项；每条都保留理由、来源记忆与一键放回。</span>
        <Button
          size="sm"
          variant="quiet"
          disabled={tidy.phase === 'loading'}
          icon={<RotateCw size={13} className={tidy.phase === 'loading' ? 'obs-spin' : undefined} />}
          onClick={tidy.reload}
        >
          {tidy.phase === 'loading' ? '刷新中…' : '刷新'}
        </Button>
      </div>

      {tidy.phase === 'failed' && (
        <div className="obs-problem" role="alert">
          <span>{tidy.problem}</span>
          <Button size="sm" onClick={tidy.reload}>
            重试
          </Button>
        </div>
      )}

      <div className="obs-overview" role="group" aria-label="自动收拾概览">
        <div className="obs-tile">
          <span className="k">已复查日程</span>
          <span className="v">{counts ? `${counts.total} 条` : '—'}</span>
          <span className="d">{counts ? `留着观察 ${counts.keep} 条` : '读取中…'}</span>
        </div>
        <div className="obs-tile">
          <span className="k">已移出日程</span>
          <span className="v">{counts ? `${counts.drop} 条` : '—'}</span>
          <span className="d">底下的原始记忆始终保留</span>
        </div>
        <div className="obs-tile">
          <span className="k">转为待办 / 想法</span>
          <span className="v">{counts ? `${convertedCount} 条` : '—'}</span>
          <span className="d">{counts ? `待办 ${counts.task} · 想法 ${counts.idea}` : ''}</span>
        </div>
        <div className="obs-tile">
          <span className="k">自动建项 / 已放回</span>
          <span className="v">{autoThings.length} 项</span>
          <span className="d">{counts ? `已放回或撤销 ${counts.undone} 条` : ''}</span>
        </div>
      </div>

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
        <Sheet
          title={<h3>系统自动产生的事项</h3>}
          aside={<span className="tiny muted">后台提取、主题建项目或日程清理自动建立的待办、想法与项目</span>}
        >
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
                    <div className="grow stack-sm" style={{ gap: 4 }}>
                      <div className="obs-event-head">
                        <div className="obs-event-title">
                          <Tag tone="info">{kindText}</Tag>
                          <Tag>{creationByLabel[creation.by] ?? creation.by}</Tag>
                          <Link className="item-title" to={`/t/${thing.id}`}>
                            {thingTitle(thing)}
                          </Link>
                        </div>
                        <span className="obs-event-time">{formatShortWhen(thing.item.updatedAt, tz)}</span>
                      </div>
                      {creation.source?.excerpt && <div className="small muted">依据：{creation.source.excerpt}</div>}
                      <div className="obs-event-actions">
                        <Link className="obs-link-pill" to={`/t/${thing.id}`}>
                          打开事项
                          <ArrowUpRight size={12} />
                        </Link>
                        {creation.memoryIds && creation.memoryIds.length > 0 && (
                          <Link className="obs-link-pill" to={`/library?m=${encodeURIComponent(creation.memoryIds[0])}`}>
                            查看依据记忆
                            <ArrowUpRight size={12} />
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
          aside={<span className="tiny muted">显示 {tidy.items.length} / {tidy.total} 条</span>}
        >
          {tidy.phase === 'loading' && tidy.items.length === 0 && (
            <div className="sheet-pad">
              <p className="row muted">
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
                    <div className="grow stack-sm" style={{ gap: 4 }}>
                      <div className="obs-event-head">
                        <div className="obs-event-title">
                          <Tag tone={badge.tone}>{badge.text}</Tag>
                          <Tag>{tidyClassLabel[item.class] ?? item.class}</Tag>
                          {item.undone && <Tag tone="warning">已放回</Tag>}
                          <span className="item-title">{heading}</span>
                        </div>
                        <span className="obs-event-time">{formatShortWhen(item.at, tz)}</span>
                      </div>
                      {item.reason && <div className="small muted">判断理由：{item.reason}</div>}
                      {item.claimText && item.claimText !== heading && (
                        <div className="tiny muted">原记忆：{item.claimText}</div>
                      )}
                      <div className="obs-event-actions">
                        <Link className="obs-link-pill" to={`/library?m=${encodeURIComponent(item.claimId)}`}>
                          查看原记忆（v{item.claimVersion}）
                          <ArrowUpRight size={12} />
                        </Link>
                        {item.itemId &&
                          (linkedThing ? (
                            <Link className="obs-link-pill" to={`/t/${item.itemId}`}>
                              事项：{thingTitle(linkedThing)}
                              <ArrowUpRight size={12} />
                            </Link>
                          ) : (
                            <span className="obs-dead-ref">原事项已删除（{item.itemId.slice(0, 6)}）</span>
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
                <span className="small warn-text" role="alert">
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
