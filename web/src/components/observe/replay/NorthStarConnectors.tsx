import { useLayoutEffect, useState } from 'react'
import type { FlowStepState } from './northStarData'

export interface ConnectorState {
  expand: FlowStepState
  sieve: FlowStepState
  assemble: FlowStepState
  rounds: FlowStepState
  hasRN: boolean
  finalReady: boolean
  selfActive: boolean
  candidatesLabel: string
  playing: boolean
}

interface Box {
  left: number
  top: number
  right: number
  bottom: number
  width: number
  height: number
  cx: number
  cy: number
}

interface WirePath {
  id: string
  d: string
  color: 'green' | 'blue' | 'orange' | 'purple'
  dashed?: boolean
  lit: boolean
  arrow?: boolean
  dotAt?: [number, number]
}

interface WireLabel {
  id: string
  x: number
  y: number
  text: string
  color: 'green' | 'blue' | 'orange' | 'purple'
  lit: boolean
  vertical?: boolean
}

function measureAnchors(root: HTMLElement): { w: number; h: number; boxes: Record<string, Box> } {
  const rr = root.getBoundingClientRect()
  const boxes: Record<string, Box> = {}
  root.querySelectorAll<HTMLElement>('[data-ns-anchor]').forEach((el) => {
    const key = el.dataset.nsAnchor
    if (!key) return
    const r = el.getBoundingClientRect()
    if (r.width === 0 && r.height === 0) return
    const left = r.left - rr.left
    const top = r.top - rr.top
    boxes[key] = {
      left,
      top,
      right: left + r.width,
      bottom: top + r.height,
      width: r.width,
      height: r.height,
      cx: left + r.width / 2,
      cy: top + r.height / 2,
    }
  })
  return { w: rr.width, h: rr.height, boxes }
}

/** Orthogonal polyline with smooth rounded corners. */
function ortho(pts: [number, number][], radius = 10): string {
  if (pts.length < 2) return ''
  let d = `M ${pts[0][0].toFixed(1)} ${pts[0][1].toFixed(1)}`
  for (let i = 1; i < pts.length - 1; i++) {
    const [x0, y0] = pts[i - 1]
    const [x1, y1] = pts[i]
    const [x2, y2] = pts[i + 1]
    const d1 = Math.hypot(x1 - x0, y1 - y0)
    const d2 = Math.hypot(x2 - x1, y2 - y1)
    const r = Math.min(radius, d1 / 2, d2 / 2)
    if (r < 1) {
      d += ` L ${x1.toFixed(1)} ${y1.toFixed(1)}`
      continue
    }
    const ax = x1 - ((x1 - x0) / d1) * r
    const ay = y1 - ((y1 - y0) / d1) * r
    const bx = x1 + ((x2 - x1) / d2) * r
    const by = y1 + ((y2 - y1) / d2) * r
    d += ` L ${ax.toFixed(1)} ${ay.toFixed(1)} Q ${x1.toFixed(1)} ${y1.toFixed(1)} ${bx.toFixed(1)} ${by.toFixed(1)}`
  }
  const last = pts[pts.length - 1]
  d += ` L ${last[0].toFixed(1)} ${last[1].toFixed(1)}`
  return d
}

function buildGeometry(w: number, boxes: Record<string, Box>, st: ConnectorState) {
  const wires: WirePath[] = []
  const labels: WireLabel[] = []
  if (w < 680) return { wires, labels }

  const q = boxes.question
  const ret = boxes.retrieval
  const res = boxes.results
  const grp = boxes.graph
  const jev = boxes.jev
  const pDir = boxes['prefix-dir']
  const pCtx = boxes['prefix-ctx']
  const pPrm = boxes['prefix-prompt']
  const self = boxes.self
  const r1 = boxes['r1-infer']
  const rn = boxes.rn
  const fin = boxes.final
  const sec = boxes.secondary

  const litExpand = st.expand !== 'idle'
  const litSieve = st.sieve !== 'idle'
  const litAssemble = st.assemble !== 'idle'
  const litRounds = st.hasRN && st.rounds !== 'idle'
  const litDirect = !st.hasRN && st.finalReady

  // 1. Question -> Retrieval (green) & Question -> Prefix 3 cards (blue)
  if (q && ret) {
    const midY = (q.bottom + ret.top) / 2
    wires.push({
      id: 'q-ret',
      d: ortho([
        [q.cx, q.bottom],
        [q.cx, midY],
        [ret.cx, midY],
        [ret.cx, ret.top - 3],
      ]),
      color: 'green',
      lit: litExpand,
      arrow: true,
    })
  }
  if (q && pDir && pCtx && pPrm) {
    const midY = (q.bottom + pDir.top) / 2
    for (const [id, target] of [
      ['q-dir', pDir],
      ['q-ctx', pCtx],
      ['q-prm', pPrm],
    ] as const) {
      wires.push({
        id,
        d: ortho([
          [q.cx, q.bottom],
          [q.cx, midY],
          [target.cx, midY],
          [target.cx, target.top - 3],
        ]),
        color: 'blue',
        lit: litAssemble,
        arrow: true,
      })
    }
  }

  // 2. Left retrieval spine: retrieval -> results -> graph -> jev -> r1
  if (ret && res) {
    wires.push({
      id: 'ret-res',
      d: ortho([
        [ret.cx, ret.bottom],
        [res.cx, res.top - 3],
      ]),
      color: 'green',
      lit: litExpand,
      arrow: true,
    })
  }
  if (res && grp) {
    wires.push({
      id: 'res-grp',
      d: ortho([
        [res.cx, res.bottom],
        [grp.cx, grp.top - 3],
      ]),
      color: 'green',
      lit: litExpand,
      arrow: true,
    })
  }
  if (grp && jev) {
    wires.push({
      id: 'grp-jev',
      d: ortho([
        [grp.cx, grp.bottom],
        [jev.cx, jev.top - 3],
      ]),
      color: 'green',
      lit: litSieve,
      arrow: true,
    })
    labels.push({
      id: 'lbl-cands',
      x: grp.cx + 44,
      y: (grp.bottom + jev.top) / 2,
      text: st.candidatesLabel,
      color: 'green',
      lit: litSieve,
    })
  }
  if (jev && r1) {
    const y = Math.max(jev.top + 18, Math.min(jev.bottom - 18, r1.cy))
    wires.push({
      id: 'jev-r1',
      d: ortho([
        [jev.right, y],
        [r1.left - 3, y],
      ]),
      color: 'green',
      lit: litAssemble,
      arrow: true,
    })
    labels.push({
      id: 'lbl-needed',
      x: (jev.right + r1.left) / 2,
      y: y - 12,
      text: '所需记忆',
      color: 'green',
      lit: litAssemble,
    })
  }

  // 3. Right prefix collector (3 cards -> horizontal collector -> trunk -> r1) + self memory plug-in
  if (pDir && pCtx && pPrm && r1) {
    const collectY = Math.max(pDir.bottom, pCtx.bottom, pPrm.bottom) + 20
    const trunkX = r1.cx
    for (const [id, src] of [
      ['c-dir', pDir],
      ['c-ctx', pCtx],
      ['c-prm', pPrm],
    ] as const) {
      wires.push({
        id,
        d: ortho([
          [src.cx, src.bottom],
          [src.cx, collectY],
          [trunkX, collectY],
        ]),
        color: 'blue',
        lit: litAssemble,
      })
    }
    wires.push({
      id: 'merge-trunk',
      d: ortho([
        [trunkX, collectY],
        [trunkX, r1.top - 3],
      ]),
      color: 'blue',
      lit: litAssemble,
      arrow: true,
      dotAt: [trunkX, collectY],
    })
    const labelY = self ? self.cy + 36 : (collectY + r1.top) / 2
    labels.push({
      id: 'lbl-merge',
      x: trunkX - 42,
      y: Math.min(labelY, r1.top - 22),
      text: '合并输入',
      color: 'blue',
      lit: litAssemble,
    })
    if (self) {
      wires.push({
        id: 'self-merge',
        d: ortho([
          [self.left, self.cy],
          [trunkX + 4, self.cy],
        ]),
        color: 'blue',
        lit: st.selfActive && litAssemble,
        arrow: true,
      })
    }
  }

  // 4. R1 -> RN (继续推理) & R1 -> Final Answer (直接作答)
  if (r1 && rn) {
    const startX = r1.left + r1.width * 0.32
    const midY = (r1.bottom + rn.top) / 2 + 4
    wires.push({
      id: 'r1-rn',
      d: ortho([
        [startX, r1.bottom],
        [startX, midY],
        [rn.cx, midY],
        [rn.cx, rn.top - 3],
      ]),
      color: 'blue',
      lit: litRounds,
      arrow: true,
    })
    labels.push({
      id: 'lbl-cont',
      x: (startX + rn.cx) / 2,
      y: midY - 12,
      text: '继续推理',
      color: 'blue',
      lit: litRounds,
    })
  }
  if (r1 && fin) {
    const dropX = Math.min(r1.right - 28, Math.max(fin.left + 28, r1.left + r1.width * 0.72))
    wires.push({
      id: 'r1-fin',
      d: ortho([
        [dropX, r1.bottom],
        [dropX, fin.top - 3],
      ]),
      color: 'blue',
      lit: litDirect,
      arrow: true,
    })
    labels.push({
      id: 'lbl-direct',
      x: dropX + 36,
      y: (r1.bottom + fin.top) / 2,
      text: '直接作答',
      color: 'blue',
      lit: litDirect,
    })
  }
  if (rn && fin) {
    wires.push({
      id: 'rn-fin',
      d: ortho([
        [rn.right, rn.cy],
        [fin.left - 3, fin.cy],
      ]),
      color: 'blue',
      lit: st.hasRN && st.finalReady,
      arrow: true,
    })
    labels.push({
      id: 'lbl-enough',
      x: (rn.right + fin.left) / 2,
      y: rn.cy - 12,
      text: '信息充足',
      color: 'blue',
      lit: st.hasRN && st.finalReady,
    })
  }

  // 5. RN <-> Secondary Query (orange down + purple return UP)
  if (rn && sec) {
    const downX = rn.left + Math.min(54, rn.width * 0.22)
    const upX = rn.right - Math.min(72, rn.width * 0.25)
    wires.push({
      id: 'rn-sec',
      d: ortho([
        [downX, rn.bottom],
        [downX, sec.top - 3],
      ]),
      color: 'orange',
      dashed: true,
      lit: litRounds,
      arrow: true,
    })
    labels.push({
      id: 'lbl-ask-sec',
      x: downX + 54,
      y: (rn.bottom + sec.top) / 2,
      text: 'AI 按需发起查询',
      color: 'orange',
      lit: litRounds,
    })
    wires.push({
      id: 'sec-rn',
      d: ortho([
        [upX, sec.top],
        [upX, rn.bottom + 3],
      ]),
      color: 'purple',
      dashed: true,
      lit: litRounds,
      arrow: true,
    })
    labels.push({
      id: 'lbl-ret-rn',
      x: upX + 66,
      y: (rn.bottom + sec.top) / 2,
      text: '工具结果直接返回 RN',
      color: 'purple',
      lit: litRounds,
    })
  }

  // 6. Left orange dashed "按需调用" bus: secondary.left -> rail -> graph.left & retrieval.left
  if (sec && ret && grp) {
    const railX = Math.max(18, Math.min(sec.left, ret.left) - 30)
    const topY = ret.cy
    const midY = grp.cy
    const botY = sec.top + 36
    wires.push({
      id: 'rail-spine',
      d: ortho([
        [sec.left, botY],
        [railX, botY],
        [railX, topY],
        [ret.left - 3, topY],
      ]),
      color: 'orange',
      dashed: true,
      lit: litRounds,
      arrow: true,
    })
    wires.push({
      id: 'rail-grp',
      d: ortho([
        [railX, midY],
        [grp.left - 3, midY],
      ]),
      color: 'orange',
      dashed: true,
      lit: litRounds,
      arrow: true,
      dotAt: [railX, midY],
    })
    labels.push({
      id: 'lbl-demand',
      x: railX,
      y: (midY + botY) / 2,
      text: '按需调用',
      color: 'orange',
      lit: litRounds,
      vertical: true,
    })
  }

  return { wires, labels }
}

const STROKE: Record<WirePath['color'], string> = {
  green: '#10b981',
  blue: '#2563eb',
  orange: '#d97706',
  purple: '#7c3aed',
}

export function NorthStarConnectors({
  boardEl,
  state,
  layoutKey,
}: {
  boardEl: HTMLDivElement | null
  state: ConnectorState
  layoutKey: string
}) {
  const [measured, setMeasured] = useState<{ w: number; h: number; boxes: Record<string, Box> }>({
    w: 0,
    h: 0,
    boxes: {},
  })

  useLayoutEffect(() => {
    if (!boardEl) return
    const update = () => setMeasured(measureAnchors(boardEl))
    update()
    const ro = new ResizeObserver(update)
    ro.observe(boardEl)
    return () => ro.disconnect()
  }, [boardEl, layoutKey])

  const { wires, labels } = buildGeometry(measured.w, measured.boxes, state)
  if (measured.w < 680 || wires.length === 0) return null

  return (
    <svg
      className={'ns-connectors' + (state.playing ? ' is-playing' : '')}
      width={measured.w}
      height={measured.h}
      viewBox={`0 0 ${measured.w} ${measured.h}`}
      aria-hidden="true"
    >
      <defs>
        {(['green', 'blue', 'orange', 'purple'] as const).map((c) => (
          <marker
            key={c}
            id={`ns-arr-${c}`}
            viewBox="0 0 10 10"
            refX="7"
            refY="5"
            markerWidth="6.5"
            markerHeight="6.5"
            orient="auto-start-reverse"
          >
            <path d="M 1 1.5 L 8.5 5 L 1 8.5 z" fill={STROKE[c]} />
          </marker>
        ))}
      </defs>

      {wires.map((wire) => (
        <g key={wire.id} className={`ns-wire ns-wire-${wire.color}` + (wire.lit ? ' is-lit' : '')}>
          <path
            d={wire.d}
            fill="none"
            stroke={STROKE[wire.color]}
            strokeWidth={wire.lit ? 2 : 1.5}
            strokeDasharray={wire.dashed ? '5 4' : undefined}
            strokeLinecap="round"
            strokeLinejoin="round"
            markerEnd={wire.arrow ? `url(#ns-arr-${wire.color})` : undefined}
          />
          {wire.dotAt && <circle cx={wire.dotAt[0]} cy={wire.dotAt[1]} r={3.5} fill={STROKE[wire.color]} />}
        </g>
      ))}

      {labels.map((lbl) =>
        lbl.vertical ? (
          <g key={lbl.id} className={`ns-wlbl ns-wlbl-${lbl.color}` + (lbl.lit ? ' is-lit' : '')}>
            <rect x={lbl.x - 12} y={lbl.y - 34} width={24} height={68} rx={12} className="ns-wlbl-bg" />
            <text
              x={lbl.x}
              y={lbl.y}
              textAnchor="middle"
              dominantBaseline="central"
              style={{ writingMode: 'vertical-rl' }}
            >
              {lbl.text}
            </text>
          </g>
        ) : (
          <text
            key={lbl.id}
            x={lbl.x}
            y={lbl.y}
            textAnchor="middle"
            dominantBaseline="central"
            className={`ns-wlbl-text ns-wlbl-${lbl.color}` + (lbl.lit ? ' is-lit' : '')}
          >
            {lbl.text}
          </text>
        ),
      )}
    </svg>
  )
}
