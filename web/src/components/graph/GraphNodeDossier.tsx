import { VersionHistoryButton } from '../VersionHistorySheet'
import { Link } from 'react-router'
import {
  ArrowUpRight,
  Brain,
  Compass,
  FolderGit2,
  Link2,
  ListFilter,
  Route,
  SlidersHorizontal,
  X,
} from 'lucide-react'
import { api } from '../../store/api'
import { selfKindLabels, type SelfKind } from '../../domain/self'
import { Button, Spinner, Tag } from '../ui'
import type { KnowledgeTreeEntry } from '../KnowledgeRepoView'
import { GraphDossierGovernance } from './GraphDossierGovernance'
import { KIND_META, LAYER_LABELS, SELECTOR_LABELS } from './layout'
import type { KnowledgeGraphNode, NodeDossier } from './types'

interface GraphNodeDossierProps {
  returnToReplay: string
  selectedKey: string
  activeDossier: NodeDossier | null
  dossierLoading: boolean
  dossierError: { key: string; msg: string } | null
  filteredDossierMemories: NodeDossier['memories']
  layerFilter: 'all' | 'semantic' | 'episodic' | 'reference'
  maxMonthCount: number
  totalLayers: number
  subgraphBusy: boolean
  nodeWeaving: boolean
  pathFromKey: string
  editOpen: boolean
  govBusy: boolean
  govMsg: string
  parentTargetId: string
  mergeTargetId: string
  otherGraphEntities: KnowledgeGraphNode[]
  onClose: () => void
  onRetry: () => void
  onExpandSubgraph: (key: string, hops: 1 | 2) => void
  onRunNodeWeave: (key: string) => void
  onStartOrRunPath: (key: string) => void
  onOpenRepoNode: (key: string) => void
  onFilterInList: (entry: KnowledgeTreeEntry) => void
  onToggleEdit: () => void
  onFlyToNode: (key: string) => void
  onLayerFilterChange: (layer: 'all' | 'semantic' | 'episodic' | 'reference') => void
  onOpenMemory: (id: string) => void
  onParentTargetChange: (id: string) => void
  onMergeTargetChange: (id: string) => void
  onRunEntityAction: (fn: () => Promise<void>, successText: string, clearSelection?: boolean) => Promise<void>
}

export function GraphNodeDossier({
  returnToReplay,
  selectedKey,
  activeDossier,
  dossierLoading,
  dossierError,
  filteredDossierMemories,
  layerFilter,
  maxMonthCount,
  totalLayers,
  subgraphBusy,
  nodeWeaving,
  pathFromKey,
  editOpen,
  govBusy,
  govMsg,
  parentTargetId,
  mergeTargetId,
  otherGraphEntities,
  onClose,
  onRetry,
  onExpandSubgraph,
  onRunNodeWeave,
  onStartOrRunPath,
  onOpenRepoNode,
  onFilterInList,
  onToggleEdit,
  onFlyToNode,
  onLayerFilterChange,
  onOpenMemory,
  onParentTargetChange,
  onMergeTargetChange,
  onRunEntityAction,
}: GraphNodeDossierProps) {
  return (
    <aside className="gkg-drawer" aria-label="节点知识档案">
      <div className="gkg-drawer-head">
        <div>
          <h2 className="gkg-drawer-title">
            {activeDossier ? (
              <>
                <span className="gkg-dot" style={{ background: (KIND_META[activeDossier.node.kind] ?? KIND_META.topic).color }} />
                {activeDossier.node.name}
                {activeDossier.node.shortCode && (
                  <span className="obs-mono small muted">{activeDossier.node.shortCode}</span>
                )}
                <Tag tone="info">{(KIND_META[activeDossier.node.kind] ?? KIND_META.topic).label}</Tag>
              </>
            ) : dossierError && dossierError.key === selectedKey ? (
              <span>加载失败</span>
            ) : (
              <span>正在加载节点档案…</span>
            )}
          </h2>
          {activeDossier && (
            <p className="small muted" style={{ margin: '4px 0 0' }}>
              共 {activeDossier.totalMemories} 条记忆
              {activeDossier.latestAt ? ` · 最近 ${activeDossier.latestAt.slice(0, 10)}` : ''}
            </p>
          )}
        </div>
        <button
          type="button"
          className="gkg-ctrl-btn"
          aria-label="关闭节点档案"
          onClick={onClose}
        >
          <X size={16} />
        </button>
      </div>

      <div className="gkg-drawer-body">
        {dossierError && dossierError.key === selectedKey && !activeDossier ? (
          <div className="stack-sm" style={{ padding: 16 }}>
            <p className="form-error" role="alert">{dossierError.msg}</p>
            <Button size="sm" onClick={onRetry}>重试加载</Button>
          </div>
        ) : dossierLoading || !activeDossier ? (
          <div style={{ display: 'flex', justifyContent: 'center', padding: 28 }}>
            <Spinner />
          </div>
        ) : (
          <>
            <div className="gkg-node-actions">
              <Button
                size="sm"
                variant="primary"
                disabled={subgraphBusy}
                onClick={() => onExpandSubgraph(activeDossier.node.key, 2)}
              >
                <Compass size={13} /> {subgraphBusy ? '展开中…' : '展开全库案板'}
              </Button>
              <Button size="sm" onClick={() => onStartOrRunPath(activeDossier.node.key)}>
                <Route size={13} /> {pathFromKey && pathFromKey !== activeDossier.node.key ? '查到此点暗线' : '设为暗线起点'}
              </Button>
              {activeDossier.node.projectId && (
                <Link className="btn btn-sm" to={`/t/${activeDossier.node.projectId}`}>
                  打开工作室 <ArrowUpRight size={13} />
                </Link>
              )}
              {activeDossier.node.entityId && (
                <Button size="sm" onClick={onToggleEdit}>
                  <SlidersHorizontal size={13} /> {editOpen ? '收起整理' : '整理此节点'}
                </Button>
              )}
            </div>
            <details>
              <summary>更多操作</summary>
              <div className="gkg-node-actions">
                <Button
                  size="sm"
                  disabled={nodeWeaving}
                  onClick={() => onRunNodeWeave(activeDossier.node.key)}
                >
                  <Brain size={13} /> {nodeWeaving ? 'AI 编织中…' : 'AI 编织此节点'}
                </Button>
                <Button size="sm" onClick={() => onOpenRepoNode(activeDossier.node.key)}>
                  <FolderGit2 size={13} /> 目录树视图
                </Button>
                <Button size="sm" onClick={() => onFilterInList(activeDossier.node)}>
                  <ListFilter size={13} /> 记忆列表
                </Button>
                {!returnToReplay && <Link className="btn btn-sm" to="/observe">
                  观察面板 <ArrowUpRight size={13} />
                </Link>}
                {activeDossier.node.entityId && <VersionHistoryButton kind="entity" id={activeDossier.node.entityId} onChanged={onRetry} />}
              </div>
            </details>

            {govMsg && !editOpen && <div className="gkg-gov-msg">{govMsg}</div>}

            {(activeDossier.selectors?.length ?? 0) > 0 && (
              <div className="gkg-hier-box">
                <div className="small muted" style={{ fontWeight: 600 }}>
                  跨渠道标识符
                </div>
                <div className="gkg-neighbors">
                  {activeDossier.selectors!.map((sel, i) => (
                    <span key={`${sel.kind}-${sel.value}-${i}`} className="gkg-selector-chip">
                      <span className="gkg-selector-kind">{SELECTOR_LABELS[sel.kind] ?? sel.kind}</span>
                      <span>{sel.value}</span>
                    </span>
                  ))}
                </div>
              </div>
            )}

            {(activeDossier.typedRelations?.length ?? 0) > 0 && (
              <div>
                <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--label-2)', marginBottom: 6, display: 'flex', alignItems: 'center', gap: 5 }}>
                  <Link2 size={12} /> 已识别关系（{activeDossier.typedRelations!.length}）
                </div>
                <div className="gkg-typed-rel-list">
                  {activeDossier.typedRelations!.slice(0, 12).map((rel, idx) => {
                    const rm = KIND_META[rel.kind] ?? KIND_META.topic
                    const isHyp = rel.epistemicTier === 'hypothesis'
                    return (
                      <button
                        key={`${rel.key}-${rel.relationType}-${idx}`}
                        type="button"
                        className={`gkg-typed-rel-row${isHyp ? ' hypothesis' : ''}`}
                        onClick={() => onFlyToNode(rel.key)}
                      >
                        <span className="gkg-typed-rel-verb">
                          {rel.direction === 'in' ? '←' : '→'} {rel.label || rel.relationType}
                        </span>
                        <span className="gkg-typed-rel-target">
                          <span className="gkg-dot" style={{ background: rm.color }} />
                          {rel.name}
                        </span>
                        {rel.validTo && <span className="gkg-typed-rel-exp">至 {rel.validTo}</span>}
                        {isHyp && <span className="gkg-typed-rel-tier">推测</span>}
                      </button>
                    )
                  })}
                </div>
              </div>
            )}

            {(activeDossier.parent || (activeDossier.children && activeDossier.children.length > 0)) && (
              <div className="gkg-hier-box">
                {activeDossier.parent && (
                  <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                    <span className="small muted">所属上级：</span>
                    <button type="button" className="gkg-neighbor-btn" onClick={() => onFlyToNode(activeDossier.parent!.key)}>
                      <span className="gkg-dot" style={{ background: (KIND_META[activeDossier.parent.kind] ?? KIND_META.topic).color }} />
                      {activeDossier.parent.name}
                    </button>
                    {activeDossier.node.entityId && (
                      <button
                        type="button"
                        className="gkg-mini-clear"
                        title="解除上级归属"
                        disabled={govBusy}
                        onClick={() =>
                          void onRunEntityAction(async () => {
                            await api(`/v1/workspace/knowledge/entities/${activeDossier.node.entityId}/reparent`, {
                              parentEntityId: '',
                            })
                          }, '已解除上级归属')
                        }
                      >
                        解除
                      </button>
                    )}
                  </div>
                )}
                {activeDossier.children && activeDossier.children.length > 0 && (
                  <div>
                    <div className="small muted" style={{ marginBottom: 5 }}>
                      下属子节点（{activeDossier.children.length}）：
                    </div>
                    <div className="gkg-neighbors">
                      {activeDossier.children.map((ch) => (
                        <button key={ch.key} type="button" className="gkg-neighbor-btn" onClick={() => onFlyToNode(ch.key)}>
                          <span className="gkg-dot" style={{ background: (KIND_META[ch.kind] ?? KIND_META.topic).color }} />
                          {ch.name}
                        </button>
                      ))}
                    </div>
                  </div>
                )}
              </div>
            )}

            {editOpen && activeDossier.node.entityId && (
              <GraphDossierGovernance
                dossier={activeDossier}
                otherGraphEntities={otherGraphEntities}
                govBusy={govBusy}
                govMsg={govMsg}
                parentTargetId={parentTargetId}
                mergeTargetId={mergeTargetId}
                onParentTargetChange={onParentTargetChange}
                onMergeTargetChange={onMergeTargetChange}
                onRunEntityAction={onRunEntityAction}
              />
            )}

            <details className="gkg-context">
              <summary>记忆分层与关联节点</summary>
              <div>
                <div className="gkg-layer-bar">
                  <span className="gkg-layer-seg sem" style={{ width: `${(activeDossier.layerBreakdown.semantic / totalLayers) * 100}%` }} />
                  <span className="gkg-layer-seg epi" style={{ width: `${(activeDossier.layerBreakdown.episodic / totalLayers) * 100}%` }} />
                  <span className="gkg-layer-seg ref" style={{ width: `${(activeDossier.layerBreakdown.reference / totalLayers) * 100}%` }} />
                </div>
                <div style={{ display: 'flex', gap: 10, marginTop: 6, fontSize: 11.5, color: 'var(--label-2)' }}>
                  <span>语义 {activeDossier.layerBreakdown.semantic}</span>
                  <span>情节 {activeDossier.layerBreakdown.episodic}</span>
                  <span>参考 {activeDossier.layerBreakdown.reference}</span>
                </div>
              </div>

              {activeDossier.monthlyActivity.length > 0 && (
                <div>
                  <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--label-2)', marginBottom: 6 }}>近期活跃节律</div>
                  <div className="gkg-mini-bars">
                    {activeDossier.monthlyActivity.map((m) => (
                      <div key={m.month} className="gkg-mini-bar-col" title={`${m.month}：${m.count} 条`}>
                        <div className="gkg-mini-bar" style={{ height: `${Math.max(10, (m.count / maxMonthCount) * 100)}%` }} />
                      </div>
                    ))}
                  </div>
                </div>
              )}

              {activeDossier.relatedNodes.length > 0 && (
                <div>
                  <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--label-2)', marginBottom: 6 }}>
                    强关联节点
                  </div>
                  <div className="gkg-neighbors">
                    {activeDossier.relatedNodes.slice(0, 12).map((rel) => {
                      const rm = KIND_META[rel.kind] ?? KIND_META.topic
                      return (
                        <button
                          key={rel.key}
                          type="button"
                          className="gkg-neighbor-btn"
                          onClick={() => onFlyToNode(rel.key)}
                        >
                          <span className="gkg-dot" style={{ background: rm.color }} />
                          {rel.name}
                          <span style={{ color: 'var(--label-3)' }}>{rel.sharedCount}</span>
                        </button>
                      )
                    })}
                  </div>
                </div>
              )}
            </details>

            {activeDossier.selfNotes && activeDossier.selfNotes.length > 0 && (
              <div className="gkg-self-section">
                <div className="gkg-self-head">
                  <span>她的私房记忆（{activeDossier.selfNotes.length}）</span>
                  <span className="gkg-self-terminal-badge">┤ 一跳即止 · 不外连</span>
                </div>
                <div className="gkg-mem-list">
                  {activeDossier.selfNotes.slice(0, 6).map((note) => (
                    <div key={note.id} className="gkg-mem-card gkg-self-card" style={{ cursor: 'default' }}>
                      <span className="gkg-mem-text">{note.text}</span>
                      <span className="gkg-mem-meta">
                        <span className="gkg-self-kind">{selfKindLabels[note.kind as SelfKind] ?? note.kind}</span>
                        {note.createdAt && <span>{note.createdAt.slice(0, 10)}</span>}
                      </span>
                    </div>
                  ))}
                </div>
              </div>
            )}

            <div>
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: 8, gap: 6 }}>
                <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--label-2)' }}>
                  关联记忆（{filteredDossierMemories.length}）
                </span>
                <div style={{ display: 'flex', gap: 4 }}>
                  {(['all', 'semantic', 'episodic'] as const).map((lv) => (
                    <button
                      key={lv}
                      type="button"
                      className={`gkg-pill${layerFilter === lv ? ' active' : ''}`}
                      style={{ padding: '2px 7px', fontSize: 11 }}
                      onClick={() => onLayerFilterChange(lv)}
                    >
                      {lv === 'all' ? '全部' : LAYER_LABELS[lv]}
                    </button>
                  ))}
                </div>
              </div>
              <div className="gkg-mem-list">
                {filteredDossierMemories.slice(0, 18).map((mem) => (
                  <button key={mem.id} type="button" className="gkg-mem-card" onClick={() => onOpenMemory(mem.id)}>
                    <span className="gkg-mem-text">{mem.text}</span>
                    <span className="gkg-mem-meta">
                      <span>{LAYER_LABELS[mem.memoryLayer] ?? mem.memoryLayer}</span>
                      {mem.expressedAt && <span>{mem.expressedAt.slice(0, 10)}</span>}
                      {mem.sourceCount > 0 && <span>{mem.sourceCount} 份来源</span>}
                    </span>
                  </button>
                ))}
              </div>
            </div>
          </>
        )}
      </div>
    </aside>
  )
}
