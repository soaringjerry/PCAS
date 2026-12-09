import { useState } from 'react'
import { Download } from 'lucide-react'
import { sampleStateLabel } from '../../domain/labels'
import { formatAgo } from '../../domain/time'
import type { TrainingSample } from '../../domain/types'
import { downloadExport } from '../../store/api'
import { useStore } from '../../store/context'
import { useToast } from '../../store/toast'
import { TrustTag } from '../Marks'
import { Button, Empty, Sheet, Switch, Tag } from '../ui'

const sampleKind: Record<TrainingSample['kind'], string> = {
  correction: '你的纠正',
  'adopted-result': '采纳的结果',
  conversation: '对话',
}

function exportable(s: TrainingSample, confirmedOnly: boolean) {
  return s.state === 'included' && !s.stale && (!confirmedOnly || s.epistemic === 'confirmed')
}

/** Training samples curation and JSONL export, housed cleanly under Settings -> Data. */
export function TrainingData() {
  const { state, dispatch } = useStore()
  const toast = useToast()
  const [confirmedOnly, setConfirmedOnly] = useState(true)
  const ready = state.samples.filter((s) => exportable(s, confirmedOnly))

  return (
    <div className="stack" aria-label="训练数据">
      <Sheet pad>
        <div className="spread" style={{ flexWrap: 'wrap', gap: 10 }}>
          <div className="row-nowrap">
            <Switch label="只导出已确认的内容" checked={confirmedOnly} onChange={setConfirmedOnly} />
            <span>只导出已确认的内容</span>
          </div>
          <div className="row-nowrap">
            <span className="small muted">{ready.length} 条可以导出</span>
            <Button
              variant="primary"
              size="sm"
              icon={<Download size={14} />}
              disabled={!ready.length}
              onClick={() => void downloadExport(true, confirmedOnly).catch((e: Error) => toast.show(e.message))}
            >
              导出 JSONL
            </Button>
          </div>
        </div>
      </Sheet>
      <Sheet>
        {state.samples.length === 0 ? (
          <Empty>还没有样本。采纳一次交接结果，或者纠正一条记忆，就会有了。</Empty>
        ) : (
          <div className="list">
            {state.samples.map((s) => (
              <div key={s.id} className="item">
                <div className="grow stack-sm" style={{ gap: 6 }}>
                  <div className="row">
                    <Tag tone={sampleStateLabel[s.state].tone}>{sampleStateLabel[s.state].text}</Tag>
                    <Tag>{sampleKind[s.kind]}</Tag>
                    <TrustTag value={s.epistemic} />
                    {s.stale && <Tag tone="danger">来源变了</Tag>}
                  </div>
                  <div className="ink">问：{s.prompt}</div>
                  <div className="quote pre">{s.response}</div>
                  <div className="meta" style={{ marginTop: 0 }}>
                    <span>{s.origin.label}</span>
                    <span>第 {s.version} 版</span>
                    <span>{formatAgo(s.createdAt, state.settings.timezone ?? 'UTC')}</span>
                  </div>
                </div>
                <div className="stack-sm" style={{ flex: 'none' }}>
                  {s.state !== 'included' && (
                    <Button size="sm" disabled={s.stale} onClick={() => dispatch({ type: 'setSampleState', id: s.id, state: 'included' })}>
                      纳入
                    </Button>
                  )}
                  {s.state !== 'excluded' && (
                    <Button size="sm" variant="quiet" onClick={() => dispatch({ type: 'setSampleState', id: s.id, state: 'excluded' })}>
                      排除
                    </Button>
                  )}
                </div>
              </div>
            ))}
          </div>
        )}
      </Sheet>
    </div>
  )
}
