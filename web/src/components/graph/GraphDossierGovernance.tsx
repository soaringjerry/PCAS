import { EyeOff, Scissors } from 'lucide-react'
import { useStore } from '../../store/context'
import { api, APIError } from '../../store/api'
import { Button } from '../ui'
import { KIND_META } from './layout'
import type { KnowledgeGraphNode, NodeDossier } from './types'

interface GraphDossierGovernanceProps {
  dossier: NodeDossier
  otherGraphEntities: KnowledgeGraphNode[]
  govBusy: boolean
  govMsg: string
  parentTargetId: string
  mergeTargetId: string
  onParentTargetChange: (id: string) => void
  onMergeTargetChange: (id: string) => void
  onRunEntityAction: (fn: () => Promise<void>, successText: string, clearSelection?: boolean) => Promise<void>
}

export function GraphDossierGovernance({
  dossier,
  otherGraphEntities,
  govBusy,
  govMsg,
  parentTargetId,
  mergeTargetId,
  onParentTargetChange,
  onMergeTargetChange,
  onRunEntityAction,
}: GraphDossierGovernanceProps) {
  const { refresh } = useStore()
  const entityId = dossier.node.entityId
  if (!entityId) return null

  return (
    <div className="gkg-gov-box">
      {govMsg && <div className="gkg-gov-msg">{govMsg}</div>}
      <div className="gkg-gov-row">
        <label className="small muted" htmlFor="gkg-reparent-sel">归属到上级节点</label>
        <div style={{ display: 'flex', gap: 6 }}>
          <select
            id="gkg-reparent-sel"
            className="gkg-select"
            value={parentTargetId}
            onChange={(e) => onParentTargetChange(e.target.value)}
          >
            <option value="">选择上级（机构 / 工作室 / 领域）…</option>
            {otherGraphEntities.map((n) => (
              <option key={n.entityId} value={n.entityId}>
                [{(KIND_META[n.kind] ?? KIND_META.topic).label}] {n.name} ({n.count})
              </option>
            ))}
          </select>
          <Button
            size="sm"
            variant="primary"
            disabled={!parentTargetId || govBusy}
            onClick={() =>
              void onRunEntityAction(async () => {
                await api(`/v1/workspace/knowledge/entities/${entityId}/reparent`, {
                  parentEntityId: parentTargetId,
                  relationType: 'belongs_to',
                })
                onParentTargetChange('')
              }, '已建立父子层级归属')
            }
          >
            挂载
          </Button>
        </div>
      </div>

      <div className="gkg-gov-row">
        <label className="small muted" htmlFor="gkg-merge-sel">合并到另一个实体（可跨类型，支持撤销）</label>
        <div style={{ display: 'flex', gap: 6 }}>
          <select
            id="gkg-merge-sel"
            className="gkg-select"
            value={mergeTargetId}
            onChange={(e) => onMergeTargetChange(e.target.value)}
          >
            <option value="">选择保留的目标实体…</option>
            {otherGraphEntities.map((n) => (
              <option key={n.entityId} value={n.entityId}>
                [{(KIND_META[n.kind] ?? KIND_META.topic).label}] {n.name} ({n.count})
              </option>
            ))}
          </select>
          <Button
            size="sm"
            disabled={!mergeTargetId || govBusy}
            onClick={() =>
              void onRunEntityAction(
                async () => {
                  await api(`/v1/workspace/knowledge/entities/${entityId}/merge`, {
                    targetEntityId: mergeTargetId,
                  })
                  onMergeTargetChange('')
                },
                '已合并实体（可在智能整理台随时撤销）',
                true,
              )
            }
          >
            合并
          </Button>
        </div>
      </div>

      <div className="gkg-gov-row">
        <span className="small muted">更改实体类型</span>
        <div style={{ display: 'flex', gap: 4, flexWrap: 'wrap' }}>
          {(['area', 'project', 'organization', 'person', 'place', 'topic'] as const).map((k) => (
            <button
              key={k}
              type="button"
              disabled={govBusy || dossier.node.kind === k}
              className={`gkg-pill${dossier.node.kind === k ? ' active' : ''}`}
              style={{ padding: '3px 8px', fontSize: 11.5 }}
              onClick={() =>
                void onRunEntityAction(async () => {
                  try {
                    await api(`/v1/workspace/knowledge/entities/${entityId}/retype`, {
                      entityType: k, expectedEntityType: dossier.node.kind,
                    })
                  } catch (error) {
                    if (error instanceof APIError && error.status === 409) {
                      await refresh()
                      throw new Error('实体已更改，请在历史版本中检查并发修改', { cause: error })
                    }
                    throw error
                  }
                }, `已将类型修改为「${KIND_META[k].label}」`)
              }
            >
              {KIND_META[k].label}
            </button>
          ))}
        </div>
      </div>

      <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap', paddingTop: 2 }}>
        <Button
          size="sm"
          disabled={govBusy}
          onClick={() =>
            void onRunEntityAction(
              async () => {
                await api(`/v1/workspace/knowledge/entities/${entityId}/split-by-source`, undefined, 'POST')
              },
              '已按原始对话来源拆分归位至对应课程/项目',
              true,
            )
          }
        >
          <Scissors size={12} /> 按对话拆回对应课程
        </Button>
        <Button
          size="sm"
          disabled={govBusy}
          onClick={() =>
            void onRunEntityAction(
              async () => {
                await api(`/v1/workspace/knowledge/entities/${entityId}/visibility`, {
                  hidden: true,
                })
              },
              '已从图谱折叠隐藏（原记忆 100% 保留）',
              true,
            )
          }
        >
          <EyeOff size={12} /> 从图谱隐藏
        </Button>
      </div>
    </div>
  )
}
