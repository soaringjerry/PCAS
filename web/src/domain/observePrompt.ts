import {
  formatDurationMs,
  formatToolErrorText,
  isEmbeddingFunction,
  toolActionLabel,
  toolKindInfo,
  traceRoleLabel,
  type ToolTraceItem,
} from './observe'

export type PromptLayerKey =
  | 'system'
  | 'rules'
  | 'handover'
  | 'structured'
  | 'workspace'
  | 'history'
  | 'vector'
  | 'sources'
  | 'request'
  | 'json'
  | 'embed'
  | 'tools'

export interface PromptSection {
  id: string
  layer: PromptLayerKey
  tierTag: string
  label: string
  shortLabel: string
  note: string
  cached: boolean
  cacheEstimated: boolean
  bytes: number
  chars: number
  estTokens: number
  pct: number
  summaryTags: string[]
  warning?: string
  text: string
}

interface LayerMeta {
  layer: PromptLayerKey
  tierTag: string
  label: string
  shortLabel: string
  note: string
}

const LAYER_META: Record<PromptLayerKey, LayerMeta> = {
  system: {
    layer: 'system',
    tierTag: 'System',
    label: '系统提示词层 (System Prompt)',
    shortLabel: '系统提示词',
    note: '岗位说明书、角色规则与输出格式约束，固定前置几乎 100% 命中缓存',
  },
  rules: {
    layer: 'rules',
    tierTag: 'L1',
    label: 'L1 · 身份与助手长期规则层',
    shortLabel: '身份与规则',
    note: '主人身份、角色便签、只读画像与全局要求',
  },
  handover: {
    layer: 'handover',
    tierTag: 'L2a',
    label: 'L2a · 交接摘要与期限层',
    shortLabel: '交接与期限',
    note: '全局与项目交接说明、合并后的期限安排',
  },
  structured: {
    layer: 'structured',
    tierTag: 'L2b',
    label: 'L2b · 结构化目录层 (知识图谱层级)',
    shortLabel: '结构化目录',
    note: '常驻知识图谱层级目录（AR/PJ/TP/SF:*，含父子归属与跨章图谱指针 →），供模型定位领域、项目与专题',
  },
  workspace: {
    layer: 'workspace',
    tierTag: 'L4',
    label: 'L4 · 工作区事项与文档层',
    shortLabel: '工作区事项',
    note: '城市与时区、项目（P*）、任务（T*）、想法（I*）、文档（D*）与近期事项（R*）',
  },
  history: {
    layer: 'history',
    tierTag: 'L3',
    label: 'L3 · 对话历史上下文层',
    shortLabel: '对话历史',
    note: '本会话按时间追加的历史问答与可见回执',
  },
  vector: {
    layer: 'vector',
    tierTag: 'L4a',
    label: 'L4a · 向量记忆召回层 (pgvector)',
    shortLabel: '向量记忆',
    note: '结合语义相似度与记忆衰减曲线，经 JEV 筛选后本轮送入的关联标签（TP/PE/OR/PL*）与记忆条目（M*）',
  },
  sources: {
    layer: 'sources',
    tierTag: 'L4b',
    label: 'L4b · 原文参考与来源上下文层',
    shortLabel: '原文参考',
    note: '命中记忆对应的原始对话切片、邮件或导入原话（S*）与交接依据',
  },
  request: {
    layer: 'request',
    tierTag: 'L4c',
    label: 'L4c · 现场锚点与本轮问题层',
    shortLabel: '本轮问题',
    note: '实时地点、专注事项、侦探线索、当前打开事项（THIS）、时间与用户原话',
  },
  json: {
    layer: 'json',
    tierTag: 'Input',
    label: '结构化任务输入层',
    shortLabel: '任务输入',
    note: '本次调用组装的任务输入内容',
  },
  embed: {
    layer: 'embed',
    tierTag: 'Embed',
    label: '向量化输入文本',
    shortLabel: '向量化文本',
    note: '送去生成语义向量的查询文本，用于在知识库中按相似度召回记忆',
  },
  tools: {
    layer: 'tools',
    tierTag: 'Tools',
    label: '多轮工具动态追补层',
    shortLabel: '多轮工具',
    note: '主模型在推理中途主动调用的工具返回；普通查库/外联工具为纯程序执行（无独立模型与子 Prompt），若触发 AI 子助手会诊，左侧调用链会出现独立可点击节点',
  },
}

export function promptLayerColor(layer: PromptLayerKey): string {
  switch (layer) {
    case 'system':
      return '#0ea5e9'
    case 'rules':
      return '#10b981'
    case 'handover':
      return '#06b6d4'
    case 'structured':
      return '#22c55e'
    case 'workspace':
      return '#14b8a6'
    case 'history':
      return '#6366f1'
    case 'vector':
      return '#f59e0b'
    case 'sources':
      return '#f97316'
    case 'request':
      return '#ec4899'
    case 'tools':
      return '#8b5cf6'
    case 'embed':
      return '#0ea5e9'
    case 'json':
    default:
      return '#3b82f6'
  }
}

// Exact heading patterns matching internal/contextbuilder/render.go,
// internal/workspace/secretary/{compose,input,memory_input}.go,
// internal/workspace/deputy/brief.go, and internal/workspace/roles/situation.go.
const SECTION_MATCHERS: Array<{ pattern: RegExp; layer: PromptLayerKey }> = [
  { pattern: /^(身份与角色锚点|对助手的要求)/, layer: 'rules' },
  { pattern: /^(项目交接说明|交接说明（|期限和固定安排)/, layer: 'handover' },
  { pattern: /^(分组目录|知识图谱目录)/, layer: 'structured' },
  { pattern: /^(用户所在城市：|项目列表：|未完成任务：|想法：|当前范围里的文档|本对话的事项：|事项：|改写基准文档|当前文档：|导办台之前的讨论：|交接时效：|期限状态：)/, layer: 'workspace' },
  { pattern: /^(本对话历史：|最近对话)/, layer: 'history' },
  { pattern: /^(本轮关联标签与实体|本轮候选细粒度分组|这几组没来得及看：|补充记忆：|召回的记忆|相关记忆（|已召回记忆)/, layer: 'vector' },
  { pattern: /^(相关原话|记忆的来源上下文：|交接说明依据|本轮工具查证到的补充资料)/, layer: 'sources' },
  { pattern: /^(此刻现场锚点|THIS：|现在：|上轮话题承接：|这句话：|本次请求：|本轮附件|用户请求：|用户说：)/, layer: 'request' },
]

function byteLen(s: string): number {
  return new TextEncoder().encode(s).length
}

function summarizeLayerContents(layer: PromptLayerKey, text: string, promptName?: string): string[] {
  const tags: string[] = []
  if (layer === 'system') {
    if (promptName) tags.push(`模板 ${promptName}`)
    const lines = text.split('\n').filter((l) => l.trim()).length
    if (lines > 0) tags.push(`${lines} 行规则`)
    return tags
  }
  const mHits = new Set(text.match(/\[M\d+\b/g) ?? []).size
  const sHits = new Set(text.match(/\[S\d+\b|\[source:/g) ?? []).size
  const inlineTopics = (text.match(/(?:核心专题|关联专题)：[^\n]+/g) ?? []).reduce(
    (sum, line) => sum + (line.match(/\b(?:TP|E)\d+\(/g) ?? []).length,
    0,
  )
  const gHits =
    (text.match(/^\s*(?:[│├└─\s]+)?(?:G|AR|PJ|TP|PE|OR|PL|E)\d+：/gm) ?? []).length +
    inlineTopics +
    (text.match(/\bSF:[a-z]+：/g) ?? []).length
  const pHits = (text.match(/^P\d+：/gm) ?? []).length
  const tHits = (text.match(/^T\d+：/gm) ?? []).length
  const iHits = (text.match(/^I\d+：/gm) ?? []).length
  const dHits = (text.match(/^D\d+：/gm) ?? []).length
  const rHits = (text.match(/^R\d+：/gm) ?? []).length
  const turnHits = (text.match(/^问：/gm) ?? []).length

  if (gHits > 0) tags.push(layer === 'vector' ? `${gHits} 个关联标签` : `${gHits} 个目录分组`)
  if (mHits > 0) tags.push(`${mHits} 条记忆 M*`)
  if (sHits > 0) tags.push(`${sHits} 段原文 S*`)
  if (pHits > 0) tags.push(`${pHits} 个项目`)
  if (tHits > 0) tags.push(`${tHits} 条待办`)
  if (iHits > 0) tags.push(`${iHits} 条想法`)
  if (dHits > 0) tags.push(`${dHits} 份文档`)
  if (turnHits > 0) tags.push(`${turnHits} 轮历史问答`)
  if (rHits > 0) tags.push(`${rHits} 项近期改动`)
  if (layer === 'request') {
    if (text.includes('此刻现场锚点')) tags.push('含现场锚点')
    if (text.includes('本轮附件')) tags.push('含附件内容')
    if (/^THIS：\n\S/m.test(text)) tags.push('含当前事项 THIS')
  }
  if (layer === 'vector' && text.includes('这几组没来得及看')) {
    tags.push('含预算裁剪提示')
  }
  return tags.slice(0, 4)
}

export interface ParsePromptOptions {
  instructions: string
  modelInput: string
  callFunction?: string
  promptName?: string
  cachePrefixBytes?: number
  inputTokens?: number | null
  cachedInputTokens?: number | null
  toolTraces?: ToolTraceItem[]
}

/** Parses real PCAS instructions + modelInput (+ optional multi-turn toolTraces)
 *  into exact Prompt Assembly layers with real byte sizes, pro-rated token shares,
 *  item counts (M*, S*, G*, P*, T*), and exact cache-boundary attribution. */
export function parsePromptSections(opts: ParsePromptOptions): PromptSection[] {
  const {
    instructions,
    modelInput,
    callFunction = '',
    promptName,
    cachePrefixBytes = 0,
    inputTokens = null,
    cachedInputTokens = null,
    toolTraces = [],
  } = opts
  const rawSections: Array<{
    id: string
    layer: PromptLayerKey
    cached: boolean
    cacheEstimated: boolean
    bytes: number
    chars: number
    text: string
    summaryTags: string[]
    warning?: string
  }> = []

  const totalInputTok = inputTokens && inputTokens > 0 ? inputTokens : 0
  const cachedRatio = totalInputTok > 0 && cachedInputTokens && cachedInputTokens > 0
    ? Math.min(1, cachedInputTokens / totalInputTok)
    : 0
  const hasExactCacheCutoff = cachePrefixBytes > 0

  const instTrim = (instructions ?? '').trim()
  const instBytes = instTrim ? byteLen(instTrim) : 0
  if (instTrim) {
    rawSections.push({
      id: 'system',
      layer: 'system',
      cached: cachedRatio > 0 || hasExactCacheCutoff,
      cacheEstimated: !hasExactCacheCutoff && cachedRatio > 0,
      bytes: instBytes,
      chars: instTrim.length,
      text: instTrim,
      summaryTags: summarizeLayerContents('system', instTrim, promptName),
    })
  }

  const inputTrim = (modelInput ?? '').trim()
  if (inputTrim) {
    // Embedding calls carry raw vectorization texts (e.g. "[0] ..."), not workspace prompt layers.
    const isEmbed = isEmbeddingFunction(callFunction) || (!instTrim && /^\[0\]\s/.test(inputTrim))
    if (isEmbed) {
      const nonEmptyLines = inputTrim.split('\n').filter((l) => l.trim()).length
      rawSections.push({
        id: 'embed-0',
        layer: 'embed',
        cached: false,
        cacheEstimated: false,
        bytes: byteLen(inputTrim),
        chars: inputTrim.length,
        text: inputTrim,
        summaryTags: [`${nonEmptyLines} 条检索文本`],
      })
    } else {
      // Check if the entire modelInput is pure JSON (common for background tasks like compare/extract/organize).
      const looksJSON = (inputTrim.startsWith('{') && inputTrim.endsWith('}')) || (inputTrim.startsWith('[') && inputTrim.endsWith(']'))
      let parsedJSON = false
      if (looksJSON) {
        try {
          const pretty = JSON.stringify(JSON.parse(inputTrim), null, 2)
          parsedJSON = true
          const b = byteLen(inputTrim)
          rawSections.push({
            id: 'json-0',
            layer: 'json',
            cached: cachedRatio >= 0.5,
            cacheEstimated: !hasExactCacheCutoff && cachedRatio >= 0.5,
            bytes: b,
            chars: inputTrim.length,
            text: pretty,
            summaryTags: [`JSON · ${pretty.split('\n').length} 行`],
          })
        } catch {
          parsedJSON = false
        }
      }

      if (!parsedJSON) {
        const lines = modelInput.split('\n')
        const buckets: Array<{ layer: PromptLayerKey; lines: string[]; startByte: number }> = []
        let runningBytes = 0
        let current: { layer: PromptLayerKey; lines: string[]; startByte: number } | null = null
        let anyMatchedHeading = false

        for (const line of lines) {
          const trimmed = line.replace(/^[#【[\s]+/, '').trim()
          let matchedLayer: PromptLayerKey | null = null
          if (trimmed.length > 0) {
            for (const m of SECTION_MATCHERS) {
              if (m.pattern.test(trimmed)) {
                matchedLayer = m.layer
                anyMatchedHeading = true
                break
              }
            }
          }
          // A Deputy brief can start with the versioned memory heading.
          // In older task-first briefs it also introduces fallback recall.
          if (trimmed.startsWith('相关记忆（') && runningBytes < cachePrefixBytes) {
            matchedLayer = 'rules'
          }
          if (matchedLayer) {
            if (!current || current.layer !== matchedLayer) {
              current = { layer: matchedLayer, lines: [line], startByte: runningBytes }
              buckets.push(current)
            } else {
              current.lines.push(line)
            }
          } else if (current) {
            current.lines.push(line)
          } else {
            current = { layer: 'workspace', lines: [line], startByte: runningBytes }
            buckets.push(current)
          }
          runningBytes += byteLen(line) + 1
        }

        // Treat unrecognized input as a generic task.
        if (!anyMatchedHeading && buckets.length === 1) {
          buckets[0].layer = 'json'
        }

        const totalModelInputBytes = Math.max(byteLen(modelInput), 1)
        const effectiveCacheCutoff =
          hasExactCacheCutoff
            ? cachePrefixBytes
            : cachedRatio > 0
              ? Math.max(0, Math.round((instBytes + totalModelInputBytes) * cachedRatio) - instBytes)
              : 0

        buckets.forEach((b, idx) => {
          const text = b.lines.join('\n').trim()
          if (!text) return
          const bytes = byteLen(text)
          const isCached = effectiveCacheCutoff > 0 && b.startByte < effectiveCacheCutoff
          const warning =
            b.layer === 'vector' && text.includes('这几组没来得及看')
              ? '部分候选分组因预算上限未装入'
              : undefined
          rawSections.push({
            id: `${b.layer}-${idx}`,
            layer: b.layer,
            cached: isCached,
            cacheEstimated: !hasExactCacheCutoff && isCached,
            bytes,
            chars: text.length,
            text,
            summaryTags: summarizeLayerContents(b.layer, text),
            warning,
          })
        })
      }
    }
  }

  // Optional runtime layer showing multi-turn tool findings injected during the reasoning loop.
  if (toolTraces.length > 0) {
    let localCount = 0
    let externalCount = 0
    let subagentCount = 0
    const lines = toolTraces.map((tr) => {
      const round = Math.max(tr.round || 1, 1)
      const kindMeta = toolKindInfo(tr.tool)
      if (kindMeta.kind === 'subagent') subagentCount++
      else if (kindMeta.kind === 'external') externalCount++
      else localCount++
      const role = traceRoleLabel(tr.role) || '团队'
      const action = toolActionLabel(tr.tool)
      const q = tr.query ? ` 「${tr.query}」` : ''
      const res = tr.error ? formatToolErrorText(tr) : tr.summary || (tr.count ? `命中 ${tr.count} 条` : '已完成')
      const ms = tr.durationMs ? ` (${formatDurationMs(tr.durationMs)})` : ''
      const head = `第 ${round} 轮 · [${kindMeta.shortBadge} · ${role}] ${action}${q} → ${res}${ms}`
      const reason = tr.reason?.trim()
      if (reason) return `${head}\n   原因备注：${reason}`
      if (tr.summary === '跳过重复查询') return head
      return `${head}\n   原因备注：（未填写）`
    })
    const toolText = lines.join('\n')
    const maxRound = toolTraces.reduce((m, t) => Math.max(m, t.round || 1), 1)
    const errCount = toolTraces.filter((t) => Boolean(t.error)).length
    const summaryTags: string[] = [`${maxRound} 轮查证`]
    const kindParts: string[] = []
    if (localCount > 0) kindParts.push(externalCount === 0 && subagentCount === 0 ? `${localCount} 次本地查库（无独立模型）` : `${localCount} 次本地查库`)
    if (externalCount > 0) kindParts.push(localCount === 0 && subagentCount === 0 ? `${externalCount} 次外部工具（无独立模型）` : `${externalCount} 次外部工具`)
    if (subagentCount > 0) kindParts.push(localCount === 0 && externalCount === 0 ? `${subagentCount} 次 AI 子助手（独立模型）` : `${subagentCount} 次 AI 子助手`)
    if (kindParts.length > 0) summaryTags.push(kindParts.join(' + '))
    rawSections.push({
      id: 'tools-runtime',
      layer: 'tools',
      cached: false,
      cacheEstimated: false,
      bytes: byteLen(toolText),
      chars: toolText.length,
      text: toolText,
      summaryTags,
      warning: errCount > 0 ? `${errCount} 步工具调用报错` : undefined,
    })
  }

  const totalBytes = rawSections.reduce((sum, s) => sum + s.bytes, 0)
  const promptBytes = rawSections
    .filter((s) => s.layer !== 'tools')
    .reduce((sum, s) => sum + s.bytes, 0)

  // Older Secretary traces placed the workspace before conversation history.
  // Keep that layout visible even when a self-check caches the entire input.
  const historyIndex = rawSections.findIndex((section) => section.layer === 'history')
  return rawSections.map((s, index) => {
    const meta = s.layer === 'workspace' && index < historyIndex
      ? { ...LAYER_META.workspace, tierTag: 'L2c', label: 'L2c · 工作区事项与文档层' }
      : LAYER_META[s.layer]
    const pct = totalBytes > 0 ? Math.max(1, Math.round((s.bytes * 100) / totalBytes)) : 0
    const estTokens =
      s.layer === 'tools'
        ? Math.max(1, Math.round(s.bytes / 3.2))
        : totalInputTok > 0 && promptBytes > 0
          ? Math.max(1, Math.round((s.bytes / promptBytes) * totalInputTok))
          : Math.max(1, Math.round(s.bytes / 3.2))
    return {
      id: s.id,
      layer: s.layer,
      tierTag: meta.tierTag,
      label: meta.label,
      shortLabel: meta.shortLabel,
      note: meta.note,
      cached: s.cached,
      cacheEstimated: s.cacheEstimated,
      bytes: s.bytes,
      chars: s.chars,
      estTokens,
      pct,
      summaryTags: s.summaryTags,
      warning: s.warning,
      text: s.text,
    }
  })
}
