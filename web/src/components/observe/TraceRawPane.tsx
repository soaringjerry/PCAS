import { Check, Code2, Copy, Download, Search } from 'lucide-react'
import { formatBytes } from '../../domain/observe'
import { Chip } from '../controls'
import { Button, Empty } from '../ui'
import { countHits } from './traceWorkbenchHelpers'
import { WindowedHighlightedPre } from './WindowedHighlightedPre'
import type { TraceWorkbenchModel } from './useTraceWorkbench'

export function TraceRawPane({
  active, patchUI, copiedKey, copyText, payload, schemaJSONStr, shownInput, shownOutput,
}: TraceWorkbenchModel['raw']) {
  const q = active.query.trim()

  return (
    <div className="obs-wb-pane stack-sm">
      {!payload.data?.hasPayload ? (
        <Empty>该调用未保存原始输入/输出文本。</Empty>
      ) : (
        <>
          <div className="obs-prompt-toolbar">
            <label className="search grow">
              <Search size={15} />
              <input
                type="search"
                placeholder="在原始输入、系统提示词或输出中搜索…"
                aria-label="搜索原始请求体"
                value={active.query}
                onChange={(e) => patchUI({ query: e.target.value })}
              />
            </label>
            <Button
              size="sm"
              variant="quiet"
              icon={<Code2 size={14} />}
              onClick={() => patchUI({ prettyJSON: !active.prettyJSON })}
            >
              {active.prettyJSON ? '原文' : '格式化 JSON'}
            </Button>
          </div>

          <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
            <Chip on={active.rawPane === 'input'} onToggle={() => patchUI({ rawPane: 'input' })}>
              完整输入 modelInput{q ? ` (${countHits(shownInput, q)})` : ''}
            </Chip>
            <Chip on={active.rawPane === 'system'} onToggle={() => patchUI({ rawPane: 'system' })}>
              System Prompt{q ? ` (${countHits(payload.data.instructions, q)})` : ''}
            </Chip>
            <Chip on={active.rawPane === 'output'} onToggle={() => patchUI({ rawPane: 'output' })}>
              模型原始输出{q ? ` (${countHits(shownOutput, q)})` : ''}
            </Chip>
            {schemaJSONStr && (
              <Chip on={active.rawPane === 'schema'} onToggle={() => patchUI({ rawPane: 'schema' })}>
                JSON Schema
              </Chip>
            )}
            <span className="obs-mobile-only">
              <Chip on={false} onToggle={() => patchUI({ tab: 'json' })}>
                完整 JSON
              </Chip>
            </span>
          </div>

          {active.rawPane === 'output' && payload.data.errorDetail && (
            <div className="obs-problem" role="alert">
              <span style={{ overflowWrap: 'anywhere' }}>报错详情：{payload.data.errorDetail}</span>
            </div>
          )}

          {active.rawPane === 'input' && (
            <>
              <div className="spread">
                <span className="obs-meta-text">
                  {formatBytes(new Blob([payload.data.modelInput]).size)} · {payload.data.modelInput.split('\n').length} 行
                </span>
                <Button
                  size="sm"
                  variant="quiet"
                  icon={copiedKey === '完整输入' ? <Check size={13} /> : <Copy size={13} />}
                  onClick={() => void copyText('完整输入', shownInput)}
                >
                  复制输入
                </Button>
              </div>
              <WindowedHighlightedPre
                text={shownInput || '（无文本输入）'}
                query={active.query}
                expanded={Boolean(active.expandedFullCode.rawInput)}
                onExpand={() => patchUI({ expandedFullCode: { ...active.expandedFullCode, rawInput: true } })}
              />
            </>
          )}
          {active.rawPane === 'system' && (
            <>
              <div className="spread">
                <span className="obs-meta-text">
                  模板：{payload.data.promptName || '无'} · {formatBytes(new Blob([payload.data.instructions]).size)}
                </span>
                <Button
                  size="sm"
                  variant="quiet"
                  icon={copiedKey === 'System Prompt' ? <Check size={13} /> : <Copy size={13} />}
                  onClick={() => void copyText('System Prompt', payload.data?.instructions ?? '')}
                >
                  复制 System Prompt
                </Button>
              </div>
              <WindowedHighlightedPre
                text={payload.data.instructions || '（本次调用无 System Prompt）'}
                query={active.query}
                expanded={Boolean(active.expandedFullCode.rawSystem)}
                onExpand={() => patchUI({ expandedFullCode: { ...active.expandedFullCode, rawSystem: true } })}
              />
            </>
          )}
          {active.rawPane === 'output' && (
            <>
              <div className="spread">
                <span className="obs-meta-text">
                  {formatBytes(new Blob([payload.data.rawOutput]).size)} ·{' '}
                  {payload.data.rawOutput ? payload.data.rawOutput.split('\n').length : 0} 行
                </span>
                <Button
                  size="sm"
                  variant="quiet"
                  icon={copiedKey === '模型输出' ? <Check size={13} /> : <Copy size={13} />}
                  onClick={() => void copyText('模型输出', shownOutput)}
                >
                  复制输出
                </Button>
              </div>
              <WindowedHighlightedPre
                text={shownOutput || '（本次调用无文本返回）'}
                query={active.query}
                expanded={Boolean(active.expandedFullCode.rawOutput)}
                onExpand={() => patchUI({ expandedFullCode: { ...active.expandedFullCode, rawOutput: true } })}
              />
            </>
          )}
          {active.rawPane === 'schema' && schemaJSONStr && (
            <WindowedHighlightedPre
              text={schemaJSONStr}
              query={active.query}
              expanded={Boolean(active.expandedFullCode.rawSchema)}
              onExpand={() => patchUI({ expandedFullCode: { ...active.expandedFullCode, rawSchema: true } })}
            />
          )}
        </>
      )}
    </div>
  )
}

export function TraceJsonPane({
  active, patchUI, copiedKey, copyText, fullDebugJSON, downloadJSON,
}: TraceWorkbenchModel['json']) {
  return (
    <div className="obs-wb-pane stack-sm">
      <div className="spread" style={{ flexWrap: 'wrap', gap: 8 }}>
        <span className="obs-meta-text">
          包含调用元信息、Prompt 分层摘要、多轮工具轨迹、原始输入、Schema 与输出
        </span>
        <div className="row" style={{ gap: 8 }}>
          <span className="obs-mobile-only">
            <Button size="sm" variant="quiet" onClick={() => patchUI({ tab: 'raw' })}>
              返回原文
            </Button>
          </span>
          <Button
            size="sm"
            variant="quiet"
            icon={copiedKey === '完整 JSON' ? <Check size={13} /> : <Copy size={13} />}
            onClick={() => void copyText('完整 JSON', fullDebugJSON)}
          >
            复制 JSON
          </Button>
          <Button size="sm" variant="primary" icon={<Download size={13} />} onClick={downloadJSON}>
            下载 .json
          </Button>
        </div>
      </div>
      <WindowedHighlightedPre
        text={fullDebugJSON}
        query={active.query}
        expanded={Boolean(active.expandedFullCode.fullJson)}
        onExpand={() => patchUI({ expandedFullCode: { ...active.expandedFullCode, fullJson: true } })}
      />
    </div>
  )
}
