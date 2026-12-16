import { KnowledgeRepoView, type KnowledgeTreeEntry } from '../components/KnowledgeRepoView'
import { GlobalKnowledgeGraph } from '../components/GlobalKnowledgeGraph'
import { NowSheet } from '../components/NowPanel'
import { useState } from 'react'
import { Navigate, useSearchParams } from 'react-router'
import { Upload } from 'lucide-react'
import { UnsureSheet } from '../components/UnsureSheet'
import { Button, Seg } from '../components/ui'
import { useStore } from '../store/context'
import { useShell } from '../store/shell'
import { useMemory } from '../store/memories'
import { MemorySheet } from './MemorySheet'
import { MemoryTab } from './LibraryMemoryTab'
import { SourcesTab } from './LibrarySourcesTab'

export { MemorySheet } from './MemorySheet'

type Tab = 'memory' | 'sources' | 'repo'
type DirectoryView = 'list' | 'graph'

/**
 * The address of the page this used to have to itself. A link to one of its
 * cards lands on the same group here: the directory's keys are the cards' keys.
 */
export function FormerAbout() {
  const [params] = useSearchParams()
  const next = new URLSearchParams()
  for (const [from, to] of [['card', 'in'], ['m', 'm']]) {
    const value = params.get(from)
    if (value) next.set(to, value)
  }
  const query = next.toString()
  return <Navigate to={`/library${query ? `?${query}` : ''}`} replace />
}

export function LibraryPage() {
  const { state } = useStore()
  const { openImport } = useShell()
  const [params, setParams] = useSearchParams()
  const [nowOpen, setNowOpen] = useState(false)
  const rawTab = params.get('tab')
  const tab: Tab = rawTab === 'sources' ? 'sources' : rawTab === 'repo' ? 'repo' : 'memory'
  const dirView: DirectoryView = params.get('view') === 'graph' ? 'graph' : 'list'
  const failed = state.jobs.filter((j) => j.status === 'failed').length
  const pending = state.candidates.filter((c) => c.state === 'pending').length
  const sorting = params.has('pending')
  const setSorting = (on: boolean) =>
    setParams((current) => {
      const next = new URLSearchParams(current)
      if (on) next.set('pending', '1')
      else next.delete('pending')
      return next
    }, { replace: true })

  const openRepoMemoryId = tab === 'repo' ? params.get('m') : null
  const openedRepoMemory = useMemory(openRepoMemoryId)

  const openGraphNode = (key: string) =>
    setParams((current) => {
      const next = new URLSearchParams(current)
      next.set('tab', 'repo')
      next.set('view', 'graph')
      if (key) next.set('node', key)
      else next.delete('node')
      next.delete('m')
      return next
    }, { replace: true })

  const openRepoNode = (key: string) =>
    setParams((current) => {
      const next = new URLSearchParams(current)
      next.set('tab', 'repo')
      next.delete('view')
      next.set('node', key)
      next.delete('m')
      return next
    })

  const setDirView = (v: DirectoryView) =>
    setParams((current) => {
      const next = new URLSearchParams(current)
      next.set('tab', 'repo')
      if (v === 'graph') next.set('view', 'graph')
      else next.delete('view')
      return next
    }, { replace: true })

  const filterRepoNodeInList = (entry: KnowledgeTreeEntry) => {
    const next = new URLSearchParams()
    if (entry.kind === 'place' && entry.entityId) next.set('entity', entry.entityId)
    else next.set('in', entry.key)
    setParams(next)
  }

  const isWideGraph = tab === 'repo' && dirView === 'graph'

  return (
    <div className={isWideGraph ? 'page page-graph-wide' : 'page page-narrow'}>
      <div className="page-head">
        <div>
          <h1>知识库</h1>
          <p>PCAS 记住了什么：按关键词快速检索记忆、核对原始来源，或从目录与星图总览全局知识结构。</p>
        </div>
        <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
          <Button size="sm" variant="quiet" onClick={() => setNowOpen(true)}>
            画像与日程
          </Button>
          <Button size="sm" variant="quiet" icon={<Upload size={13} />} onClick={openImport}>
            导入资料
          </Button>
        </div>
      </div>
      {pending > 0 && (
        <div className="sheet" style={{ marginBottom: 18 }}>
          <div className="setting">
            <div>
              <div className="ink">待确认内容 · {pending} 条</div>
              <div className="small muted">从资料里读到，但拿不准是待办、想法还是记忆。</div>
            </div>
            <Button size="sm" variant="primary" onClick={() => setSorting(true)}>
              逐条处理
            </Button>
          </div>
        </div>
      )}
      <div className="spread" style={{ marginBottom: 18, gap: 12, flexWrap: 'wrap' }}>
        <Seg<Tab>
          label="知识库视图"
          value={tab}
          onChange={(v) => setParams(v === 'memory' ? {} : { tab: v })}
          items={[
            { value: 'memory', label: '记忆', count: state.memoryTotal ?? state.memories.length },
            { value: 'sources', label: failed ? `来源 · ${failed} 项出错` : '来源' },
            { value: 'repo', label: '目录' },
          ]}
        />
        {tab === 'repo' && (
          <Seg<DirectoryView>
            label="目录呈现方式"
            value={dirView}
            onChange={setDirView}
            items={[
              { value: 'list', label: '列表' },
              { value: 'graph', label: '星图' },
            ]}
          />
        )}
      </div>
      {tab === 'memory' && <MemoryTab onOpenSchedule={() => setNowOpen(true)} />}
      {tab === 'sources' && <SourcesTab />}
      {tab === 'repo' && (
        <>
          {dirView === 'graph' ? (
            <GlobalKnowledgeGraph
              selectedKey={params.get('node') ?? ''}
              onSelectKey={openGraphNode}
              onOpenRepoNode={openRepoNode}
              onOpenMemory={(id) =>
                setParams((current) => {
                  const next = new URLSearchParams(current)
                  next.set('tab', 'repo')
                  next.set('view', 'graph')
                  next.set('m', id)
                  return next
                })
              }
              onFilterInList={filterRepoNodeInList}
            />
          ) : (
            <KnowledgeRepoView
              selectedKey={params.get('node') ?? ''}
              onSelectKey={openRepoNode}
              onOpenMemory={(id) =>
                setParams((current) => {
                  const next = new URLSearchParams(current)
                  next.set('tab', 'repo')
                  next.delete('view')
                  next.set('m', id)
                  return next
                })
              }
              onFilterInList={filterRepoNodeInList}
            />
          )}
          {openRepoMemoryId && openedRepoMemory.memory && (
            <MemorySheet
              key={openedRepoMemory.memory.id}
              memory={openedRepoMemory.memory}
              entity=""
              group=""
              onClose={() =>
                setParams((current) => {
                  const next = new URLSearchParams(current)
                  next.delete('m')
                  return next
                })
              }
              onPick={(mention) => setParams({ entity: mention.entityId })}
              onPickGroup={(g) => setParams({ group: g.entityId })}
              onDeleted={() =>
                setParams((current) => {
                  const next = new URLSearchParams(current)
                  next.delete('m')
                  return next
                })
              }
              onOpen={(id) =>
                setParams((current) => {
                  const next = new URLSearchParams(current)
                  next.set('m', id)
                  return next
                })
              }
            />
          )}
        </>
      )}
      {sorting && <UnsureSheet onClose={() => setSorting(false)} />}
      {nowOpen && (
        <NowSheet
          onOpen={(id) => {
            setNowOpen(false)
            setParams({ m: id })
          }}
          onClose={() => setNowOpen(false)}
        />
      )}
    </div>
  )
}
