import type { PromptSection } from '../../../domain/observePrompt'
import { formatBytesCompact } from './northStarData'
import type { ObserveReplayBundle } from './types'

export type PrefixDrawerKind = 'bp1' | 'bp2' | 'bp3'

const PREFIX_META: Record<
  PrefixDrawerKind,
  { title: string; subtitle: string; layers: Set<PromptSection['layer']> }
> = {
  bp1: {
    title: '系统提示词与工具协议',
    subtitle: 'BP1 固定前置层，几乎每轮全量命中前缀缓存。',
    layers: new Set(['system', 'tools']),
  },
  bp2: {
    title: '目录、规则与交接摘要',
    subtitle: 'BP2 静态底本层（L1 身份规则 · L2a 交接期限 · L2b 结构化目录），以静态文本块方式整体送入。',
    layers: new Set(['rules', 'handover', 'structured']),
  },
  bp3: {
    title: '本会话历史上下文',
    subtitle: 'BP3 对话历史层（L3），按时间顺序追加历史问答与工具回执。',
    layers: new Set(['history']),
  },
}

function previewText(text: string, maxChars = 1600): { body: string; truncated: boolean } {
  const trimmed = text.trim()
  if (trimmed.length <= maxChars) return { body: trimmed, truncated: false }
  return { body: trimmed.slice(0, maxChars) + '\n…', truncated: true }
}

export function ReplayPrefixDrawer({
  kind,
  bundle,
  offline,
  promptSections,
  onOpenCacheXRay,
  onOpenRoundInAssembly,
}: {
  kind: PrefixDrawerKind
  bundle: ObserveReplayBundle
  offline: boolean
  promptSections?: PromptSection[]
  onOpenCacheXRay?: () => void
  onOpenRoundInAssembly?: (round: number) => void
}) {
  const meta = PREFIX_META[kind]
  const segments = (bundle.assembly?.segments ?? []).filter((s) => s.bp === kind)
  const totalBytes = segments.reduce((sum, s) => sum + s.bytes, 0)
  const sections = !offline && promptSections
    ? promptSections.filter((s) => meta.layers.has(s.layer))
    : []
  const displayBytes =
    totalBytes > 0 ? totalBytes : sections.reduce((sum, s) => sum + s.bytes, 0)

  const r1 = bundle.rounds?.[0]
  const cacheHitPct =
    r1 && r1.inputTokens > 0
      ? Math.round((r1.cachedInputTokens / r1.inputTokens) * 100)
      : null

  return (
    <div className="rp-prefix-drawer">
      <p>{meta.subtitle}</p>
      <dl className="rp-facts">
        <div>
          <dt>层级体积</dt>
          <dd>{displayBytes > 0 ? formatBytesCompact(displayBytes) : '未记录'}</dd>
        </div>
        {cacheHitPct !== null && (
          <div>
            <dt>本调用缓存</dt>
            <dd>{cacheHitPct}% 命中</dd>
          </div>
        )}
        {segments.map((seg) => (
          <div key={seg.id}>
            <dt>{seg.label || seg.bp.toUpperCase()}</dt>
            <dd>{formatBytesCompact(seg.bytes)}</dd>
          </div>
        ))}
      </dl>

      {sections.length > 0 ? (
        <div className="rp-prefix-sections">
          {sections.map((sec, idx) => {
            const { body, truncated } = previewText(sec.text)
            return (
              <details key={sec.id} className="rp-prefix-sec" open={idx === 0}>
                <summary>
                  <span>
                    <b>{sec.tierTag}</b> {sec.shortLabel}
                  </span>
                  <small>
                    {formatBytesCompact(sec.bytes)}
                    {sec.cached ? ' · 缓存' : ''}
                  </small>
                </summary>
                {body ? (
                  <pre className="rp-prefix-pre">{body}</pre>
                ) : (
                  <p className="rp-provenance">该分段为空。</p>
                )}
                {truncated && (
                  <span className="rp-provenance">已节选前 1600 字，点击下方可在「提示词组装」查看全文。</span>
                )}
              </details>
            )
          })}
        </div>
      ) : (
        <p className="rp-provenance">
          {offline
            ? '离线回放仅保留分段体积，不包含常驻提示词原文。'
            : '当前调用未附带该分段的在线文本内容。'}
        </p>
      )}

      {!offline && onOpenRoundInAssembly && (
        <button type="button" className="rp-item rp-round" onClick={() => onOpenRoundInAssembly(1)}>
          <span>在「提示词组装」中查看完整分段</span>
          <em>跳转</em>
        </button>
      )}
      {!offline && onOpenCacheXRay && (
        <button type="button" className="rp-item rp-round" onClick={onOpenCacheXRay}>
          <span>查看前缀缓存 X-Ray 对照</span>
          <em>打开</em>
        </button>
      )}
    </div>
  )
}
