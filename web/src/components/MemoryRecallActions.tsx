import { useState } from 'react'
import type { Memory } from '../domain/types'
import { useStore } from '../store/context'
import { useToast } from '../store/toast'

export function MemoryRecallActions({ memory }: { memory: Memory }) {
  const { dispatch } = useStore()
  const toast = useToast()
  const [busy, setBusy] = useState(false)
  const { id, pinned, visibleTo } = memory

  async function suppress() {
    setBusy(true)
    const ok = await dispatch({ type: 'setMemoryVisibility', id, agentIds: [] })
    setBusy(false)
    if (!ok) return
    // Visibility changes have no undoAction entry. Restore just the previous readers.
    toast.show('已设为仅自己可见，AI 不再引用', {
      undo: async () => {
        if (await dispatch({ type: 'setMemoryVisibility', id, agentIds: visibleTo })) toast.show('已恢复原来的可见范围')
      },
    })
  }

  return (
    <div className="memory-recall-actions" onClick={(e) => e.stopPropagation()}>
      <button type="button" className="btn btn-sm btn-quiet" aria-pressed={Boolean(pinned)} disabled={busy}
        onClick={async () => {
          setBusy(true)
          await dispatch({ type: 'pinMemory', id })
          setBusy(false)
        }}>📌 {pinned ? '取消钉住' : '钉死不忘'}</button>
      <button type="button" className="btn btn-sm btn-quiet" disabled={busy || !visibleTo.length}
        title={visibleTo.length ? '让所有 AI 停止引用这条记忆' : '只有你能看'} onClick={suppress}>
        🙈 翻篇别再提
      </button>
    </div>
  )
}
