import { useEffect, useMemo, useState } from 'react'
import { Link } from 'react-router'
import {
  ArrowUpRight,
  BookOpen,
  Building2,
  CalendarClock,
  ChevronDown,
  ChevronRight,
  CircleAlert,
  Download,
  FileText,
  Folder,
  FolderOpen,
  Hash,
  Layers,
  LayoutGrid,
  MapPin,
  Network,
  RotateCw,
  Search,
  Sparkles,
  UserRound,
} from 'lucide-react'
import { api, triggerBlobDownload } from '../store/api'
import { useStore } from '../store/context'
import { useToast } from '../store/toast'
import { memoryCategoryLabel, memoryKindLabel, memoryTrustLabel } from '../domain/labels'
import { formatDateTime } from '../domain/time'
import type { MemoryKind, MemoryTrust } from '../domain/types'
import { Button, Spinner } from './ui'
import '../styles/knowledge.css'

export interface PlaceGeo {
  lat?: number
  lng?: number
  radiusM?: number
  address?: string
}

export interface KnowledgeTreeEntry {
  shortId?: number
  shortCode?: string
  key: string
  kind: 'self' | 'project' | 'organization' | 'person' | 'area' | 'topic' | 'place' | string
  name: string
  path: string
  entityId?: string
  projectId?: string
  count: number
  openTasks?: number
  docCount?: number
  aliases?: string[]
  geo?: PlaceGeo
  latestAt?: string
  children?: KnowledgeTreeEntry[]
}

export interface KnowledgeTree {
  stats: {
    totalMemories: number
    semanticCount: number
    episodicCount: number
    referenceCount: number
    entityCount: number
    projectCount: number
    organizationCount?: number
    peopleCount: number
    placeCount: number
    areaCount: number
    topicCount: number
    sourceCount: number
    deadlineCount: number
    requirementCount: number
    signalCount: number
    patternCount: number
  }
  me: KnowledgeTreeEntry[]
  projects: KnowledgeTreeEntry[]
  organizations?: KnowledgeTreeEntry[]
  people: KnowledgeTreeEntry[]
  areas: KnowledgeTreeEntry[]
  places: KnowledgeTreeEntry[]
  topics: KnowledgeTreeEntry[]
}

interface KnowledgeNodeDossier {
  node: KnowledgeTreeEntry
  earliestAt?: string
  latestAt?: string
  layerBreakdown: { semantic: number; episodic: number; reference: number }
  categoryBreakdown: { category: string; count: number }[]
  monthlyActivity: { month: string; count: number }[]
  relatedNodes: { key: string; kind: string; name: string; sharedCount: number }[]
  deadlines: {
    id: string
    kind: string
    at?: string | null
    recurrence: string
    title: string
    timeNote: string
    memoryId: string
    dateStatus: string
  }[]
  memories: {
    id: string
    text: string
    kind: string
    category: string
    memoryLayer: 'semantic' | 'episodic' | 'reference' | string
    trust: string
    exposure: number
    expressedAt?: string
    eventFrom?: string
    sourceCount: number
    pinned: boolean
    mentions?: string[]
  }[]
  totalMemories: number
  hasMore: boolean
}

const categoryLabels: Record<string, string> = { ...memoryCategoryLabel, unknown: '未归类' }

const layerMeta: Record<string, { label: string; tone: string }> = {
  semantic: { label: '语义状态', tone: 'semantic' },
  episodic: { label: '情节经历', tone: 'episodic' },
  reference: { label: '参考资料', tone: 'reference' },
}

const kindLabel: Record<string, string> = {
  self: '我本人',
  project: '工作室',
  organization: '机构',
  person: '人物',
  area: '领域',
  topic: '主题',
  place: '地点',
}

function NodeIcon({ kind, size = 14 }: { kind: string; size?: number }) {
  if (kind === 'project') return <Folder size={size} className="kr-ic-project" aria-hidden />
  if (kind === 'organization') return <Building2 size={size} className="kr-ic-organization" aria-hidden />
  if (kind === 'person') return <UserRound size={size} className="kr-ic-person" aria-hidden />
  if (kind === 'area') return <LayoutGrid size={size} className="kr-ic-area" aria-hidden />
  if (kind === 'place') return <MapPin size={size} className="kr-ic-place" aria-hidden />
  if (kind === 'topic') return <Hash size={size} className="kr-ic-topic" aria-hidden />
  return <FileText size={size} className="kr-ic-self" aria-hidden />
}

/** 12-month visual activity bar chart (SVG) so you see rhythm at a glance without reading prose. */
function MonthlySparkChart({ data }: { data: { month: string; count: number }[] }) {
  if (data.length === 0) {
    return <p className="kr-empty-mini">暂无时间分布</p>
  }
  const max = Math.max(...data.map((d) => d.count), 1)
  return (
    <div className="kr-spark-wrap" aria-label="月度活跃趋势">
      <div className="kr-spark-bars">
        {data.map((d) => {
          const h = Math.max(10, Math.round((d.count / max) * 100))
          return (
            <div key={d.month} className="kr-spark-col" title={`${d.month} · ${d.count} 条记忆`}>
              <span className="kr-spark-val">{d.count}</span>
              <div className="kr-spark-track">
                <div className="kr-spark-fill" style={{ height: `${h}%` }} />
              </div>
              <span className="kr-spark-lbl">{d.month.slice(5)}月</span>
            </div>
          )
        })}
      </div>
    </div>
  )
}

/** Interactive Hub-and-Spoke Relationship Constellation SVG: click any neighbor to surf the web graph! */
function RelationConstellation({
  centerName,
  centerKind,
  edges,
  onSelect,
}: {
  centerName: string
  centerKind: string
  edges: { key: string; kind: string; name: string; sharedCount: number }[]
  onSelect: (key: string) => void
}) {
  const shown = edges.slice(0, 8)
  if (shown.length === 0) {
    return <p className="kr-empty-mini">当前节点暂无跨实体关联边。</p>
  }
  const cx = 190
  const cy = 112
  const rx = 132
  const ry = 76
  const maxShared = Math.max(...shown.map((e) => e.sharedCount), 1)

  return (
    <div className="kr-graph-wrap">
      <svg className="kr-graph-svg" viewBox="0 0 380 224" role="img" aria-label={`${centerName} 的关联网络图`}>
        {shown.map((e, i) => {
          const angle = (i / shown.length) * Math.PI * 2 - Math.PI / 2
          const nx = cx + Math.cos(angle) * rx
          const ny = cy + Math.sin(angle) * ry
          const strokeW = 1.2 + (e.sharedCount / maxShared) * 2.4
          return (
            <line
              key={`l-${e.key}`}
              x1={cx}
              y1={cy}
              x2={nx}
              y2={ny}
              className={`kr-graph-edge kind-${e.kind}`}
              strokeWidth={strokeW}
            />
          )
        })}
        {/* Center hub */}
        <g className={`kr-graph-hub kind-${centerKind}`}>
          <circle cx={cx} cy={cy} r={26} />
          <text x={cx} y={cy + 4} textAnchor="middle">
            {centerName.length > 6 ? `${centerName.slice(0, 5)}…` : centerName}
          </text>
        </g>
        {/* Neighbor nodes */}
        {shown.map((e, i) => {
          const angle = (i / shown.length) * Math.PI * 2 - Math.PI / 2
          const nx = cx + Math.cos(angle) * rx
          const ny = cy + Math.sin(angle) * ry
          const short = e.name.length > 7 ? `${e.name.slice(0, 6)}…` : e.name
          return (
            <g
              key={e.key}
              className={`kr-graph-node kind-${e.kind}`}
              role="button"
              tabIndex={0}
              aria-label={`跳转到关联节点 ${e.name}（共同记忆 ${e.sharedCount} 条）`}
              onClick={() => onSelect(e.key)}
              onKeyDown={(ev) => {
                if (ev.key === 'Enter' || ev.key === ' ') {
                  ev.preventDefault()
                  onSelect(e.key)
                }
              }}
            >
              <circle cx={nx} cy={ny} r={16} />
              <text x={nx} y={ny + 3.5} textAnchor="middle" className="kr-graph-node-count">
                {e.sharedCount}
              </text>
              <text x={nx} y={ny + 29} textAnchor="middle" className="kr-graph-node-label">
                {short}
              </text>
            </g>
          )
        })}
      </svg>
      <div className="kr-neighbor-pills">
        {edges.map((e) => (
          <button key={e.key} type="button" className={`kr-neighbor-pill kind-${e.kind}`} onClick={() => onSelect(e.key)}>
            <NodeIcon kind={e.kind} size={12} />
            <span>{e.name}</span>
            <span className="n">{e.sharedCount}</span>
          </button>
        ))}
      </div>
    </div>
  )
}

function FolderGroup({
  title,
  dirLabel,
  entries,
  selectedKey,
  onSelect,
  defaultOpen = true,
  limit = 12,
  searchTerm,
}: {
  title: string
  dirLabel: string
  entries: KnowledgeTreeEntry[]
  selectedKey: string
  onSelect: (key: string) => void
  defaultOpen?: boolean
  limit?: number
  searchTerm: string
}) {
  const [open, setOpen] = useState(defaultOpen)
  const [showAll, setShowAll] = useState(false)
  const [expandedAreas, setExpandedAreas] = useState<Record<string, boolean>>({})

  const filtered = useMemo(() => {
    if (!searchTerm) return entries
    const q = searchTerm.toLowerCase()
    return entries
      .map((e) => {
        const selfMatch = e.name.toLowerCase().includes(q) || (e.aliases ?? []).some((a) => a.toLowerCase().includes(q))
        const matchedChildren = (e.children ?? []).filter((c) => c.name.toLowerCase().includes(q))
        if (selfMatch) return e
        if (matchedChildren.length > 0) return { ...e, children: matchedChildren }
        return null
      })
      .filter((x): x is KnowledgeTreeEntry => x !== null)
  }, [entries, searchTerm])

  if (filtered.length === 0) return null
  const isOpen = Boolean(searchTerm) || open
  const visible = showAll || searchTerm ? filtered : filtered.slice(0, limit)

  return (
    <div className="kr-folder">
      <button type="button" className="kr-folder-head" aria-expanded={isOpen} onClick={() => setOpen((v) => !v)}>
        {isOpen ? <ChevronDown size={13} aria-hidden /> : <ChevronRight size={13} aria-hidden />}
        {isOpen ? <FolderOpen size={14} className="kr-folder-ic" aria-hidden /> : <Folder size={14} className="kr-folder-ic" aria-hidden />}
        <span className="kr-folder-title">{title}</span>
        <span className="kr-folder-dir">{dirLabel}</span>
        <span className="kr-folder-n">{filtered.length}</span>
      </button>
      {isOpen && (
        <ul className="kr-folder-list">
          {visible.map((e) => {
            const hasChildren = (e.children?.length ?? 0) > 0
            const areaOpen = Boolean(searchTerm) || Boolean(expandedAreas[e.key])
            return (
              <li key={e.key}>
                <div className={`kr-tree-row${selectedKey === e.key ? ' on' : ''}`}>
                  {hasChildren ? (
                    <button
                      type="button"
                      className="kr-tree-caret"
                      aria-label={areaOpen ? `收起 ${e.name} 的子主题` : `展开 ${e.name} 的子主题`}
                      aria-expanded={areaOpen}
                      onClick={() => setExpandedAreas((prev) => ({ ...prev, [e.key]: !prev[e.key] }))}
                    >
                      {areaOpen ? <ChevronDown size={12} /> : <ChevronRight size={12} />}
                    </button>
                  ) : (
                    <span className="kr-tree-spacer" aria-hidden />
                  )}
                  <button type="button" className="kr-tree-item" onClick={() => onSelect(e.key)}>
                    <NodeIcon kind={e.kind} size={13} />
                    <span className="kr-tree-name">{e.name}</span>
                    {e.projectId && <span className="kr-tree-studio-dot" title="已关联工作室" />}
                    <span className="kr-tree-count">{e.count}</span>
                  </button>
                </div>
                {hasChildren && areaOpen && (
                  <ul className="kr-subtree">
                    {e.children!.slice(0, searchTerm ? 30 : 12).map((ch) => (
                      <li key={ch.key}>
                        <button
                          type="button"
                          className={`kr-tree-item sub${selectedKey === ch.key ? ' on' : ''}`}
                          onClick={() => onSelect(ch.key)}
                        >
                          <NodeIcon kind="topic" size={12} />
                          <span className="kr-tree-name">{ch.name}</span>
                          <span className="kr-tree-count">{ch.count}</span>
                        </button>
                      </li>
                    ))}
                  </ul>
                )}
              </li>
            )
          })}
          {!searchTerm && filtered.length > limit && (
            <li>
              <button type="button" className="kr-tree-more" onClick={() => setShowAll((v) => !v)}>
                {showAll ? '收起' : `展开全部 ${filtered.length} 项`}
              </button>
            </li>
          )}
        </ul>
      )}
    </div>
  )
}

export function KnowledgeRepoView({
  selectedKey,
  onSelectKey,
  onOpenMemory,
  onFilterInList,
}: {
  selectedKey: string
  onSelectKey: (key: string) => void
  onOpenMemory: (memoryId: string) => void
  onFilterInList: (entry: KnowledgeTreeEntry) => void
}) {
  const { state } = useStore()
  const toast = useToast()
  const timezone = state.settings.timezone ?? 'UTC'

  const [treeState, setTreeState] = useState<{ data: KnowledgeTree | null; error: string; busy: boolean }>({
    data: null,
    error: '',
    busy: true,
  })
  const [treeTick, setTreeTick] = useState(0)
  const [search, setSearch] = useState('')

  const [dossierState, setDossierState] = useState<{ key: string; data: KnowledgeNodeDossier | null; error: string; busy: boolean }>({
    key: '',
    data: null,
    error: '',
    busy: false,
  })
  const [nodeTick, setNodeTick] = useState(0)
  const [layerFilter, setLayerFilter] = useState<{ forKey: string; value: 'all' | 'semantic' | 'episodic' | 'reference' }>({
    forKey: '',
    value: 'all',
  })
  const [exporting, setExporting] = useState(false)

  useEffect(() => {
    let alive = true
    api<KnowledgeTree>('/v1/workspace/knowledge/tree')
      .then((data) => {
        if (alive) setTreeState({ data, error: '', busy: false })
      })
      .catch((e: unknown) => {
        if (alive) setTreeState((prev) => ({ data: prev.data, error: e instanceof Error ? e.message : '知识仓库目录没读出来', busy: false }))
      })
    return () => {
      alive = false
    }
  }, [treeTick])

  const tree = treeState.data
  const treeBusy = treeState.busy
  const treeError = treeState.error

  // Choose a sensible default node once tree arrives if none is selected in the URL.
  const activeKey = useMemo(() => {
    if (selectedKey) return selectedKey
    if (!tree) return ''
    return tree.projects[0]?.key ?? tree.me[0]?.key ?? tree.areas[0]?.key ?? tree.people[0]?.key ?? tree.places[0]?.key ?? ''
  }, [selectedKey, tree])

  useEffect(() => {
    if (!activeKey) return
    let alive = true
    api<KnowledgeNodeDossier>(`/v1/workspace/knowledge/node?key=${encodeURIComponent(activeKey)}&limit=50`)
      .then((data) => {
        if (alive) setDossierState({ key: activeKey, data, error: '', busy: false })
      })
      .catch((e: unknown) => {
        if (alive) setDossierState({ key: activeKey, data: null, error: e instanceof Error ? e.message : '节点档案没读出来', busy: false })
      })
    return () => {
      alive = false
    }
  }, [activeKey, nodeTick])

  const dossier = dossierState.key === activeKey ? dossierState.data : null
  const dossierBusy = Boolean(activeKey) && dossierState.key !== activeKey
  const dossierError = dossierState.key === activeKey ? dossierState.error : ''
  const activeLayer = layerFilter.forKey === activeKey ? layerFilter.value : 'all'
  const retryTree = () => {
    setTreeState((prev) => ({ ...prev, error: '', busy: true }))
    setTreeTick((n) => n + 1)
  }
  const retryNode = () => {
    setDossierState((prev) => ({ ...prev, error: '', busy: true }))
    setNodeTick((n) => n + 1)
  }

  const exportZip = async () => {
    setExporting(true)
    try {
      const resp = await fetch('/v1/workspace/knowledge/export.zip', { credentials: 'same-origin' })
      if (!resp.ok) throw new Error('导出失败，请稍后重试')
      triggerBlobDownload(await resp.blob(), 'pcas-knowledge-repo.zip')
      toast.show('已导出 Markdown 知识仓库（.zip）')
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '导出失败')
    } finally {
      setExporting(false)
    }
  }

  if (treeBusy && !tree) {
    return (
      <div className="sheet">
        <div className="mem-state" role="status">
          <Spinner />
          正在构建知识仓库视图…
        </div>
      </div>
    )
  }

  if (treeError && !tree) {
    return (
      <div className="sheet">
        <div className="mem-state failed" role="alert">
          <CircleAlert size={15} />
          <span>{treeError}</span>
          <Button size="sm" icon={<RotateCw size={13} />} onClick={retryTree}>
            重试
          </Button>
        </div>
      </div>
    )
  }

  if (!tree) return null

  const totalLayer = Math.max(1, tree.stats.semanticCount + tree.stats.episodicCount + tree.stats.referenceCount)
  const semPct = Math.round((tree.stats.semanticCount / totalLayer) * 100)
  const epiPct = Math.round((tree.stats.episodicCount / totalLayer) * 100)
  const refPct = Math.max(0, 100 - semPct - epiPct)

  const shownMemories = (dossier?.memories ?? []).filter((m) => activeLayer === 'all' || m.memoryLayer === activeLayer)

  return (
    <div className="kr-root">
      {/* Top Visual Overview Bar */}
      <section className="kr-hero" aria-label="知识仓库概览">
        <div className="kr-hero-top">
          <div>
            <h2 className="kr-hero-title">
              <Layers size={17} aria-hidden />
              虚拟知识仓库
            </h2>
            <p className="kr-hero-sub">底层网状关联内核的实时目录投影——左侧按树状浏览，右侧可视化查看关系图谱与分层记忆。</p>
          </div>
          <Button size="sm" variant="primary" icon={<Download size={14} />} disabled={exporting} onClick={() => void exportZip()}>
            {exporting ? '打包中…' : '导出 Markdown 仓库'}
          </Button>
        </div>

        <div className="kr-kpi-strip">
          <div className="kr-kpi">
            <span className="kr-kpi-val tone-semantic">{tree.stats.semanticCount}</span>
            <span className="kr-kpi-lbl">语义状态（核心）</span>
          </div>
          <div className="kr-kpi">
            <span className="kr-kpi-val tone-episodic">{tree.stats.episodicCount}</span>
            <span className="kr-kpi-lbl">情节经历</span>
          </div>
          <div className="kr-kpi">
            <span className="kr-kpi-val">{tree.stats.peopleCount + tree.stats.placeCount}</span>
            <span className="kr-kpi-lbl">人物与地点</span>
          </div>
          <div className="kr-kpi">
            <span className="kr-kpi-val">{tree.stats.projectCount + tree.stats.areaCount}</span>
            <span className="kr-kpi-lbl">工作室与领域</span>
          </div>
        </div>

        <div className="kr-layer-bar-wrap">
          <div className="kr-layer-bar" role="img" aria-label={`记忆分层：语义状态 ${semPct}%，情节经历 ${epiPct}%，参考资料 ${refPct}%`}>
            {tree.stats.semanticCount > 0 && <i className="seg-semantic" style={{ width: `${(tree.stats.semanticCount / totalLayer) * 100}%` }} />}
            {tree.stats.episodicCount > 0 && <i className="seg-episodic" style={{ width: `${(tree.stats.episodicCount / totalLayer) * 100}%` }} />}
            {tree.stats.referenceCount > 0 && <i className="seg-reference" style={{ width: `${(tree.stats.referenceCount / totalLayer) * 100}%` }} />}
          </div>
          <div className="kr-layer-legend">
            <span><i className="dot-semantic" />语义状态 {semPct}%</span>
            <span><i className="dot-episodic" />情节经历 {epiPct}%</span>
            <span><i className="dot-reference" />参考资料 {refPct}%</span>
            <span className="kr-layer-meta">
              原文 {tree.stats.sourceCount} 份 · 期限 {tree.stats.deadlineCount} 条 · 规则 {tree.stats.requirementCount} 条
            </span>
          </div>
        </div>
      </section>

      {/* Main 2-Column Repo Split */}
      <div className="kr-split">
        <aside className="kr-tree" aria-label="知识仓库目录树">
          <label className="search kr-tree-search">
            <Search size={14} />
            <input
              type="search"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="搜目录：人、项目、领域、地点…"
              aria-label="筛选知识仓库目录"
            />
          </label>
          <div className="kr-tree-scroll">
            <FolderGroup title="我本人" dirLabel="me/" entries={tree.me} selectedKey={activeKey} onSelect={onSelectKey} searchTerm={search.trim()} />
            <FolderGroup title="工作室 / 项目" dirLabel="projects/" entries={tree.projects} selectedKey={activeKey} onSelect={onSelectKey} searchTerm={search.trim()} />
            {(tree.organizations?.length ?? 0) > 0 && (
              <FolderGroup title="机构与公司" dirLabel="organizations/" entries={tree.organizations ?? []} selectedKey={activeKey} onSelect={onSelectKey} limit={12} searchTerm={search.trim()} />
            )}
            <FolderGroup title="人物圈" dirLabel="people/" entries={tree.people} selectedKey={activeKey} onSelect={onSelectKey} limit={10} searchTerm={search.trim()} />
            <FolderGroup title="生活与工作领域" dirLabel="areas/" entries={tree.areas} selectedKey={activeKey} onSelect={onSelectKey} limit={12} searchTerm={search.trim()} />
            {(tree.topics?.length ?? 0) > 0 && (
              <FolderGroup title="专题与话题" dirLabel="topics/" entries={tree.topics ?? []} selectedKey={activeKey} onSelect={onSelectKey} limit={10} defaultOpen={false} searchTerm={search.trim()} />
            )}
            <FolderGroup title="地点足迹" dirLabel="places/" entries={tree.places} selectedKey={activeKey} onSelect={onSelectKey} limit={10} defaultOpen={false} searchTerm={search.trim()} />
          </div>
        </aside>

        <section className="kr-dossier" aria-label="知识节点档案">
          {dossierBusy && !dossier && (
            <div className="mem-state" role="status">
              <Spinner />
              正在读取档案…
            </div>
          )}
          {dossierError && (
            <div className="mem-state failed" role="alert">
              <CircleAlert size={15} />
              <span>{dossierError}</span>
              <Button size="sm" icon={<RotateCw size={13} />} onClick={retryNode}>
                重试
              </Button>
            </div>
          )}
          {dossier && (
            <>
              <header className="kr-doc-head">
                <div className="kr-doc-path">
                  <BookOpen size={13} aria-hidden />
                  <span>pcas-repo / {dossier.node.path}</span>
                </div>
                <div className="kr-doc-title-row">
                  <div className="kr-doc-title-main">
                    <NodeIcon kind={dossier.node.kind} size={20} />
                    <h3>{dossier.node.name}</h3>
                    <span className="kr-kind-pill">{kindLabel[dossier.node.kind] ?? dossier.node.kind}</span>
                  </div>
                  <div className="kr-doc-actions">
                    {dossier.node.projectId && (
                      <Link className="btn btn-sm btn-primary" to={`/t/${dossier.node.projectId}`}>
                        打开工作室
                        <ArrowUpRight size={13} aria-hidden />
                      </Link>
                    )}
                    <button type="button" className="btn btn-sm" onClick={() => onFilterInList(dossier.node)}>
                      在记忆列表查看
                    </button>
                  </div>
                </div>
                <div className="kr-doc-meta">
                  <span>共 {dossier.totalMemories} 条关联记忆</span>
                  {dossier.earliestAt && <span>最早：{dossier.earliestAt.slice(0, 10)}</span>}
                  {dossier.latestAt && <span>最近：{dossier.latestAt.slice(0, 10)}</span>}
                  {dossier.node.geo?.lat != null && (
                    <span className="kr-geo-badge">
                      <MapPin size={11} aria-hidden />
                      已绑定地理围栏
                    </span>
                  )}
                  {(dossier.node.aliases?.length ?? 0) > 0 && (
                    <span className="kr-aliases">别名：{dossier.node.aliases!.join(' / ')}</span>
                  )}
                </div>
              </header>

              {/* Visual Analytics Row: Sparkbar + Layer/Category Distribution */}
              <div className="kr-viz-grid">
                <div className="kr-viz-card">
                  <div className="kr-viz-title">活跃时间节律（近 12 个活跃月）</div>
                  <MonthlySparkChart data={dossier.monthlyActivity} />
                </div>
                <div className="kr-viz-card">
                  <div className="kr-viz-title">记忆分层与内容构成</div>
                  <div className="kr-node-layers">
                    {(['semantic', 'episodic', 'reference'] as const).map((k) => {
                      const val = dossier.layerBreakdown[k]
                      const pct = dossier.totalMemories > 0 ? Math.round((val / dossier.totalMemories) * 100) : 0
                      return (
                        <div key={k} className="kr-node-layer-row">
                          <span className={`kr-node-layer-lbl tone-${k}`}>{layerMeta[k].label}</span>
                          <div className="kr-node-layer-track">
                            <div className={`kr-node-layer-fill seg-${k}`} style={{ width: `${pct}%` }} />
                          </div>
                          <span className="kr-node-layer-num">{val}</span>
                        </div>
                      )
                    })}
                  </div>
                  {dossier.categoryBreakdown.length > 0 && (
                    <div className="kr-cat-pills">
                      {dossier.categoryBreakdown.slice(0, 6).map((c) => (
                        <span key={c.category} className="kr-cat-pill">
                          {categoryLabels[c.category] ?? c.category}
                          <b>{c.count}</b>
                        </span>
                      ))}
                    </div>
                  )}
                </div>
              </div>

              {/* Interactive Cross-Linked Relationship Graph */}
              <div className="kr-viz-card kr-graph-card">
                <div className="kr-viz-head">
                  <span className="kr-viz-title">
                    <Network size={14} aria-hidden />
                    网状关联图谱（点任意节点直接跳转）
                  </span>
                  <span className="kr-viz-hint">数字 = 共同出现的记忆数</span>
                </div>
                <RelationConstellation
                  centerName={dossier.node.name}
                  centerKind={dossier.node.kind}
                  edges={dossier.relatedNodes}
                  onSelect={onSelectKey}
                />
              </div>

              {/* Related Deadlines */}
              {dossier.deadlines.length > 0 && (
                <div className="kr-viz-card">
                  <div className="kr-viz-title">
                    <CalendarClock size={14} aria-hidden />
                    关联期限与固定安排（{dossier.deadlines.length}）
                  </div>
                  <ul className="kr-dl-list">
                    {dossier.deadlines.map((d) => (
                      <li key={d.id}>
                        <button type="button" className="kr-dl-row" onClick={() => onOpenMemory(d.memoryId)}>
                          <span className="kr-dl-when">
                            {d.recurrence || (d.at ? formatDateTime(d.at, timezone) : '日期未明确')}
                          </span>
                          <span className="kr-dl-title">{d.title}</span>
                          {d.timeNote && <span className="kr-dl-note">{d.timeNote}</span>}
                        </button>
                      </li>
                    ))}
                  </ul>
                </div>
              )}

              {/* Layer-Filterable Memories */}
              <div className="kr-mem-section">
                <div className="kr-mem-head">
                  <span className="kr-viz-title">
                    <Sparkles size={14} aria-hidden />
                    节点下的结构化记忆（{shownMemories.length}{dossier.hasMore ? ` / ${dossier.totalMemories}` : ''}）
                  </span>
                  <div className="kr-layer-tabs" role="group" aria-label="按记忆层级筛选">
                    {(
                      [
                        { id: 'all', label: '全部', n: dossier.memories.length },
                        { id: 'semantic', label: '语义状态', n: dossier.memories.filter((m) => m.memoryLayer === 'semantic').length },
                        { id: 'episodic', label: '情节经历', n: dossier.memories.filter((m) => m.memoryLayer === 'episodic').length },
                        { id: 'reference', label: '参考资料', n: dossier.memories.filter((m) => m.memoryLayer === 'reference').length },
                      ] as const
                    ).map((f) => (
                      <button
                        key={f.id}
                        type="button"
                        className={`kr-layer-tab${activeLayer === f.id ? ' on' : ''}`}
                        onClick={() => setLayerFilter({ forKey: activeKey, value: f.id })}
                      >
                        {f.label}
                        <span>{f.n}</span>
                      </button>
                    ))}
                  </div>
                </div>

                {shownMemories.length === 0 ? (
                  <p className="kr-empty-mini">这一层下暂无记忆。</p>
                ) : (
                  <div className="kr-mem-list">
                    {shownMemories.map((m) => (
                      <button key={m.id} type="button" className="kr-mem-card" onClick={() => onOpenMemory(m.id)}>
                        <div className="kr-mem-card-top">
                          <span className={`kr-layer-badge tone-${m.memoryLayer}`}>
                            {layerMeta[m.memoryLayer]?.label ?? m.memoryLayer}
                          </span>
                          <span className="kr-mem-cat">
                            {m.category && m.category !== 'unknown'
                              ? categoryLabels[m.category] ?? m.category
                              : memoryKindLabel[m.kind as MemoryKind] ?? m.kind}
                          </span>
                          {m.trust && (
                            <span className="kr-mem-trust">
                              {memoryTrustLabel[m.trust as MemoryTrust] ?? m.trust}
                            </span>
                          )}
                          {m.expressedAt && <span className="kr-mem-date">{m.expressedAt.slice(0, 10)}</span>}
                        </div>
                        <p className="kr-mem-text">{m.text}</p>
                        {(m.mentions?.length ?? 0) > 0 && (
                          <div className="kr-mem-mentions">
                            {m.mentions!.slice(0, 5).map((name) => (
                              <span key={name} className="kr-mem-mention">
                                {name}
                              </span>
                            ))}
                          </div>
                        )}
                      </button>
                    ))}
                  </div>
                )}
              </div>
            </>
          )}
        </section>
      </div>
    </div>
  )
}
