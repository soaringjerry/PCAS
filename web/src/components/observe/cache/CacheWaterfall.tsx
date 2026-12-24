import { formatTokens } from '../../../domain/observe'
import type { CacheRound } from './types'
import { cents, rate, readRatio, roundTokens } from './spectrum'

export function CacheWaterfall({ rounds }: { rounds: CacheRound[] }) {
  if (rounds.length === 0) return null
  const max = Math.max(1, ...rounds.map(roundTokens))
  const w = (v: number) => `${v / max * 100}%`
  return (
    <section className="cx-waterfall" aria-label="逐轮缓存瀑布">
      <header>
        <h4 className="cx-sub">逐轮缓存瀑布</h4>
        <ul className="cx-wf-legend">
          <li className="cx-wf-read"><i />命中缓存</li>
          <li className="cx-wf-write"><i />写入缓存</li>
          <li className="cx-wf-uncached"><i />未命中重算</li>
        </ul>
      </header>
      <table className="cx-wf-table">
        <thead>
          <tr>
            {['轮次', '输入 Token', '命中', '写入', '重算', '命中率', '费用'].map((name) =>
              <th scope="col" key={name}>{name}</th>)}
          </tr>
        </thead>
        <tbody>
          {rounds.map((r) => (
            <tr key={r.round}>
              <th scope="row" title={r.label}>{r.label === '合计' ? r.label : `R${r.round}`}{r.movingBreakpoint && <span className="cx-round-bp" title="移动缓存断点"> BP+</span>}</th>
              <td className="cx-wf-barcell">
                <span className="cx-wf-bar" role="img" aria-label={`第 ${r.round} 轮：缓存读取 ${r.cachedReadTokens}，缓存写入 ${r.cacheWriteTokens}，未缓存 ${r.uncachedTokens}`}>
                  <span className="cx-wf-read" style={{ width: w(r.cachedReadTokens) }} />
                  <span className="cx-wf-write" style={{ width: w(r.cacheWriteTokens) }} />
                  <span className="cx-wf-uncached" style={{ width: w(r.uncachedTokens) }} />
                </span>
              </td>
              <td data-label="命中">{formatTokens(r.cachedReadTokens)}</td>
              <td data-label="写入">{formatTokens(r.cacheWriteTokens)}</td>
              <td data-label="重算">{formatTokens(r.uncachedTokens)}</td>
              <td data-label="命中率">{rate(readRatio(r))}</td>
              <td data-label="费用">{cents(r.costUsd)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </section>
  )
}
