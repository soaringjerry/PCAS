import { useMemo, useState, type KeyboardEvent } from 'react'
import { Download, FileJson, Film, RotateCw, Undo2 } from 'lucide-react'
import { useUsageCallReplay } from '../../../store/observe'
import { useToast } from '../../../store/toast'
import { Modal } from '../../Overlay'
import { Button, Spinner, Tag } from '../../ui'
import { segmentsFromSizes } from '../cache/types'
import { PromptSegmentRuler } from '../cache/PromptSegmentRuler'
import { downloadReplayJSON } from './exportReplay'
import { ReplayCanvas } from './ReplayCanvas'
import { ReplayControls } from './ReplayControls'
import { ReplayInspector } from './ReplayInspector'
import { deriveFrame, prepareReplay } from './replayFrame'
import { parseReplayBundle, type ObserveReplayBundle, type ReplayStage } from './types'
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

/** Slow-motion local graph replay. Works online from the usage record or fully offline
 *  from any `coyume.replay/v1` file. */
export function ReplayPane({ usageId, onOpenCacheXRay }: { usageId: string | null; onOpenCacheXRay?: () => void }) {
  const toast = useToast()
  const [offline, setOffline] = useState<{ bundle: ObserveReplayBundle; name: string } | null>(null)
  const [importing, setImporting] = useState(false)
  const [picked, setPicked] = useState<{ bundleId: string; nodeId: string } | null>(null)
  const [trayOpen, setTrayOpen] = useState(false)
  const remote = useUsageCallReplay(offline ? null : usageId)
  const parsed = useMemo(() => (remote.phase === 'ready' ? parseReplayBundle(remote.data) : null), [remote.data, remote.phase])
  const bundle = offline?.bundle ?? (parsed?.ok ? parsed.bundle : null)
  const prepared = bundle ? prepareReplay(bundle) : null
  const clock = useReplayClock(prepared?.durationMs ?? 0, prepared?.stops ?? NO_STOPS, bundle?.stages ?? NO_STAGES, bundle ? `${offline ? 'offline:' : ''}${bundle.id}` : 'none')
  const frame = bundle ? deriveFrame(bundle, clock.cursorMs) : null
  const selectedId = bundle && picked?.bundleId === bundle.id ? picked.nodeId : null
  const selected = bundle && selectedId ? bundle.nodes.find((n) => n.id === selectedId) ?? null : null

  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key === 'Escape') {
      if (selected) setPicked(null)
      else if (clock.playing) clock.pause()
      else return
      e.preventDefault()
      e.stopPropagation()
      return
    }
    if (clock.handleKey(e)) {
      e.preventDefault()
      e.stopPropagation()
    }
  }

  const toolbar = (
    <div className="rp-toolbar">
      <div className="rp-title">
        <Film size={16} aria-hidden="true" />
        <strong>{bundle?.summary.title || '慢动作回放'}</strong>
        {bundle && !bundle.coverage.complete && <Tag tone="warning">数据不全</Tag>}
        {offline && <Tag tone="info">离线</Tag>}
      </div>
      <div className="rp-toolbar-actions">
        <Button size="sm" variant="quiet" icon={<FileJson size={13} />} onClick={() => setImporting(true)}>
          加载离线 JSON
        </Button>
        <Button
          size="sm"
          variant="quiet"
          icon={<Download size={13} />}
          disabled={!bundle}
          onClick={() => {
            if (!bundle) return
            downloadReplayJSON(bundle)
            toast.show('已导出脱敏回放 JSON')
          }}
        >
          导出脱敏回放 JSON
        </Button>
      </div>
    </div>
  )

  const modal = importing && (
    <ImportModal
      onClose={() => setImporting(false)}
      onLoad={(b, name) => {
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

  const assembleStart = bundle.stages.find((s) => s.key === 'assemble')?.startMs ?? Infinity
  const dropped = bundle.nodes.filter((n) => frame.jev.get(n.id) === 'dropped')
  const xr = bundle.cacheXRay
  const current = bundle.assembly ? segmentsFromSizes(bundle.assembly.segments) : xr?.segments.current ?? []
  const baseline = xr?.segments.baseline ?? []
  const prefix = xr?.commonPrefixBytes ?? bundle.assembly?.commonPrefixBytes ?? 0
  const fracture = baseline.length > 0 ? (xr?.divergence?.byteOffset ?? xr?.rawMismatchByte ?? null) : null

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
      {bundle.query.text && <p className="rp-query">「{bundle.query.text}」</p>}
      <div
        className="rp-stage"
        role="region"
        tabIndex={0}
        aria-label="慢动作回放（空格播放/暂停，←/→ 单步，1/2/3 切换速度，Esc 关闭详情）"
        onKeyDown={onKeyDown}
      >
        <ReplayCanvas key={bundle.id} bundle={bundle} frame={frame} playing={clock.playing} speed={clock.speed} selectedId={selectedId} onSelect={(id) => setPicked({ bundleId: bundle.id, nodeId: id })} />
        <ReplayControls clock={clock} frame={frame} stages={bundle.stages} />
        <p className="rp-caption" aria-live="polite">
          {frame.event ? frame.event.label : bundle.stages[frame.stageIndex]?.summary || ' '}
        </p>
        {selected && <ReplayInspector bundle={bundle} node={selected} verdict={frame.jev.get(selected.id)} onSelect={(id) => setPicked({ bundleId: bundle.id, nodeId: id })} onClose={() => setPicked(null)} />}
      </div>
      {frame.selfNotes.length > 0 && (
        <ul className="rp-self-notes" aria-label="自我泳道笔记">
          {frame.selfNotes.map((n) => (
            <li key={n.id} className={n.terminal ? 'terminal' : undefined}>
              {n.terminal && <span className="rp-stop-glyph" aria-label="终止于自我泳道">⊣</span>}
              {n.text}
            </li>
          ))}
        </ul>
      )}
      {dropped.length > 0 && (
        <div className="rp-tray">
          <button type="button" className="link-btn" aria-expanded={trayOpen} onClick={() => setTrayOpen((v) => !v)}>
            {trayOpen ? '收起已筛掉的' : `已筛掉 ${dropped.length} 条`}
          </button>
          {trayOpen && (
            <ul className="rp-tray-list">
              {dropped.map((n) => (
                <li key={n.id}>
                  <button type="button" className="link-btn" onClick={() => setPicked({ bundleId: bundle.id, nodeId: n.id })}>{n.drawer === 'vault' ? '保险箱条目' : n.label}</button>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
      {frame.cursorMs >= assembleStart && current.length > 0 && (
        <div className="rp-assembly">
          <h4 className="cx-sub">第 5 段 · 提示词装配</h4>
          <PromptSegmentRuler current={current} baseline={baseline} commonPrefixBytes={prefix} fractureByte={fracture} onFracture={onOpenCacheXRay} label="回放装配标尺" />
        </div>
      )}
      {modal}
    </div>
  )
}

export default ReplayPane
