import { useMemo, type ReactNode } from 'react'
import { Button } from '../ui'
import { countHits } from './traceWorkbenchHelpers'

const LINE_WINDOW = 200

export function WindowedHighlightedPre({
  text,
  query,
  expanded,
  onExpand,
}: {
  text: string
  query: string
  expanded: boolean
  onExpand?: () => void
}) {
  const lines = useMemo(() => text.split('\n'), [text])
  const truncatedByWindow = !expanded && onExpand && lines.length > LINE_WINDOW
  const shownText = useMemo(
    () => (truncatedByWindow ? lines.slice(0, LINE_WINDOW).join('\n') : text),
    [lines, text, truncatedByWindow],
  )
  const q = query.trim()

  const content = useMemo<ReactNode>(() => {
    if (!q) return shownText
    const low = shownText.toLowerCase()
    const needle = q.toLowerCase()
    const parts: ReactNode[] = []
    let cursor = 0
    let idx: number
    let key = 0
    while ((idx = low.indexOf(needle, cursor)) !== -1 && key < 400) {
      if (idx > cursor) parts.push(shownText.slice(cursor, idx))
      parts.push(
        <mark key={key++} className="obs-code-mark">
          {shownText.slice(idx, idx + needle.length)}
        </mark>,
      )
      cursor = idx + needle.length
    }
    if (cursor < shownText.length) parts.push(shownText.slice(cursor))
    return parts
  }, [q, shownText])

  const hiddenHits = useMemo(() => {
    if (!truncatedByWindow || !q) return 0
    return countHits(lines.slice(LINE_WINDOW).join('\n'), q)
  }, [lines, q, truncatedByWindow])

  return (
    <div className="obs-code-wrap">
      <pre className="obs-code-pre">{content}</pre>
      {truncatedByWindow && (
        <div className="obs-code-window-bar">
          <span className="obs-meta-text">
            当前显示前 {LINE_WINDOW} 行（共 {lines.length.toLocaleString('zh-CN')} 行）
            {hiddenHits > 0 ? ` · 折叠区还有 ${hiddenHits} 处搜索命中` : ''}
          </span>
          <Button size="sm" variant="quiet" onClick={onExpand}>
            显示全部 {lines.length.toLocaleString('zh-CN')} 行
          </Button>
        </div>
      )}
    </div>
  )
}
