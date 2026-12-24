import { useEffect, useRef } from 'react'
import { ChevronDown, Copy } from 'lucide-react'
import { formatCost, formatDurationMs } from '../../domain/observe'
import { roundHits, roundTokens, toolDescription, type AssemblyRound } from './assemblyRounds'
import { WindowedHighlightedPre } from './WindowedHighlightedPre'
import type { TraceWorkbenchModel } from './useTraceWorkbench'
import '../../styles/observe-rounds.css'

type Props = Pick<TraceWorkbenchModel['prompt'], 'assemblyRounds' | 'promptSections' | 'copyText' | 'copiedKey'> & {
  query: string
  focusRound?: number | null
  jumpToLayer: (id: string) => void
}

const layers = [
  ['系统说明', /^System$/], ['静态底本', /^L[12]/], ['对话历史', /^L3/], ['本轮动态', /^(L4|Input|Embed)/],
] as const

function RoundStats({ turn }: { turn: AssemblyRound }) {
  const { input, read, write, uncached, hit } = roundTokens(turn)
  if (turn.inputTokens == null) return <span className="obs-meta-text">未记录逐轮用量</span>
  const width = (n: number) => (100 * n / Math.max(1, input)) + '%'
  return (
    <span className="obs-round-stats">
      <span className="cx-wf-bar" role="img" aria-label={`命中 ${read} · 写入 ${write} · 重算 ${uncached}`}>
        <span className="cx-wf-read" style={{ width: width(read) }} />
        <span className="cx-wf-write" style={{ width: width(write) }} />
        <span className="cx-wf-uncached" style={{ width: width(uncached) }} />
      </span>
      <span className="obs-round-metrics">
        <span>输入 {input}</span><span>命中率 {hit}</span><span>输出 {turn.outputTokens ?? '—'}</span>
        <span>费用 {formatCost(turn.costUsd)}</span><span>耗时 {formatDurationMs(turn.durationMs)}</span>
      </span>
    </span>
  )
}

export function TraceRoundsTimeline({ assemblyRounds, promptSections, query, focusRound, jumpToLayer, copyText, copiedKey }: Props) {
  const timeline = useRef<HTMLElement>(null)
  useEffect(() => {
    if (!focusRound) return
    const target = timeline.current?.querySelector<HTMLDetailsElement>(`[data-round="${focusRound}"]`)
    if (!target) return
    target.open = true
    target.querySelector('summary')?.focus({ preventScroll: true })
    const align = () => {
      target.scrollIntoView({ block: 'start' })
    }
    align()
    // The lazy cache report above us may settle after the jump.
    const report = timeline.current?.closest('.obs-wb-pane')?.querySelector('.cx-section')
    if (!report) return
    const observer = new ResizeObserver(align)
    observer.observe(report)
    const controller = new AbortController()
    const stopAligning = () => {
      observer.disconnect()
      controller.abort()
      window.clearTimeout(timer)
    }
    const timer = window.setTimeout(stopAligning, 800)
    for (const event of ['wheel', 'pointerdown', 'touchstart']) {
      window.addEventListener(event, stopAligning, { capture: true, passive: true, signal: controller.signal })
    }
    return stopAligning
  }, [focusRound, assemblyRounds])

  const textBlock = (label: string, text: string, truncated?: boolean, bytes?: number) => (
    <div className="obs-round-message">
      <div className="obs-round-line">
        <strong>{label}</strong>
        <span>{bytes ?? new Blob([text]).size} B</span>
        {truncated && <span className="obs-round-warn">已截断</span>}
        <button type="button" className="obs-text-link" aria-label={`复制${label}`} onClick={() => void copyText(label, text)}>
          <Copy size={13} /> {copiedKey === label ? '已复制' : '复制'}
        </button>
      </div>
      <WindowedHighlightedPre text={text} query={query} expanded />
    </div>
  )

  return (
    <section className="obs-rounds" aria-label="多轮过程与每轮组装" ref={timeline}>
      <h3>多轮过程与每轮组装</h3>
      {assemblyRounds.map((turn) => {
        const { round, previous } = turn
        const hits = query && roundHits(turn, query)
        const focused = focusRound === round
        const retry = turn.synthesisRetry || turn.toolsDisabledWhy === 'synthesis_retry'
        const { read, write, uncached } = roundTokens(turn)
        return (
          <details key={`${round}-${query}`} data-round={round} id={`obs-round-${round}`} className="obs-round-card"
            open={focused || Boolean(hits) || (!query && !focusRound && round === 1)}>
            <summary>
              <span className="obs-round-line">
                <strong>第 {round} 轮</strong>
                {turn.toolsOffered === true && <span className="obs-round-chip">已下发工具</span>}
                {turn.toolsOffered === false && <span className="obs-round-chip">已停发工具收口</span>}
                {retry && <span className="obs-round-warn">输出截断重试</span>}
                {turn.movingBreakpoint && <span className="obs-round-bp">移动缓存断点 ✓</span>}
                {turn.toolCalls.length > 0 && <span>{turn.toolCalls.length} 次调用</span>}
                {!!hits && <span className="obs-search-hits">{hits} 处</span>}
                <ChevronDown size={16} />
              </span>
              <RoundStats turn={turn} />
            </summary>
            <div className="obs-round-body">
              <h4>这一轮怎么组装的</h4>
              {round === 1 ? (
                <div className="obs-round-line">
                  {layers.map(([label, pattern]) => {
                    const section = promptSections.find((s) => pattern.test(s.tierTag))
                    return <button className="obs-round-chip" type="button" key={label} disabled={!section}
                      onClick={() => section && jumpToLayer(section.id)}>{label}{section && ' ↓'}</button>
                  })}
                </div>
              ) : (
                <>
                  <div className="obs-round-line">
                    <span>继承第 {round === 2 ? '1' : `1–${round - 1}`} 轮前缀</span>
                    {turn.appendedBytes != null && <span>累计追加 +{turn.appendedBytes} B</span>}
                  </div>
                  {previous ? (
                    <details className="obs-round-append" open={focused || Boolean(hits)}>
                      <summary>本轮末尾追加（来自第 {round - 1} 轮）</summary>
                      {(previous.assistantText || previous.assistantTruncated) &&
                        textBlock(`第 ${round - 1} 轮 assistant`, previous.assistantText ?? '', previous.assistantTruncated)}
                      {previous.toolCalls?.map((call, i) => (
                        <div key={i}>
                          <div className="obs-round-line">{call.tool}</div>
                          {call.arguments != null && textBlock(`R${round - 1} · #${i + 1} arguments`, call.arguments, call.argumentsTruncated)}
                          {call.output != null && textBlock(`R${round - 1} · #${i + 1} role: tool`, call.output, call.truncated, call.outputBytes)}
                        </div>
                      ))}
                      {!previous.toolCalls?.length && !previous.assistantText && <span>没有记录追加消息</span>}
                    </details>
                  ) : <span className="obs-meta-text">未保存上一轮的追加原文</span>}
                </>
              )}
              <h4>这一轮模型跑了什么</h4>
              {turn.inputTokens != null && <div className="obs-round-line obs-round-breakdown">
                <span>命中 {read}</span><span>写入 {write}</span><span>重算 {uncached}</span>
              </div>}
              {turn.legacy && <span className="obs-meta-text">历史记录仅保留用量或工具摘要</span>}
              {(turn.assistantText || turn.assistantTruncated) &&
                textBlock(`第 ${round} 轮${turn.final ? '收口输出预览' : '模型前言'}`, turn.assistantText ?? '', turn.assistantTruncated)}
              {turn.toolCalls.map((call, i) => (
                <div className="obs-round-call" key={i} data-error={Boolean(call.error)}>
                  <WindowedHighlightedPre text={toolDescription(call)} query={query} expanded />
                  <span>{call.count != null && `命中 ${call.count} 条 · `}{formatDurationMs(call.durationMs)}</span>
                </div>
              ))}
            </div>
          </details>
        )
      })}
      <h3>第 1 轮 · Prompt 组装分层</h3>
    </section>
  )
}
