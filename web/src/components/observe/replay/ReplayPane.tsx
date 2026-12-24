import { useCallback, useMemo, useRef, useState, type KeyboardEvent } from 'react'
import { Cpu, Download, FileJson, Maximize2, Minimize2, Minus, Plus, RotateCcw, RotateCw, Undo2 } from 'lucide-react'
import { useUsageCallReplay } from '../../../store/observe'
import { useToast } from '../../../store/toast'
import { Modal } from '../../Overlay'
import { Button, Spinner, Tag } from '../../ui'
import { downloadReplayJSON } from './exportReplay'
import { ReplayCanvas, type ReplayCameraHandle } from './ReplayCanvas'
import { ReplayControls } from './ReplayControls'
import { ReplayInspector } from './ReplayInspector'
import { deriveFrame, formatReplayMs, prepareReplay, withAssemblyBands } from './replayFrame'
import { canvasLabel, parseReplayBundle, STAGE_LABEL, type ObserveReplayBundle, type ReplayStage } from './types'
import { useReplayClock } from './useReplayClock'

const NO_STAGES: ReplayStage[] = []
const NO_STOPS: number[] = []

function ImportModal({ onClose, onLoad }: { onClose: () => void; onLoad: (bundle: ObserveReplayBundle, name: string) => void }) {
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
          <Button variant="quiet" onClick={onClose}>取消</Button>
          <Button variant="primary" disabled={!text.trim()} onClick={() => load(text, name)}>载入</Button>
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
      {error && <p className="form-error" role="alert">{error}</p>}
    </Modal>
  )
}

/** Apple Silicon 5-Column Causal Circuit Pipeline + Linear 4.0 Slow-Motion Debugger.
 *  Works online from the usage record or fully offline from any `coyume.replay/v1` file. */
export function ReplayPane({
  usageId,
  onOpenRoundInAssembly,
}: {
  usageId: string | null
  onOpenCacheXRay?: () => void
  onOpenRoundInAssembly?: (round: number) => void
}) {
  const toast = useToast()
  const [offline, setOffline] = useState<{ bundle: ObserveReplayBundle; name: string } | null>(null)
  const [importing, setImporting] = useState(false)
  const [picked, setPicked] = useState<{ bundleId: string; nodeId: string } | null>(null)
  const stageRef = useRef<HTMLDivElement>(null)
  const [fullscreen, setFullscreen] = useState(false)
  const [notesOpen, setNotesOpen] = useState(false)
  const [trayOpen, setTrayOpen] = useState(false)
  const [cameraCtrl, setCameraCtrl] = useState<ReplayCameraHandle | null>(null)
  const handleCameraChange = useCallback((next: ReplayCameraHandle) => {
    setCameraCtrl(next)
  }, [])

  const remote = useUsageCallReplay(offline ? null : usageId)
  const parsed = useMemo(() => (remote.phase === 'ready' ? parseReplayBundle(remote.data) : null), [remote.data, remote.phase])
  const source = offline?.bundle ?? (parsed?.ok ? parsed.bundle : null)
  const bundle = useMemo(() => (source ? withAssemblyBands(source) : null), [source])
  const prepared = bundle ? prepareReplay(bundle) : null
  const clock = useReplayClock(
    prepared?.durationMs ?? 0,
    prepared?.stops ?? NO_STOPS,
    bundle?.stages ?? NO_STAGES,
    bundle ? `${offline ? 'offline:' : ''}${bundle.id}` : 'none',
  )
  const frame = bundle ? deriveFrame(bundle, clock.cursorMs) : null
  const selectedId = bundle && picked?.bundleId === bundle.id ? picked.nodeId : null
  const selected =
    bundle && selectedId && frame?.visibleNodes.has(selectedId)
      ? bundle.nodes.find((n) => n.id === selectedId) ?? null
      : null

  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key === 'Escape') {
      if (selected) setPicked(null)
      else if (fullscreen) setFullscreen(false)
      else if (notesOpen) setNotesOpen(false)
      else if (trayOpen) setTrayOpen(false)
      else if (clock.playing) clock.pause()
      else return
      stageRef.current?.focus({ preventScroll: true })
      e.preventDefault()
      e.stopPropagation()
      return
    }
    if (clock.handleKey(e)) {
      e.preventDefault()
      e.stopPropagation()
    }
  }

  // Only show an alarming warning badge for genuine missing telemetry, NOT visual Top-K candidate folding (`node_limit`)
  const onlyFoldedLowScore =
    Boolean(bundle) &&
    !bundle!.coverage.complete &&
    bundle!.coverage.missing.length > 0 &&
    bundle!.coverage.missing.every((g) => g === 'node_limit')
  const hasRealCoverageGap = Boolean(bundle) && !bundle!.coverage.complete && !onlyFoldedLowScore

  const metaParts = [
    bundle?.summary.durationMs ? formatReplayMs(bundle.summary.durationMs) : '',
    bundle?.summary.model || '',
  ].filter(Boolean)

  const toolbar = (
    <div className="rp-toolbar">
      <div className="rp-title">
        <Cpu size={16} aria-hidden="true" />
        <strong>{bundle?.summary.title || '执行因果慢镜头'}</strong>
        {metaParts.length > 0 && <span className="rp-title-meta obs-mono">{metaParts.join(' · ')}</span>}
        {bundle?.query.text && <span className="rp-query" title={bundle.query.text}>{bundle.query.text}</span>}
        {onlyFoldedLowScore && <span className="rp-title-meta">已按相关性折叠其余候选</span>}
        {hasRealCoverageGap && <Tag tone="warning">数据不全</Tag>}
        {offline && <Tag tone="info">离线</Tag>}
      </div>
      <div className="rp-toolbar-actions">
        {bundle && cameraCtrl && (
          <div className="rp-zoom-pill" role="group" aria-label="画布缩放控制">
            <button type="button" className="rp-zoom-btn" aria-label="缩小画布" onClick={cameraCtrl.zoomOut}>
              <Minus size={13} />
            </button>
            <span className="rp-zoom-val obs-mono">{cameraCtrl.zoomPct}%</span>
            <button type="button" className="rp-zoom-btn" aria-label="放大画布" onClick={cameraCtrl.zoomIn}>
              <Plus size={13} />
            </button>
            <button type="button" className="rp-zoom-btn" aria-label="重置视图" title="重置视图 (0)" onClick={cameraCtrl.reset}>
              <RotateCcw size={12.5} />
            </button>
            <button
              type="button"
              className="rp-zoom-btn"
              aria-label={fullscreen ? '退出全屏' : '全屏回放'}
              title={fullscreen ? '退出全屏' : '全屏回放'}
              onClick={() => {
                setFullscreen((v) => !v)
                stageRef.current?.focus({ preventScroll: true })
              }}
            >
              {fullscreen ? <Minimize2 size={12.5} /> : <Maximize2 size={12.5} />}
            </button>
          </div>
        )}
        <Button size="sm" variant="quiet" icon={<FileJson size={13} />} onClick={() => setImporting(true)}>
          加载离线 JSON
        </Button>
        <Button
          size="sm"
          variant="quiet"
          icon={<Download size={13} />}
          disabled={!bundle}
          onClick={() => {
            if (!source) return
            downloadReplayJSON(source)
            toast.show('已导出脱敏回放 JSON')
          }}
        >
          导出脱敏 JSON
        </Button>
      </div>
    </div>
  )

  const modal = importing && (
    <ImportModal
      onClose={() => setImporting(false)}
      onLoad={(b, name) => {
        setNotesOpen(false)
        setTrayOpen(false)
        setOffline({ bundle: b, name })
        setPicked(null)
        setImporting(false)
        toast.show(`已载入离线回放：${name}`)
      }}
    />
  )

  if (!bundle || !frame) {
    let body
    if (!usageId && !offline) body = <span>这条记录没有可回放的调用。可以加载离线 coyume.replay/v1 JSON。</span>
    else if (remote.phase === 'loading') body = <><Spinner /><span>正在读取回放…</span></>
    else if (remote.notFound) body = <span>这次调用还没有回放数据。可以加载离线 coyume.replay/v1 JSON。</span>
    else if (parsed && !parsed.ok) body = <span role="alert">回放数据格式不对：{parsed.error}</span>
    else body = (
      <span role="alert">
        回放没读出来：{remote.problem}{' '}
        <Button size="sm" icon={<RotateCw size={13} />} onClick={remote.reload}>重试</Button>
      </span>
    )
    return (
      <div className="obs-wb-pane rp-pane">
        {toolbar}
        <div className="obs-empty-callout rp-empty" role="status">{body}</div>
        {modal}
      </div>
    )
  }

  const dropped = bundle.nodes.filter((n) => frame.jev.get(n.id) === 'dropped')
  const select = (id: string) => {
    clock.pause()
    const target = bundle.nodes.find((n) => n.id === id)
    if (target && target.atMs > frame.cursorMs) clock.seek(target.atMs)
    setPicked({ bundleId: bundle.id, nodeId: id })
  }

  return (
    <div className="obs-wb-pane rp-pane">
      {toolbar}
      {offline && (
        <div className="rp-offline" role="status">
          <span>离线回放：{offline.name}</span>
          {usageId && (
            <Button size="sm" variant="quiet" icon={<Undo2 size={13} />} onClick={() => { setOffline(null); setPicked(null) }}>
              回到在线数据
            </Button>
          )}
        </div>
      )}
      <div
        ref={stageRef}
        className={`rp-stage${fullscreen ? ' fullscreen' : ''}`}
        role="region"
        tabIndex={0}
        aria-label="慢动作回放（空格播放/暂停，←/→ 单步，1/2/3 切换速度，Esc 关闭详情）"
        onKeyDown={onKeyDown}
      >
        <ReplayCanvas
          key={bundle.id}
          bundle={bundle}
          frame={frame}
          playing={clock.playing}
          speed={clock.speed}
          selectedId={selected?.id ?? null}
          onSelect={select}
          onCameraChange={handleCameraChange}
        >
          {selected && (
            <ReplayInspector
              key={selected.id}
              bundle={bundle}
              node={selected}
              verdict={frame.jev.get(selected.id)}
              onOpenRoundInAssembly={offline ? undefined : onOpenRoundInAssembly}
              onSelect={select}
              onClose={() => {
                setPicked(null)
                stageRef.current?.focus({ preventScroll: true })
              }}
            />
          )}
        </ReplayCanvas>
        <ReplayControls clock={clock} frame={frame} stages={bundle.stages}>
          {dropped.length > 0 && (
            <button type="button" className="rp-tray" aria-expanded={trayOpen} onClick={() => setTrayOpen(!trayOpen)}>
              {trayOpen ? '收起已筛除项' : `已筛除 ${dropped.length} 条`}
            </button>
          )}
          {frame.selfNotes.length > 0 && (
            <button type="button" className="rp-notes-toggle" aria-expanded={notesOpen} onClick={() => setNotesOpen(!notesOpen)}>
              ┤ 自我笔记 · {frame.selfNotes.length}
            </button>
          )}
          {fullscreen && (
            <button
              type="button"
              className="rp-tray"
              onClick={() => {
                setFullscreen(false)
                stageRef.current?.focus({ preventScroll: true })
              }}
            >
              退出全屏
            </button>
          )}
        </ReplayControls>
        <div className="rp-status-bar" aria-live="polite">
          <span>{frame.event?.label || bundle.stages[frame.stageIndex]?.summary || STAGE_LABEL[frame.stage]}</span>
          <span className="obs-mono">空格 播放 · ←/→ 单步 · 滚轮/WASD 漫游</span>
        </div>
        {notesOpen && frame.selfNotes.length > 0 && (
          <ul className="rp-self-notes" aria-label="自我泳道笔记">
            {frame.selfNotes.map((n) => (
              <li key={n.id}>
                {n.terminal && <span aria-label="终止于自我泳道">┤ </span>}
                {n.text}
              </li>
            ))}
          </ul>
        )}
        {trayOpen && dropped.length > 0 && (
          <ul className="rp-tray-list">
            {dropped.map((n) => (
              <li key={n.id}>
                <button type="button" className="link-btn" onClick={() => select(n.id)}>{canvasLabel(n)}</button>
              </li>
            ))}
          </ul>
        )}
      </div>
      {modal}
    </div>
  )
}

export default ReplayPane
