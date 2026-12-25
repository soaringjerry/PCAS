import { useLayoutEffect, useState } from 'react'
import type { FlowRoundCard, FlowStepState } from './northStarData'

export interface ConnectorState {
  expand: FlowStepState
  sieve: FlowStepState
  assemble: FlowStepState
  rounds: FlowStepState
  rnRounds: FlowRoundCard[]
  finalReady: boolean
  selfActive: boolean
  candidatesLabel: string
  deliveredLabel: string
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
  pulse?: boolean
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
  anchor?: 'start' | 'middle' | 'end'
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
  const fin = boxes.final

  const litExpand = st.expand !== 'idle'
  const litSieve = st.sieve !== 'idle'
  const litAssemble = st.assemble !== 'idle'
  const hasRN = st.rnRounds.length > 0

  // 1. Question -> Retrieval (green) & Prefix 3 cards (blue)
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
      pulse: st.expand === 'active',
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
        pulse: st.assemble === 'active' && id === 'q-ctx',
        arrow: true,
      })
    }
  }

  // 2. Left retrieval spine
  if (ret && res) {
    wires.push({
      id: 'ret-res',
      d: ortho([
        [ret.cx, ret.bottom],
        [res.cx, res.top - 3],
      ]),
      color: 'green',
      lit: litExpand,
      pulse: st.expand === 'active',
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
      pulse: st.expand === 'active',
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
      pulse: st.sieve === 'active',
      arrow: true,
    })
    labels.push({
      id: 'lbl-cands',
      x: grp.cx + 12,
      y: (grp.bottom + jev.top) / 2,
      text: st.candidatesLabel,
      color: 'green',
      lit: litSieve,
      anchor: 'start',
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
      pulse: st.assemble === 'active',
      arrow: true,
    })
    labels.push({
      id: 'lbl-needed',
      x: (jev.right + r1.left) / 2,
      y: y - 12,
      text: st.deliveredLabel,
      color: 'green',
      lit: litAssemble,
    })
  }

  // 3. Right prefix 3-way collector -> 合并输入 -> R1 Inference + Self-Memory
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
      pulse: st.assemble === 'active',
      arrow: true,
      dotAt: [trunkX, collectY],
    })
    const labelY = self ? self.cy + 34 : (collectY + r1.top) / 2
    labels.push({
      id: 'lbl-merge',
      x: trunkX - 40,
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
        pulse: st.selfActive && st.assemble === 'active',
        arrow: true,
      })
    }
  }

  // 4. Dynamic multi-round waterfall: R1 -> Round 1 -> Round 2 -> ... -> Final Answer
  if (!hasRN) {
    if (r1 && fin) {
      const dropX = r1.cx
      wires.push({
        id: 'r1-direct-fin',
        d: ortho([
          [dropX, r1.bottom],
          [dropX, (r1.bottom + fin.top) / 2],
          [fin.cx, (r1.bottom + fin.top) / 2],
          [fin.cx, fin.top - 3],
        ]),
        color: 'blue',
        lit: st.finalReady,
        pulse: st.finalReady,
        arrow: true,
      })
      labels.push({
        id: 'lbl-direct-only',
        x: (dropX + fin.cx) / 2 + 44,
        y: (r1.bottom + fin.top) / 2,
        text: '首轮直接作答',
        color: 'blue',
        lit: st.finalReady,
      })
    }
    return { wires, labels }
  }

  const roundBoxes = st.rnRounds
    .map((rc, idx) => ({ rc, box: boxes[`round-${idx}`] }))
    .filter((entry): entry is { rc: FlowRoundCard; box: Box } => Boolean(entry.box))

  if (r1 && roundBoxes.length > 0) {
    const first = roundBoxes[0]
    const startX = r1.left + r1.width * 0.35
    const midY = (r1.bottom + first.box.top) / 2
    const litFirst = first.rc.state !== 'idle'
    wires.push({
      id: 'r1-to-round-0',
      d: ortho([
        [startX, r1.bottom],
        [startX, midY],
        [first.box.cx, midY],
        [first.box.cx, first.box.top - 3],
      ]),
      color: 'blue',
      lit: litFirst,
      pulse: first.rc.state === 'active',
      arrow: true,
    })
    labels.push({
      id: 'lbl-continue',
      x: (startX + first.box.cx) / 2,
      y: midY - 12,
      text: first.rc.isR1Tools ? '派出工具' : `进入 R${first.rc.round}`,
      color: 'blue',
      lit: litFirst,
    })
  }

  // Chain Round i -> Round i+1 (purple dashed direct tool-return wire!)
  for (let i = 0; i < roundBoxes.length - 1; i++) {
    const cur = roundBoxes[i]
    const next = roundBoxes[i + 1]
    const lit = next.rc.state !== 'idle'
    wires.push({
      id: `round-${i}-to-${i + 1}`,
      d: ortho([
        [cur.box.cx, cur.box.bottom],
        [next.box.cx, next.box.top - 3],
      ]),
      color: 'purple',
      dashed: true,
      lit,
      pulse: next.rc.state === 'active',
      arrow: true,
    })
    labels.push({
      id: `lbl-round-ret-${i}`,
      x: cur.box.cx + 56,
      y: (cur.box.bottom + next.box.top) / 2,
      text: `回流 → R${next.rc.round}`,
      color: 'purple',
      lit,
    })
  }

  // Last round -> Bottom Final Answer
  if (roundBoxes.length > 0 && fin) {
    const last = roundBoxes[roundBoxes.length - 1]
    const litFin = st.finalReady
    wires.push({
      id: 'last-round-to-fin',
      d: ortho([
        [last.box.cx, last.box.bottom],
        [last.box.cx, (last.box.bottom + fin.top) / 2],
        [fin.cx, (last.box.bottom + fin.top) / 2],
        [fin.cx, fin.top - 3],
      ]),
      color: 'blue',
      lit: litFin,
      pulse: litFin && st.rounds === 'active',
      arrow: true,
    })
    labels.push({
      id: 'lbl-fin-ready',
      x: last.box.cx + 44,
      y: (last.box.bottom + fin.top) / 2,
      text: '输出回答',
      color: 'blue',
      lit: litFin,
    })
  }

  // Left orange dashed "按需调用" rail from every round that queries internal memory/graph back up to Retrieval & Graph Core
  const internalRounds = roundBoxes.filter((entry) => entry.rc.usesInternalMemory)
  if (internalRounds.length > 0 && ret && grp) {
    const lowest = internalRounds[internalRounds.length - 1]
    const railX = Math.max(18, Math.min(lowest.box.left, ret.left) - 30)
    const anyLit = internalRounds.some((e) => e.rc.state !== 'idle')
    const anyActive = internalRounds.some((e) => e.rc.state === 'active')

    // Spine from lowest internal-query round up to Retrieval
    wires.push({
      id: 'rail-up-ret',
      d: ortho([
        [lowest.box.left, lowest.box.cy],
        [railX, lowest.box.cy],
        [railX, ret.cy],
        [ret.left - 3, ret.cy],
      ]),
      color: 'orange',
      dashed: true,
      lit: anyLit,
      pulse: anyActive,
      arrow: true,
    })
    // Branch into Graph Core
    wires.push({
      id: 'rail-to-grp',
      d: ortho([
        [railX, grp.cy],
        [grp.left - 3, grp.cy],
      ]),
      color: 'orange',
      dashed: true,
      lit: anyLit,
      pulse: anyActive,
      arrow: true,
      dotAt: [railX, grp.cy],
    })
    // Additional round taps joining the same live orange retrieval rail (no static textbook label).
    for (let i = 0; i < internalRounds.length - 1; i++) {
      const entry = internalRounds[i]
      wires.push({
        id: `rail-tap-${i}`,
        d: ortho([
          [entry.box.left, entry.box.cy],
          [railX, entry.box.cy],
        ]),
        color: 'orange',
        dashed: true,
        lit: entry.rc.state !== 'idle',
        dotAt: [railX, entry.box.cy],
      })
    }
  }

  return { wires, labels }
}

const STROKE: Record<WirePath['color'], string> = {
  green: 'var(--ns-green)',
  blue: 'var(--ns-blue)',
  orange: 'var(--ns-orange)',
  purple: 'var(--ns-purple)',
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
            strokeWidth={wire.lit ? 1.75 : 1.35}
            strokeDasharray={wire.dashed ? '4 4' : undefined}
            strokeLinecap="round"
            strokeLinejoin="round"
            markerEnd={wire.arrow ? `url(#ns-arr-${wire.color})` : undefined}
          />
          {wire.dotAt && <circle cx={wire.dotAt[0]} cy={wire.dotAt[1]} r={3} fill={STROKE[wire.color]} />}
          {wire.lit && (wire.pulse || state.playing) && (
            <circle r="2.8" fill={STROKE[wire.color]} className="ns-photon">
              <animateMotion dur="2s" repeatCount="indefinite" path={wire.d} />
            </circle>
          )}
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
            textAnchor={lbl.anchor ?? 'middle'}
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
