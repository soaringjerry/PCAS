import { rail, type Point as XY } from './routes'
import type { RetrievalRoute } from './retrieval'

const clamp = (x: number) => Math.max(0, Math.min(x, 1))

export function Axon({
  a,
  b,
  at,
  span,
  t,
  playing,
  bend = 0.18,
  fromId,
  toId,
  via,
  arrowScale = 1,
  track,
  path,
  dim = false,
  opacity = 1,
  muted = false,
  route,
}: {
  a: XY
  b: XY
  at: number
  span: number
  t: number
  playing: boolean
  bend?: number
  fromId?: string
  toId?: string
  via?: string
  arrowScale?: number
  track?: string
  path?: ReturnType<typeof rail>
  dim?: boolean
  opacity?: number
  muted?: boolean
  route: RetrievalRoute | 'assemble' | 'tool' | 'append' | 'terminal' | 'vault' | 'source' | 'relation'
}) {
  if (t < at) return null
  const u = playing ? clamp((t - at) / Math.max(1, span)) : 1
  const dual = route === 'tool' || route === 'append'
  const { line, arrow } = path ?? rail(a, b, bend)
  const active = u < 1 && !muted
  return (
    <g
      className={'sn-axon' + (muted ? ' faded' : dim ? ' quiet' : '')}
      data-route={route}
      data-trunk={path?.trunk}
      data-from={fromId}
      data-to={toId}
      data-via={via}
      data-track={track}
      fill="none"
      opacity={route === 'source' ? opacity : undefined}
      style={route !== 'source' && opacity !== 1 ? { opacity } : undefined}
      stroke="currentColor"
      pointerEvents="none"
    >
      {(route === 'assemble' || route === 'source' || dual) && !path?.trunk && !active && (
        <path d={line} stroke="var(--bg)" strokeWidth={7.5} strokeLinecap="round" />
      )}
      {route === 'append' && (
        <path d={line} className="sn-return-track" strokeWidth={2.25} opacity={0.48} strokeLinecap="round" />
      )}
      <path
        d={line}
        pathLength={active ? 100 : undefined}
        style={active ? { strokeDasharray: '100 101', strokeDashoffset: 100 * (1 - u) } : undefined}
        className="sn-wire"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
      {(route === 'vector' || route === 'hop') && arrow && !active && (
        <path
          className="sn-discovery-arrow"
          d="M-4 -4 L0 0 L-4 4"
          transform={arrow}
          strokeWidth={2}
          strokeLinecap="round"
          strokeLinejoin="round"
        />
      )}
      {(dual || route === 'assemble' || via === 'hop') &&
        arrow &&
        !active &&
        (route === 'assemble' ? (
          <path
            className="sn-admitted-arrow"
            d="M-5 -4.5 L4 0 L-5 4.5 Z"
            fill="currentColor"
            strokeWidth={1}
            strokeLinejoin="round"
            transform={arrow + ' scale(' + arrowScale + ')'}
          />
        ) : (
          <path
            d="M-3 -4 L1 0 L-3 4"
            transform={arrow + ' scale(' + arrowScale + ')'}
            strokeWidth={2.25}
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        ))}
      {active && (
        <>
          <path d={line} strokeWidth={3.5} pathLength={100} strokeDasharray="100" strokeDashoffset={100 * (1 - u)} />
          <path
            d={line}
            strokeWidth={12}
            pathLength={100}
            opacity={0.18}
            strokeDasharray="7 110"
            strokeDashoffset={7 - 107 * u}
            strokeLinecap="round"
          />
          <path
            d={line}
            strokeWidth={9}
            pathLength={100}
            strokeDasharray="2 110"
            strokeDashoffset={2 - 102 * u}
            strokeLinecap="round"
          />
          <path
            d={line}
            stroke="white"
            strokeWidth={3}
            pathLength={100}
            strokeDasharray="1 110"
            strokeDashoffset={1 - 101 * u}
            strokeLinecap="round"
          />
        </>
      )}
    </g>
  )
}
