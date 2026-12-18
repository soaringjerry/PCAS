import { useEffect, useRef, useState } from 'react'
import { Link } from 'react-router'
import { ArrowUpRight } from 'lucide-react'
import { memoryKindLabel } from '../../domain/labels'
import {
  type MemoryPolicy,
  type MemoryPolicySnapshot,
} from '../../domain/memoryPolicy'
import type { Agent, MemoryKind } from '../../domain/types'
import { useStore } from '../../store/context'
import { useMemoryCount } from '../../store/memories'
import { Chip } from '../controls'
import { PrivacyDrawerOverview } from './PrivacyDrawerOverview'
import { Empty, Fold, SaveMark, Sheet, Switch, Tag, type SaveState } from '../ui'

function useSaving(): [SaveState, (work: () => Promise<boolean>) => Promise<void>] {
  const [state, setState] = useState<SaveState>('idle')
  const timer = useRef<number>(undefined)
  useEffect(() => () => window.clearTimeout(timer.current), [])
  return [
    state,
    async (work) => {
      window.clearTimeout(timer.current)
      setState('saving')
      const ok = await work()
      setState(ok ? 'saved' : 'failed')
      if (ok) timer.current = window.setTimeout(() => setState('idle'), 2500)
    },
  ]
}

function truncateMiddle(text: string, maxLen = 34): string {
  if (text.length <= maxLen) return text
  const keep = Math.floor((maxLen - 1) / 2)
  return `${text.slice(0, keep)}…${text.slice(text.length - keep)}`
}

function AgentAccessRow({ agent, totalMemories }: { agent: Agent; totalMemories: number }) {
  const { dispatch } = useStore()
  const [mark, run] = useSaving()
  const seen = useMemoryCount(agent)
  const update = (patch: Partial<Agent>) => run(() => dispatch({ type: 'updateAgent', id: agent.id, patch }))
  const coveragePct = totalMemories > 0 ? Math.min(100, Math.round((seen / totalMemories) * 100)) : 0

  return (
    <div className="item">
      <div className="grow stack-sm" style={{ gap: 8 }}>
        <div className="spread">
          <div className="row" style={{ gap: 8 }}>
            <span className="item-title" title={agent.name}>{truncateMiddle(agent.name, 42)}</span>
            <Tag tone={agent.enabled ? 'success' : 'neutral'}>{agent.enabled ? '已启用' : '已停用'}</Tag>
            <SaveMark state={mark} />
          </div>
          <span className="obs-meta-text">按当前范围最多可用 {seen} 条记忆</span>
        </div>
        {totalMemories > 0 && (
          <div className="obs-agent-cov" aria-label={`${agent.name} 记忆覆盖率 ${coveragePct}%`}>
            <div className="obs-prop-track" aria-hidden="true">
              <div
                className="obs-prop-fill"
                style={{ width: `${coveragePct}%`, background: agent.enabled ? 'var(--chart-1)' : 'var(--label-3)' }}
              />
            </div>
            <span className="obs-mono obs-meta-text">{coveragePct}%</span>
          </div>
        )}
        <div className="row" style={{ gap: 6, flexWrap: 'wrap' }} role="group" aria-label={`${agent.name} 可读取的记忆类型`}>
          {(Object.keys(memoryKindLabel) as MemoryKind[]).map((kind) => {
            const on = agent.memoryKinds.includes(kind)
            return (
              <Chip
                key={kind}
                on={on}
                disabled={!agent.enabled || mark === 'saving'}
                onToggle={() =>
                  void update({ memoryKinds: on ? agent.memoryKinds.filter((k) => k !== kind) : [...agent.memoryKinds, kind] })
                }
              >
                {memoryKindLabel[kind]}
              </Chip>
            )
          })}
        </div>
        <div className="spread">
          <span className="obs-meta-text">
            {agent.includeInferred ? '当前包含未确认的 AI 推测' : '当前仅使用你确认或亲口说过的记忆'}
          </span>
          <Switch
            label={`${agent.name} 包含推测`}
            checked={agent.includeInferred}
            disabled={!agent.enabled || mark === 'saving'}
            onChange={(v) => void update({ includeInferred: v })}
          />
        </div>
      </div>
    </div>
  )
}

export function MemoryPrivacySection({ draft, setDraft, snapshot }: {
  draft: MemoryPolicy
  setDraft: (update: (current: MemoryPolicy) => MemoryPolicy) => void
  snapshot: MemoryPolicySnapshot | null
}) {
  return (
    <Sheet title={<h3>隐私抽屉</h3>} pad aside={
      <Link className="obs-action-link" to="/settings?tab=data#settings-mcp">
        管理 MCP 钥匙 <ArrowUpRight size={13} />
      </Link>
    }>
      <PrivacyDrawerOverview policy={draft} snapshot={snapshot} setDraft={setDraft} />
      <div className="spread">
        <span className="obs-meta-text">外网搜索时过滤敏感信息</span>
        <Switch label="外网搜索脱敏红线" checked={draft.sensitivity.blockSensitiveWebSearch}
          onChange={(v) => setDraft((cur) => ({
            ...cur, sensitivity: { ...cur.sensitivity, blockSensitiveWebSearch: v },
          }))} />
      </div>
    </Sheet>
  )
}

export function MemoryAccessSettings({ agents, totalMemories }: { agents: Agent[]; totalMemories: number }) {
  return (
    <Sheet>
      <Fold
        title="高级：单模型细粒度覆写"
        summary="按需展开"
      >
        <div className="stack" style={{ paddingTop: 12 }}>
          <div className="stack-sm">
            <span className="obs-slider-lbl">单模型记忆类型与推测开关覆写</span>
            {agents.length === 0 ? (
              <Empty>还没有配置模型。</Empty>
            ) : (
              <div className="list">
                {agents.map((agent) => (
                  <AgentAccessRow key={agent.id} agent={agent} totalMemories={totalMemories} />
                ))}
              </div>
            )}
          </div>

        </div>
      </Fold>
    </Sheet>
  )
}
