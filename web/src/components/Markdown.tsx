import { safeHref } from '../domain/links'
import type { ReactNode } from 'react'
import { Check } from 'lucide-react'

// A pure-React Markdown renderer for AI output, notes and docs: headings,
// paragraphs, lists, checkboxes, tables, blockquotes, fenced code blocks,
// links, bold, italic and inline code. No raw HTML is ever injected.

function inline(text: string): ReactNode[] {
  const parts: ReactNode[] = []
  const re = /(\[[^\]]+\]\((?:[^()\s]+|\([^()\s]*\))+\)|https?:\/\/[^\s<>()]+|\*\*[^*]+\*\*|(?<!\*)\*[^*\n]+\*(?!\*)|(?<!\w)_[^_\n]+_(?!\w)|`[^`]+`)/g
  let last = 0
  let m: RegExpExecArray | null
  while ((m = re.exec(text))) {
    if (m.index > last) parts.push(text.slice(last, m.index))
    const token = m[0]
    if (token.startsWith('[')) {
      const lm = token.match(/^\[([^\]]+)\]\((.+)\)$/)
      const href = lm ? safeHref(lm[2]) : null
      if (lm && href) {
        parts.push(
          <a key={m.index} href={href} target="_blank" rel="noopener noreferrer">
            {lm[1]}
          </a>,
        )
      } else {
        parts.push(token)
      }
    } else if (token.startsWith('http://') || token.startsWith('https://')) {
      const clean = token.replace(/[.,;:!?，。；：！？）】\]]+$/, '')
      const trailing = token.slice(clean.length)
      const href = safeHref(clean)
      if (href) {
        parts.push(
          <a key={m.index} href={href} target="_blank" rel="noopener noreferrer">
            {clean}
          </a>,
        )
        if (trailing) parts.push(trailing)
      } else {
        parts.push(token)
      }
    } else if (token.startsWith('**')) {
      parts.push(<strong key={m.index}>{token.slice(2, -2)}</strong>)
    } else if (token.startsWith('*') || token.startsWith('_')) {
      parts.push(<em key={m.index}>{token.slice(1, -1)}</em>)
    } else {
      parts.push(
        <code key={m.index} className="mono">
          {token.slice(1, -1)}
        </code>,
      )
    }
    last = m.index + token.length
  }
  if (last < text.length) parts.push(text.slice(last))
  return parts
}

function splitTableRow(line: string): string[] {
  const trimmed = line.trim().replace(/^\|/, '').replace(/\|$/, '')
  return trimmed.split('|').map((c) => c.trim())
}

function isTableSeparator(line: string): boolean {
  const trimmed = line.trim()
  if (!trimmed.includes('-')) return false
  return /^\|?(\s*:?-{2,}:?\s*\|)+\s*:?-{2,}:?\s*\|?$/.test(trimmed)
}

export function Markdown({ text }: { text: string }) {
  const blocks: ReactNode[] = []
  const lines = text.split('\n')
  let i = 0
  while (i < lines.length) {
    const line = lines[i]

    // Fenced code block
    if (/^\s*```/.test(line)) {
      const start = i
      i += 1
      const codeLines: string[] = []
      while (i < lines.length && !/^\s*```/.test(lines[i])) {
        codeLines.push(lines[i])
        i += 1
      }
      if (i < lines.length) i += 1
      blocks.push(
        <pre key={`code-${start}`} className="md-code">
          <code>{codeLines.join('\n')}</code>
        </pre>,
      )
      continue
    }

    // Horizontal rule
    if (/^\s*([-*_])\1{2,}\s*$/.test(line)) {
      blocks.push(<hr key={`hr-${i}`} className="md-hr" />)
      i += 1
      continue
    }

    // Headings (H1-H4)
    const heading = line.match(/^(#{1,4})\s+(.*)$/)
    if (heading) {
      const level = heading[1].length
      const content = inline(heading[2])
      blocks.push(
        level === 1 ? (
          <h1 key={i}>{content}</h1>
        ) : level === 2 ? (
          <h2 key={i}>{content}</h2>
        ) : level === 3 ? (
          <h3 key={i}>{content}</h3>
        ) : (
          <h4 key={i}>{content}</h4>
        ),
      )
      i += 1
      continue
    }

    // Markdown table (header row + separator row + body rows)
    if (line.includes('|') && i + 1 < lines.length && isTableSeparator(lines[i + 1])) {
      const start = i
      const headers = splitTableRow(line)
      i += 2
      const rows: string[][] = []
      while (i < lines.length && lines[i].includes('|') && lines[i].trim() !== '') {
        rows.push(splitTableRow(lines[i]))
        i += 1
      }
      blocks.push(
        <div key={`tbl-${start}`} className="md-table-wrap">
          <table className="md-table">
            <thead>
              <tr>
                {headers.map((h, ci) => (
                  <th key={ci}>{inline(h)}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {rows.map((r, ri) => (
                <tr key={ri}>
                  {headers.map((_, ci) => (
                    <td key={ci}>{inline(r[ci] ?? '')}</td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>,
      )
      continue
    }

    // Blockquote
    if (/^\s*>\s?/.test(line)) {
      const start = i
      const quoteLines: string[] = []
      while (i < lines.length && /^\s*>\s?/.test(lines[i])) {
        quoteLines.push(lines[i].replace(/^\s*>\s?/, ''))
        i += 1
      }
      blocks.push(
        <blockquote key={`bq-${start}`} className="md-quote">
          {quoteLines.map((ql, qi) => (
            <p key={qi}>{inline(ql)}</p>
          ))}
        </blockquote>,
      )
      continue
    }

    // Lists (ordered, unordered, task checklists) — keep ordered and unordered blocks separate
    if (/^\s*([-*]|\d+\.)\s+/.test(line)) {
      const ordered = /^\s*\d+\./.test(line)
      const listMatch = ordered ? /^\s*\d+\.\s+/ : /^\s*[-*]\s+/
      const items: ReactNode[] = []
      while (i < lines.length && listMatch.test(lines[i])) {
        const raw = lines[i].replace(listMatch, '')
        const task = raw.match(/^\[([ xX])\]\s+(.*)$/)
        const checked = task ? task[1].toLowerCase() === 'x' : false
        items.push(
          task ? (
            <li key={i} className="task-li">
              <span className={`checkbox-box${checked ? ' on' : ''}`} role="img" aria-label={checked ? '已完成' : '未完成'}>
                <Check size={11} strokeWidth={3.5} />
              </span>
              {inline(task[2])}
            </li>
          ) : (
            <li key={i}>{inline(raw)}</li>
          ),
        )
        i += 1
      }
      blocks.push(ordered ? <ol key={`l${i}`}>{items}</ol> : <ul key={`l${i}`}>{items}</ul>)
      continue
    }

    if (line.trim()) blocks.push(<p key={i}>{inline(line)}</p>)
    i += 1
  }
  return <div className="md">{blocks}</div>
}
