import { formatTokens } from '../../../domain/observe'
import { formatUsd, type CacheRound } from './types'

/** Per-round stacked bars: Cached Read / Cache Write / Uncached, with cost; cards below 600px. */
export function CacheWaterfall({ rounds }: { rounds: CacheRound[] }) {
  if (rounds.length === 0) return null
  const max = Math.max(1, ...rounds.map((r) => r.cachedReadTokens + r.cacheWriteTokens + r.uncachedTokens))
  const w = (v: number) => `${(v / max) * 100}%`
  return (
    <section className="cx-waterfall" aria-label="逐轮缓存瀑布">
      <h4 className="cx-sub">逐轮缓存瀑布</h4>
      <ul className="cx-wf-legend" aria-hidden="true">
        <li className="cx-wf-read"><i />Cached Read</li>
        <li className="cx-wf-write"><i />Cache Write</li>
        <li className="cx-wf-uncached"><i />Uncached</li>
      </ul>
      <table className="cx-wf-table">
        <thead>
          <tr>
            <th scope="col">轮次</th>
            <th scope="col">构成</th>
            <th scope="col">缓存读取</th>
            <th scope="col">缓存写入</th>
            <th scope="col">未缓存</th>
            <th scope="col">费用</th>
          </tr>
        </thead>
        <tbody>
          {rounds.map((r) => (
            <tr key={r.round}>
              <th scope="row" data-label="轮次">{r.label || `第 ${r.round} 轮`}</th>
              <td data-label="构成" className="cx-wf-barcell">
                <span className="cx-wf-bar" role="img" aria-label={`第 ${r.round} 轮：缓存读取 ${r.cachedReadTokens}，缓存写入 ${r.cacheWriteTokens}，未缓存 ${r.uncachedTokens}`}>
                  <span className="cx-wf-read" style={{ width: w(r.cachedReadTokens) }} />
                  <span className="cx-wf-write" style={{ width: w(r.cacheWriteTokens) }} />
                  <span className="cx-wf-uncached" style={{ width: w(r.uncachedTokens) }} />
                </span>
              </td>
              <td data-label="缓存读取" className="cx-num">{formatTokens(r.cachedReadTokens)}</td>
              <td data-label="缓存写入" className="cx-num">{formatTokens(r.cacheWriteTokens)}</td>
              <td data-label="未缓存" className="cx-num">{formatTokens(r.uncachedTokens)}</td>
              <td data-label="费用" className="cx-num">{formatUsd(r.costUsd)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </section>
  )
}
