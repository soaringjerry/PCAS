import { pathSummary, reviewStart } from './review'
import { summarizePreJevExclusions } from './contextTimeline'
import type { Lens } from './SignalKey'
import { useCallback, useEffect, useMemo, useRef, useState, type KeyboardEvent } from 'react'
import { Info, X, Download, FileJson, Maximize2, Minimize2, Minus, Plus, RotateCw, Undo2 } from 'lucide-react'
import { useUsageCallReplay } from '../../../store/observe'
import { useToast } from '../../../store/toast'
import { Modal } from '../../Overlay'
import { Button, Spinner } from '../../ui'
import { downloadReplayJSON } from './exportReplay'
import { delivered } from './delivery'
import { completeReplay } from './completeReplay'
import { useMemoryGraph } from './useMemoryGraph'
import { isMemory, matchLabel } from './memoryMap'
import { ReplayCanvas, type ReplayCameraHandle } from './ReplayCanvas'
import { NorthStarFlow, type NorthStarListKey } from './NorthStarFlow'
import { ReplayPrefixDrawer } from './ReplayPrefixDrawer'
import { ReplaySpectrum } from '../cache/ReplaySpectrum'
import type { AssemblyRound } from '../assemblyRounds'
import type { PromptSection } from '../../../domain/observePrompt'
import { activeRoundAt, gapLabel, toolContext, verdictText } from './signal'
import { ReplayControls } from './ReplayControls'
import { ReplayInspector } from './ReplayInspector'
import { deriveFrame, formatReplayMs, prepareReplay, withAssemblyBands } from './replayFrame'
import { canvasLabel, parseReplayBundle, STAGE_LABEL, type ObserveReplayBundle, type ReplayStage } from './types'
import { useReplayClock } from './useReplayClock'

type InspectorPick = { bundleId: string; nodeId: string; scrollTop?: number; previous?: InspectorPick }

const NO_STAGES: ReplayStage[] = []
const NO_STOPS: number[] = []

function ImportModal({
  onClose,
  onLoad,
}: {
  onClose: () => void
  onLoad: (bundle: ObserveReplayBundle, name: string) => void
}) {
  const [text, setText] = useState('')
  const [name, setName] = useState('粘贴的 JSON')
  const [error, setError] = useState('')
  const load = (raw: string, from: string) => {
    let json: unknown
    try {
      json = JSON.parse(raw)
    } catch {
      setError('不是有效的 JSON。')
      return
    }
    const parsed = parseReplayBundle(json)
    if (!parsed.ok) {
      setError(`不是可用的 coyume.replay/v1 回放：${parsed.error}`)
      return
    }
    onLoad(parsed.bundle, from)
  }
  return (
    <Modal
      title="加载离线回放 JSON"
      onClose={onClose}
      actions={
        <>
          <Button variant="quiet" onClick={onClose}>
            取消
          </Button>
          <Button variant="primary" disabled={!text.trim()} onClick={() => load(text, name)}>
            载入
          </Button>
        </>
      }
    >
      <p className="small muted">离线回放完全在本机解析，不会发出任何网络请求。</p>
      <label className="rp-file">
        <span>选择文件</span>
        <input
          type="file"
          accept="application/json,.json"
          aria-label="选择回放 JSON 文件"
          onChange={async (e) => {
            const file = e.target.files?.[0]
            if (!file) return
            const raw = await file.text()
            setName(file.name)
            setText(raw)
            setError('')
            load(raw, file.name)
          }}
        />
      </label>
      <textarea
        className="textarea rp-paste"
        aria-label="粘贴回放 JSON"
        placeholder='{"schema": "coyume.replay/v1", …}'
        value={text}
        onChange={(e) => {
          setText(e.target.value)
          setName('粘贴的 JSON')
          setError('')
        }}
      />
      {error && (
        <p className="form-error" role="alert">
          {error}
        </p>
      )}
    </Modal>
  )
}

export function ReplayPane({
  usageId,
  conversation,
  promptSections,
  assemblyRounds,
  onOpenCacheXRay,
  onOpenRoundInAssembly,
}: {
  usageId: string | null
  conversation?: { question: string; answer: string } | null
  promptSections?: PromptSection[]
  assemblyRounds?: AssemblyRound[]
  onOpenCacheXRay?: () => void
  onOpenRoundInAssembly?: (round: number) => void
}) {
  const toast = useToast()
  const [offline, setOffline] = useState<{ bundle: ObserveReplayBundle; name: string } | null>(null)
  const [importing, setImporting] = useState(false)
  const [picked, setPicked] = useState<InspectorPick | null>(null)
  const stageRef = useRef<HTMLDivElement>(null)
  const [expanded, setExpanded] = useState(false)
  const [fullscreen, setFullscreen] = useState(false)
  const [list, setList] = useState<null | NorthStarListKey>(null)
  useEffect(() => {
    if (!fullscreen) return
    const overflow = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    return () => {
      document.body.style.overflow = overflow
    }
  }, [fullscreen])
  const [lens, setLens] = useState<Lens | null>(null)
  const [viewMode, setViewMode] = useState<'flow' | 'map'>(() =>
    typeof window !== 'undefined' && new URLSearchParams(window.location.search).get('replayView') === 'map'
      ? 'map'
      : 'flow',
  )
  const [cameraCtrl, setCameraCtrl] = useState<ReplayCameraHandle | null>(null)
  const handleCameraChange = useCallback((next: ReplayCameraHandle) => {
    setCameraCtrl(next)
  }, [])

  const remote = useUsageCallReplay(offline ? null : usageId)
  const parsed = useMemo(
    () => (remote.phase === 'ready' ? parseReplayBundle(remote.data, true) : null),
    [remote.data, remote.phase],
  )
  const source = offline?.bundle ?? (parsed?.ok ? parsed.bundle : null)
  const bundle = useMemo(() => (source ? withAssemblyBands(completeReplay(source)) : null), [source])
  const graph = useMemoryGraph(offline || !bundle ? null : usageId)
  const prepared = bundle ? prepareReplay(bundle) : null
  const clock = useReplayClock(
    prepared?.durationMs ?? 0,
    prepared?.stops ?? NO_STOPS,
    bundle?.stages ?? NO_STAGES,
    bundle ? `${offline ? 'offline:' : ''}${bundle.id}` : 'none',
    bundle?.rounds?.length || bundle?.nodes.filter((n) => n.kind === 'round').length,
    bundle?.nodes.filter(isMemory).length,
    bundle ? reviewStart(bundle) : undefined,
  )
  const frame = bundle ? deriveFrame(bundle, clock.cursorMs) : null
  const selectedId = !clock.playing && bundle && picked?.bundleId === bundle.id ? picked.nodeId : null
  const selected =
    bundle && selectedId && frame?.visibleNodes.has(selectedId)
      ? (bundle.nodes.find((n) => n.id === selectedId) ?? null)
      : null

  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key === 'Escape') {
      if (selected) setPicked(null)
      else if (list) setList(null)
      else if (lens) setLens(null)
      else if (fullscreen) setFullscreen(false)
      else if (clock.playing) clock.pause()
      else return
      stageRef.current?.focus({ preventScroll: true })
      e.preventDefault()
      e.stopPropagation()
      return
    }
    if (clock.handleKey(e)) {
      setPicked(null)
      setList(null)
      e.preventDefault()
      e.stopPropagation()
    }
  }

  const actions = (
    <div className="rp-actions">
      {bundle && (
        <div className="rp-mode-switch" role="group" aria-label="回放视图模式">
          <button
            type="button"
            aria-pressed={viewMode === 'flow'}
            onClick={() => setViewMode('flow')}
          >
            架构流
          </button>
          <button
            type="button"
            aria-pressed={viewMode === 'map'}
            onClick={() => setViewMode('map')}
          >
            星图
          </button>
        </div>
      )}
      {bundle && viewMode === 'map' && cameraCtrl && (
        <>
          <button type="button" className="rp-zoom" aria-label="缩小画布" title="缩小" onClick={cameraCtrl.zoomOut}>
            <Minus size={15} />
          </button>
          <button
            type="button"
            className="rp-reset"
            aria-label="重置视图"
            title="重置视图 (0)"
            onClick={cameraCtrl.reset}
          >
            {cameraCtrl.zoomPct}%
          </button>
          <button type="button" className="rp-zoom" aria-label="放大画布" title="放大" onClick={cameraCtrl.zoomIn}>
            <Plus size={15} />
          </button>
          <i />
        </>
      )}
      <button
        type="button"
        title="加载离线 JSON"
        onClick={() => {
          clock.pause()
          setImporting(true)
        }}
      >
        <FileJson size={16} />
      </button>
      {source && (
        <>
          <button
            type="button"
            title="导出脱敏 JSON"
            onClick={() => {
              downloadReplayJSON(source)
              toast.show('已导出脱敏回放 JSON')
            }}
          >
            <Download size={16} />
          </button>
          <button
            type="button"
            title={fullscreen ? '退出全屏' : '全屏回放'}
            onClick={() => {
              setFullscreen(!fullscreen)
              stageRef.current?.focus({ preventScroll: true })
            }}
          >
            {fullscreen ? <Minimize2 size={16} /> : <Maximize2 size={16} />}
          </button>
        </>
      )}
    </div>
  )
  const modal = importing && (
    <ImportModal
      onClose={() => setImporting(false)}
      onLoad={(b, name) => {
        setList(null)
        setLens(null)
        setOffline({ bundle: b, name })
        setPicked(null)
        setImporting(false)
        toast.show(`已载入离线回放：${name}`)
      }}
    />
  )

  if (!bundle || !frame || !prepared) {
    let body
    if (!usageId && !offline) body = <span>这条记录没有可回放的调用。可以加载离线 coyume.replay/v1 JSON。</span>
    else if (remote.phase === 'loading')
      body = (
        <>
          <Spinner />
          <span>正在读取回放…</span>
        </>
      )
    else if (remote.notFound) body = <span>这次调用还没有回放数据。可以加载离线 coyume.replay/v1 JSON。</span>
    else if (parsed && !parsed.ok) body = <span role="alert">回放数据格式不对：{parsed.error}</span>
    else
      body = (
        <span role="alert">
          回放没读出来：{remote.problem}{' '}
          <Button size="sm" icon={<RotateCw size={13} />} onClick={remote.reload}>
            重试
          </Button>
        </span>
      )
    return (
      <div className="obs-wb-pane rp-pane">
        {actions}
        <div className="obs-empty-callout rp-empty" role="status">
          {body}
        </div>
        {modal}
      </div>
    )
  }

  const recall = bundle.nodes.filter(isMemory)
  const decisions = prepared.jev
  const decisionVerdict = (n: (typeof bundle.nodes)[number]) =>
    decisions.get(n.id) ??
    bundle.jevDecisions.find((d) => d.nodeId === n.id || d.refNodeId === n.id)?.verdict
  const sieved = bundle.nodes.filter((n) => frame.jev.has(n.id) && n.drawer !== 'vault' && n.drawer !== 'private')
  const jevCount = (verdict: 'keep' | 'open' | 'dropped') => {
    if (bundle.jevDecisions.length > 0) {
      let n = 0
      for (const d of bundle.jevDecisions) {
        const v = frame.jev.get(d.nodeId) ?? (frame.stage === 'rounds' || frame.stage === 'assemble' || frame.stage === 'sieve' ? d.verdict : undefined)
        if (v === verdict) n++
      }
      return n
    }
    return sieved.filter((n) => decisionVerdict(n) === verdict).length
  }
  const rounds = bundle.nodes.filter((n) => n.kind === 'round')
  const toolCount = bundle.rounds?.length
    ? bundle.rounds.reduce((sum, r) => sum + r.toolCount, 0) +
      bundle.selfNotes.filter((n) => n.source === 'tool').length
    : undefined
  const tools = bundle.nodes.filter((n) => n.kind === 'tool' || n.attrs?.fromTool === 1)
  const self = bundle.nodes.filter((n) => n.lane === 'self')
  const hasContextEvents = (bundle.contextEvents?.length ?? 0) > 0
  const hopNodeIds = new Set<string>()
  const vectorNodeIds = new Set<string>()
  const dynamicCtxIds = new Set<string>()
  if (!hasContextEvents) {
    for (const e of bundle.edges) {
      if (e.via === 'vector') vectorNodeIds.add(e.to)
      if (e.via === 'hop' && e.basis === 'recorded') {
        const target = bundle.nodes.find((n) => n.id === e.to)
        if (target && target.memorySource !== 'plan' && target.kind !== 'entity') hopNodeIds.add(e.to)
      }
    }
  }
  for (const ev of bundle.contextEvents ?? []) {
    if (!ev.memoryId) continue
    const m = bundle.nodes.find((n) => n.memoryId === ev.memoryId || n.id === ev.memoryId)
    if (!m) continue
    if (ev.source === 'graph_hop') {
      hopNodeIds.add(m.id)
      dynamicCtxIds.add(m.id)
    } else if (ev.source === 'vector_seed') {
      vectorNodeIds.add(m.id)
      dynamicCtxIds.add(m.id)
    } else if (ev.source === 'retrieval' || ev.source === 'jev_open') {
      dynamicCtxIds.add(m.id)
    }
  }
  const staticPaths = new Set(['stable', 'handover', 'history', 'workspace', 'anchor', 'plan', 'proof', 'heavy', 'tool'])
  const retrievalNodes = recall.filter((n) => {
    if (n.memorySource === 'tool' || n.memorySource === 'plan' || n.lane === 'self' || n.kind === 'entity') return false
    if (n.drawer === 'vault' || n.drawer === 'private') return false
    if (n.memorySource === 'candidate' || frame.jev.has(n.id) || dynamicCtxIds.has(n.id)) return true
    if (n.reviewPath && staticPaths.has(n.reviewPath)) return false
    if (n.memorySource === 'reference') return false
    return n.stage === 'expand'
  })
  const graphNodes = retrievalNodes.filter((n) => hopNodeIds.has(n.id))
  const vectorRetrievalCount = retrievalNodes.filter((n) => vectorNodeIds.has(n.id)).length
  const lists: Record<NorthStarListKey, typeof bundle.nodes> = {
    retrieval: retrievalNodes,
    graph: graphNodes,
    jev: sieved,
    tools: bundle.nodes.filter((n) => n.kind === 'round' || tools.includes(n)),
    self,
    bp1: [],
    bp2: [],
    bp3: [],
    assembly: bundle.nodes.filter((n) => n.stage === 'assemble'),
    answer: recall.filter((n) => delivered(bundle, frame, n) && n.memorySource !== 'reference'),
    data: [],
  }
  const titles: Record<NorthStarListKey, string> = {
    retrieval: '混合检索命中',
    graph: '图谱联想展开',
    jev: 'JEV 筛选',
    tools: '逐轮查证',
    self: '自我记忆',
    bp1: '系统提示词 · BP1',
    bp2: '目录与摘要 · BP2',
    bp3: '对话历史 · BP3',
    assembly: '提示词组装',
    answer: '最终答案',
    data: '记录与时间',
  }
  const kept = jevCount('keep')
  const opened = jevCount('open')
  const dropped = jevCount('dropped')
  const sent = recall.filter((n) => delivered(bundle, frame, n))
  const dynamicSent = sent.filter((n) => n.memorySource !== 'reference' && !(n.reviewPath && staticPaths.has(n.reviewPath)))
  const initial = recall.filter((n) => n.memorySource !== 'tool' && frame.visibleNodes.has(n.id))
  const groups = pathSummary(initial, frame)
  const jevCheckedIds = new Set<string>()
  for (const n of initial) {
    const decisionKey = bundle.jevDecisions.find((d) => d.refNodeId === n.id)?.nodeId ?? n.id
    if (frame.jev.has(decisionKey)) jevCheckedIds.add(n.id)
  }
  const exclusions = summarizePreJevExclusions(initial, frame, jevCheckedIds, (n) => Boolean(delivered(bundle, frame, n)))
  const unconfirmed = exclusions.unconfirmed
  const select = (id: string, previous?: InspectorPick) => {
    const target = bundle.nodes.find((n) => n.id === id)
    if (!target) return
    clock.pause()
    const moment = decisions.has(id)
      ? Math.max(target.atMs, prepared.decisionTimes.get(id) ?? prepared.sieveStartMs)
      : target.atMs
    if (moment > frame.cursorMs) clock.seek(moment)
    setList(null)
    setLens(null)
    setPicked({ bundleId: bundle.id, nodeId: id, previous })
  }
  const close = () => {
    setList(null)
    setPicked(null)
    stageRef.current?.focus({ preventScroll: true })
  }
  const toggleList = (key: NonNullable<typeof list>) => {
    setLens(null)
    clock.pause()
    setPicked(null)
    setList(list === key ? null : key)
  }
  const gaps = bundle.coverage.missing
  const gap = !bundle.coverage.complete && (!gaps.length || gaps.some((g) => g !== 'node_limit' && g !== 'no_baseline'))
  const coverageLabel = gap
    ? '数据不全'
    : gaps.includes('no_baseline')
      ? '无缓存基线'
      : bundle.memoryDetails?.length
        ? '摘要折叠'
        : '记录受限'
  const round = activeRoundAt(bundle, frame.cursorMs, selected)
  // An owner trace can contain text deliberately withheld by the replay
  // endpoint. Only use the turn response when the exact question is visible.
  const turn = !offline && bundle.query.text && bundle.query.text === conversation?.question ? conversation : null
  const title = bundle.query.text || bundle.summary.title
  const overlays = (
    <>
      {list && (
        <aside className="rp-inspector rp-list" aria-label={titles[list]}>
          <div className="rp-inspector-head">
            <strong>{titles[list]}</strong>
            <button type="button" aria-label="关闭列表" onClick={close}>
              <X size={16} />
            </button>
          </div>
          {list === 'data' ? (
            <>
              <p>
                {bundle.summary.model} · 调用耗时{' '}
                {bundle.summary.durationMs ? formatReplayMs(bundle.summary.durationMs) : '未记录'}
              </p>
              {bundle.contextEvents?.length ? (
                <p>记录了 {bundle.contextEvents.length} 次上下文变更。编号为执行顺序，目标层不代表已经送入。</p>
              ) : (
                <p>本次没有逐条上下文变更记录，按可核对的召回与写入证据回放。</p>
              )}
              <p>回放按事件顺序慢放。未记录联想来源时，只显示调用引用。各轮详情提供实测耗时。</p>
              {recall.some((n) => n.logicalOrder) && (
                <p>逐条点亮按阶段内的逻辑顺序播放。记录未提供每条记忆的独立耗时。</p>
              )}
              <p>
                {graph?.nodes?.length
                  ? '星图沿用当前知识图谱的坐标。没有精确匹配的引用单独定位。灰点包含未唤醒的记忆，彩色线路只显示本次记录。'
                  : offline
                    ? '离线回放仅展示包内记录，不读取知识图谱。'
                    : '当前图谱不可用，只显示本次调用的记录。'}
              </p>
              {graph && <p>本次显示当前星图的 {graph.nodes.filter((n) => !n.hidden).length} 个节点。</p>}
              {gaps.map((g) => (
                <p key={g}>
                  {g === 'no_baseline'
                    ? '没有可对比的缓存基线，无法核对前缀复用。'
                    : g === 'node_limit' && bundle.memoryDetails?.length && bundle.contextEvents?.length
                      ? '摘要只保留了部分节点。星图按逐条上下文记录补充站点。'
                      : g === 'node_limit' && bundle.memoryDetails?.length
                        ? '在线回放补充了已记录的记忆。脱敏文件仍保留原有数量限制。'
                        : gapLabel[g] || g}
                </p>
              ))}
              <dl className="rp-facts">
                {bundle.stages.map((s) => (
                  <div key={s.key}>
                    <dt>{STAGE_LABEL[s.key]}</dt>
                    <dd>
                      {s.status === 'skipped'
                        ? '跳过'
                        : s.status === 'partial'
                          ? '记录不全'
                          : s.timing === 'measured'
                            ? '实测 ' + formatReplayMs(s.endMs - s.startMs)
                            : '逻辑顺序'}
                    </dd>
                  </div>
                ))}
              </dl>
            </>
          ) : list === 'bp1' || list === 'bp2' || list === 'bp3' ? (
            <ReplayPrefixDrawer
              kind={list}
              bundle={bundle}
              offline={Boolean(offline)}
              promptSections={promptSections}
              onOpenCacheXRay={onOpenCacheXRay}
              onOpenRoundInAssembly={onOpenRoundInAssembly}
            />
          ) : list === 'answer' ? (
            <>
              <p>
                {bundle.summary.model} · 总耗时{' '}
                {bundle.summary.durationMs ? formatReplayMs(bundle.summary.durationMs) : '未记录'}
                {dynamicSent.length > 0 ? ` · 动态召回送入 ${dynamicSent.length} 条记忆` : ' · 基于常驻上下文作答'}
              </p>
              {turn?.answer ? (
                <p className="rp-answer-full">{turn.answer}</p>
              ) : (
                <p>当前回放包未内联完整回复正文，可切换到上方「输入输出」查看完整回答。</p>
              )}
              {!offline && onOpenRoundInAssembly && (
                <button
                  type="button"
                  className="rp-item rp-round"
                  onClick={() => onOpenRoundInAssembly(bundle.rounds?.length || rounds.length || 1)}
                >
                  <span>在提示词组装中查看终轮输入</span>
                  <em>跳转</em>
                </button>
              )}
              {dynamicSent.length > 0 && (
                <>
                  <p className="rp-provenance">本轮动态召回并送入主脑的记忆（点任意条目查看详情）：</p>
                  {dynamicSent.map((n) => (
                    <button type="button" className={'rp-item rp-' + n.kind} key={n.id} onClick={() => select(n.id)}>
                      <span>
                        {n.alias && !canvasLabel(n).startsWith(n.alias) && <small>{n.alias} </small>}
                        {canvasLabel(n)}
                      </span>
                      <em>{verdictText(decisionVerdict(n)) || '已送入'}</em>
                    </button>
                  ))}
                </>
              )}
            </>
          ) : (
            <>
              {list === 'retrieval' && (
                <p>
                  首轮混合检索共召回 {retrievalNodes.length} 条（含向量 {vectorRetrievalCount} 条 · 图谱关系跳{' '}
                  {graphNodes.length} 条）
                  {exclusions.trimmed > 0 ? `；其中 ${exclusions.trimmed} 条在送审前因预算或重复被裁剪` : ''}
                  。点任意一条查看原文与打分。
                </p>
              )}
              {list === 'graph' && (
                <p>
                  {graphNodes.length > 0
                    ? `沿知识图谱实体关系展开 ${graphNodes.length} 条联想记录，点任意一条查看关联路径与来源。`
                    : '本轮未产生额外的图谱关系跳。'}
                </p>
              )}
              {list === 'assembly' && bundle.assembly?.segments?.length ? (
                <dl className="rp-facts">
                  {bundle.assembly.segments.map((seg) => (
                    <div key={seg.id}>
                      <dt>{seg.label || seg.bp.toUpperCase()}</dt>
                      <dd>{seg.bytes >= 1024 ? `${(seg.bytes / 1024).toFixed(1)} KB` : `${seg.bytes} B`}</dd>
                    </div>
                  ))}
                </dl>
              ) : null}
              {list === 'assembly' && !offline && onOpenCacheXRay && (
                <button type="button" className="rp-item rp-round" onClick={onOpenCacheXRay}>
                  <span>查看前缀缓存 X-Ray 对照</span>
                  <em>打开</em>
                </button>
              )}
              {list === 'assembly' && !offline && onOpenRoundInAssembly && (
                <button type="button" className="rp-item rp-round" onClick={() => onOpenRoundInAssembly(1)}>
                  <span>在提示词组装中查看首轮完整分段</span>
                  <em>跳转</em>
                </button>
              )}
              {list === 'jev' && (sieved.length > 0 || kept + opened + dropped > 0) && (
                <p>
                  保留 {kept} · 调原文 {opened} · 筛除 {dropped}
                </p>
              )}
              {list === 'jev' && (
                <p>系统交替选取动态记忆和原文片段，最多交给 JEV 审阅 32 条。送入主脑按首轮提示词核对。</p>
              )}
              {list === 'jev' && !!groups.other.length && <p className="rp-provenance">{groups.text}</p>}
              {list === 'jev' && exclusions.summaryText && <p className="rp-provenance">{exclusions.summaryText}</p>}
              {list === 'jev' && frame.stage === 'rounds' && unconfirmed > 0 && (
                <p>另有 {unconfirmed} 条没有筛选结论，也没有证据确认送入主脑。</p>
              )}
              {lists[list].length === 0 && (
                <p>
                  {list === 'jev' && groups.candidates && frame.stage === 'sieve'
                    ? '尚未给出筛选结论。'
                    : list === 'jev' && gaps.includes('unlinked_review')
                      ? gapLabel.unlinked_review
                      : '本次没有可核对的记录。'}
                </p>
              )}
              {lists[list].map((n) => {
                const meta =
                  n.lane === 'self'
                    ? n.attrs?.fromTool
                      ? '工具读取'
                      : n.attrs?.related
                        ? '回看关联'
                        : ''
                    : n.kind === 'tool'
                      ? toolContext(n, bundle).caption
                      : verdictText(decisionVerdict(n)) || exclusions.reasonByNode.get(n.id) || ''
                return (
                  <button type="button" className={'rp-item rp-' + n.kind} key={n.id} onClick={() => select(n.id)}>
                    <span>
                      {n.alias && !canvasLabel(n).startsWith(n.alias) && <small>{n.alias} </small>}
                      {canvasLabel(n)}
                    </span>
                    <em>{meta}</em>
                  </button>
                )
              })}
            </>
          )}
        </aside>
      )}
      {selected && (
        <ReplayInspector
          key={JSON.stringify([offline ? null : usageId, bundle.id, selected.id])}
          graphMatch={offline ? undefined : matchLabel(selected, graph)}
          bundle={bundle}
          node={selected}
          usageId={offline ? null : usageId}
          frame={frame}
          assemblyRounds={offline ? undefined : assemblyRounds}
          onOpenRoundInAssembly={offline ? undefined : onOpenRoundInAssembly}
          onSelect={(id, scrollTop) => select(id, picked ? { ...picked, scrollTop } : undefined)}
          onBack={picked?.previous ? () => setPicked(picked.previous ?? null) : undefined}
          scrollTop={picked?.scrollTop}
          onClose={close}
        />
      )}
    </>
  )
  const cacheSpectrum = bundle.cacheXRay ? (
    <ReplaySpectrum
      report={bundle.cacheXRay}
      activeRound={round}
      onOpen={offline ? undefined : onOpenCacheXRay}
    />
  ) : undefined
  return (
    <div className="obs-wb-pane rp-pane">
      <div
        ref={stageRef}
        className={'rp-stage' + (fullscreen ? ' fullscreen' : '')}
        data-expanded={expanded}
        role="region"
        tabIndex={0}
        aria-label="慢动作回放（空格播放/暂停，←/→ 单步，1/2/3 切换速度，Esc 关闭详情）"
        onKeyDown={onKeyDown}
      >
        <div className="rp-toolbar">
          <div className="rp-title">
            <strong title={title}>{title}</strong>
            {offline && (
              <button
                type="button"
                title={offline.name}
                onClick={() => {
                  if (usageId) {
                    close()
                    setOffline(null)
                  }
                }}
              >
                离线{' '}
                {usageId && (
                  <>
                    <Undo2 size={12} /> 回到在线数据
                  </>
                )}
              </button>
            )}
          </div>
          <div className="rp-index">
            <button
              type="button"
              title="图中已点亮的记录和总数，含定位实体、引用、候选与工具来源"
              onClick={() => stageRef.current?.querySelector<HTMLInputElement>('.sn-find input')?.focus()}
            >
              记录{' '}
              <b>
                {recall.filter((n) => frame.visibleNodes.has(n.id)).length}/{recall.length}
              </b>
            </button>
            <button
              type="button"
              aria-expanded={list === 'jev'}
              title="JEV 已给出筛选结论的候选数"
              onClick={() => toggleList('jev')}
            >
              JEV <b>{sieved.length || '—'}</b>
            </button>
            <span aria-hidden="true">·</span>
            <button
              type="button"
              className="rp-input-focus"
              title="在图中查看已确认进入首轮提示词的记忆"
              aria-pressed={lens === 'input'}
              onClick={() => {
                clock.pause()
                close()
                setLens(lens === 'input' ? null : 'input')
              }}
            >
              送入主脑 <b>{sent.length || (frame.stage === 'rounds' ? 0 : '—')}</b>
            </button>
            <button type="button" aria-expanded={list === 'tools'} onClick={() => toggleList('tools')}>
              <b>{bundle.rounds?.length || rounds.length || '—'}</b> 轮 · <b>{toolCount ?? (tools.length || '—')}</b>{' '}
              工具
            </button>
            {expanded && lists.assembly.length > 0 && (
              <button type="button" aria-expanded={list === 'assembly'} onClick={() => toggleList('assembly')}>
                组装
              </button>
            )}
            {self.length > 2 && (
              <button
                type="button"
                className="rp-diary"
                aria-expanded={list === 'self'}
                onClick={() => toggleList('self')}
              >
                自我 <b>{self.length}</b>
              </button>
            )}
            <button
              type="button"
              className={'rp-data' + (gap ? ' gap' : '')}
              aria-expanded={list === 'data'}
              aria-label="记录与时间"
              onClick={() => toggleList('data')}
            >
              {(gap || gaps.length > 0) && <span>{coverageLabel}</span>}
              <Info size={14} />
            </button>
          </div>
          {actions}
        </div>
        {viewMode === 'flow' ? (
          <NorthStarFlow
            bundle={bundle}
            frame={frame}
            prepared={prepared}
            playing={clock.playing}
            selectedId={selected?.id ?? null}
            answer={turn?.answer}
            highlightDelivered={lens === 'input'}
            cache={cacheSpectrum}
            onSelect={select}
            onOpenList={toggleList}
            onOpenRoundInAssembly={offline ? undefined : onOpenRoundInAssembly}
          >
            {overlays}
          </NorthStarFlow>
        ) : (
          <ReplayCanvas
            key={bundle.id}
            bundle={bundle}
            frame={frame}
            lens={lens}
            setLens={(v) => {
              if (v) clock.pause()
              setLens(v)
            }}
            answer={turn?.answer}
            expanded={expanded}
            onExpand={() => setExpanded(!expanded)}
            cache={cacheSpectrum}
            playing={clock.playing}
            graph={graph}
            usageId={offline ? null : usageId}
            selectedId={selected?.id ?? null}
            onSelect={select}
            onClearSelection={() => {
              setPicked(null)
              setList(null)
            }}
            onCameraChange={handleCameraChange}
          >
            {overlays}
          </ReplayCanvas>
        )}
        {!bundle.cacheXRay && expanded && !!bundle.assembly?.segments.length && (
          <div className="rp-segments">
            组装 · 无缓存对照{' '}
            {bundle.assembly.segments.map((s) => (
              <span key={s.id} title={s.label}>
                {s.bp.toUpperCase()} {s.bytes} B
              </span>
            ))}
          </div>
        )}
        <ReplayControls
          bundle={bundle}
          clock={clock}
          frame={frame}
          stages={bundle.stages}
          onNavigate={() => {
            setPicked(null)
            setList(null)
          }}
        />
      </div>
      {modal}
    </div>
  )
}
export default ReplayPane
