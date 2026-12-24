import { forwardRef, useMemo, useState } from 'react'
import { Copy } from 'lucide-react'
import { useToast } from '../../../store/toast'
import { Button } from '../../ui'
import type { CacheDivergence } from './types'

const CONTEXT = 3

type DiffLine = { kind: 'ctx' | 'del' | 'add'; text: string; no: number; mark?: [number, number] }

/** Exact changed character span between two lines: [start, end) in `b`, and the same in `a`. */
function changedSpan(a: string, b: string): { a: [number, number]; b: [number, number] } {
  const left = Array.from(a)
  const right = Array.from(b)
  let p = 0
  while (p < left.length && p < right.length && left[p] === right[p]) p++
  let s = 0
  while (s < left.length - p && s < right.length - p && left.at(-1 - s) === right.at(-1 - s)) s++
  const start = left.slice(0, p).join('').length
  const suffix = left.slice(left.length - s).join('').length
  return { a: [start, a.length - suffix], b: [start, b.length - suffix] }
}

function buildDiff(d: CacheDivergence): { before: DiffLine[]; changed: DiffLine[]; after: DiffLine[] } {
  const { prev, curr } = d.window
  const same = (i: number, j: number) => prev[i].text === curr[j].text && !prev[i].mark && !curr[j].mark
  let p = 0
  while (p < prev.length && p < curr.length && same(p, p)) p++
  let s = 0
  while (s < prev.length - p && s < curr.length - p && same(prev.length - 1 - s, curr.length - 1 - s)) s++
  const first = Math.max(1, d.line - p)
  const before = curr.slice(0, p).map((l, i) => ({ kind: 'ctx' as const, text: l.text, no: l.no ?? first + i }))
  const del = prev.slice(p, prev.length - s)
  const add = curr.slice(p, curr.length - s)
  const changed: DiffLine[] = []
  const spans = del.map((line, i) => (add[i] ? changedSpan(line.text, add[i].text) : null))
  del.forEach((l, i) =>
    changed.push({
      kind: 'del',
      text: l.text,
      no: l.no ?? first + p + i,
      mark: l.mark ?? spans[i]?.a ?? [0, l.text.length],
    }),
  )
  add.forEach((l, i) =>
    changed.push({
      kind: 'add',
      text: l.text,
      no: l.no ?? first + p + i,
      mark: l.mark ?? spans[i]?.b ?? [0, l.text.length],
    }),
  )
  const after = curr.slice(curr.length - s).map((l, i) => ({
    kind: 'ctx' as const,
    text: l.text,
    no: l.no ?? first + p + add.length + i,
  }))
  return { before, changed, after }
}

function Line({ line }: { line: DiffLine }) {
  const sign = line.kind === 'del' ? '−' : line.kind === 'add' ? '+' : ' '
  const body =
    line.mark && line.mark[1] >= line.mark[0] ? (
      <>
        {line.text.slice(0, line.mark[0])}
        <mark>{line.text.slice(line.mark[0], line.mark[1]) || '␀'}</mark>
        {line.text.slice(line.mark[1])}
      </>
    ) : (
      line.text || ' '
    )
  return (
    <div className={`cx-diff-line cx-diff-${line.kind}`}>
      <span className="cx-diff-no" aria-hidden="true">{line.no ?? ''}</span>
      <span className="cx-diff-sign" aria-hidden="true">{sign}</span>
      <span className="cx-diff-text">{body}</span>
    </div>
  )
}

function unifiedDiffText(d: CacheDivergence, fracture: number | null): string {
  const { before, changed, after } = buildDiff(d)
  const sign = (l: DiffLine) => (l.kind === 'del' ? '-' : l.kind === 'add' ? '+' : ' ')
  return [
    '--- 基线',
    '+++ 本次',
    `@@ ${d.segmentLabel || d.target} 第 ${d.line} 行 第 ${d.column} 列 (byte ${fracture ?? d.byteOffset}) @@`,
    ...[...before, ...changed, ...after].map((l) => `${sign(l)}${l.text}`),
  ].join('\n')
}

/** 100% theme-native (light & dark adaptive) wrapped unified diff at the exact byte divergence. */
export const DivergenceDiff = forwardRef<HTMLElement, { divergence: CacheDivergence; fracture: number | null }>(function DivergenceDiff(
  { divergence: d, fracture },
  ref,
) {
  const toast = useToast()
  const [expanded, setExpanded] = useState(false)
  const diff = useMemo(() => buildDiff(d), [d])
  const hiddenBefore = expanded ? 0 : Math.max(0, diff.before.length - CONTEXT)
  const hiddenAfter = expanded ? 0 : Math.max(0, diff.after.length - CONTEXT)
  const shownBefore = diff.before.slice(hiddenBefore)
  const shownAfter = diff.after.slice(0, diff.after.length - hiddenAfter)

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(unifiedDiffText(d, fracture))
      toast.show('已复制 unified diff')
    } catch {
      toast.show('复制失败，请手动选中复制')
    }
  }

  return (
    <section className="cx-diff" aria-label="首个分叉位置差异" ref={ref} tabIndex={-1}>
      <div className="cx-diff-head">
        <dl className="cx-diff-pos">
          <div><dt>分歧字节</dt><dd className="obs-mono">{(fracture ?? d.byteOffset).toLocaleString('en-US')}</dd></div>
          {fracture !== d.byteOffset && <div><dt>字符起始字节</dt><dd className="obs-mono">{d.byteOffset.toLocaleString('en-US')}</dd></div>}
          <div><dt>字符偏移</dt><dd className="obs-mono">{d.charOffset.toLocaleString('en-US')}</dd></div>
          <div><dt>分段</dt><dd>{d.segmentLabel || d.target || '—'}</dd></div>
          <div><dt>段内行</dt><dd className="obs-mono">{d.sectionLine}</dd></div>
          <div><dt>行列</dt><dd className="obs-mono">{d.line}:{d.column}</dd></div>
        </dl>
        <div className="cx-diff-actions">
          {(diff.before.length > CONTEXT || diff.after.length > CONTEXT) && (
            <button
              type="button"
              className="link-btn cx-diff-more"
              aria-expanded={expanded}
              onClick={() => setExpanded((v) => !v)}
            >
              {expanded ? '收起上下文' : '展开上下文'}
            </button>
          )}
          <Button
            disabled={!d.window.prev.length && !d.window.curr.length}
            size="sm"
            variant="quiet"
            icon={<Copy size={12.5} />}
            onClick={() => void copy()}
          >
            复制 Diff
          </Button>
        </div>
      </div>
      <div className="cx-diff-body obs-mono" role="group" aria-label="基线与本次的差异">
        {!d.window.prev.length && !d.window.curr.length && <div className="cx-diff-gap">没有可显示的差异文本</div>}
        {hiddenBefore > 0 && <div className="cx-diff-gap">… 前面省略 {hiddenBefore} 行一致内容</div>}
        {shownBefore.map((l, i) => <Line key={`b${i}`} line={l} />)}
        {diff.changed.map((l, i) => <Line key={`c${i}`} line={l} />)}
        {shownAfter.map((l, i) => <Line key={`a${i}`} line={l} />)}
        {hiddenAfter > 0 && <div className="cx-diff-gap">… 后面省略 {hiddenAfter} 行一致内容</div>}
      </div>
    </section>
  )
})
