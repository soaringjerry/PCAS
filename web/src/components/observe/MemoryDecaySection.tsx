import { useState } from 'react'
import { Flame, Pin, Plus, Sliders, Snowflake, Sun, Trash2 } from 'lucide-react'
import {
  DECAY_PRESETS,
  type GroupDecayOverride,
  type MemoryPolicy,
  type HeatBucket,
  type GroupOption,
} from '../../domain/memoryPolicy'
import { Button, Sheet, Tag } from '../ui'
import { DecayCurveChart } from './DecayCurveChart'

function deltaBadge(cur: number, base: number) {
  const diff = cur - base
  if (diff === 0) return null
  return (
    <span className={`obs-delta-pill${diff > 0 ? ' up' : ' down'}`}>
      {diff > 0 ? `+${diff}` : diff}
    </span>
  )
}

export function MemoryDecaySection({
  draft, setDraft, dirty, baseHeat, liveHeat, groupOptions,
}: {
  draft: MemoryPolicy
  setDraft: (update: (current: MemoryPolicy) => MemoryPolicy) => void
  dirty: boolean
  baseHeat: HeatBucket
  liveHeat: HeatBucket
  groupOptions: GroupOption[]
}) {
  const [newGroupKey, setNewGroupKey] = useState('')
  const [newGroupDays, setNewGroupDays] = useState(365)
  const [newGroupPinned, setNewGroupPinned] = useState(false)

  const addGroupOverride = () => {
    const chosen = newGroupKey.trim() || groupOptions[0]?.key || ''
    if (!chosen) return
    const name = groupOptions.find((g) => g.key === chosen)?.name || chosen
    const entry: GroupDecayOverride = {
      groupKey: chosen,
      groupName: name,
      halfLifeDays: newGroupPinned ? 0 : Math.max(1, Math.min(3650, newGroupDays)),
      pinned: newGroupPinned,
    }
    setDraft((cur) => ({
      ...cur,
      decay: {
        ...cur.decay,
        groupOverrides: [...cur.decay.groupOverrides.filter((g) => g.groupKey !== chosen), entry],
      },
    }))
    setNewGroupKey('')
  }

  const removeGroupOverride = (groupKey: string) => {
    setDraft((cur) => ({
      ...cur,
      decay: {
        ...cur.decay,
        groupOverrides: cur.decay.groupOverrides.filter((g) => g.groupKey !== groupKey),
      },
    }))
  }

  return (
    <Sheet title={<h3>1. 记忆遗忘曲线（对数时间轴）</h3>} pad>
      <div className="stack">
        <div className="obs-preset-row" role="group" aria-label="遗忘曲线快捷预设">
          {DECAY_PRESETS.map((p) => {
            const active =
              draft.decay.semanticHalfLifeDays === p.semanticHalfLifeDays &&
              draft.decay.episodicHalfLifeDays === p.episodicHalfLifeDays &&
              draft.decay.referenceHalfLifeDays === p.referenceHalfLifeDays &&
              draft.decay.reinforcementCap === p.reinforcementCap
            return (
              <button
                key={p.id}
                type="button"
                aria-pressed={active}
                className={`obs-preset-card${active ? ' active' : ''}`}
                onClick={() =>
                  setDraft((cur) => ({
                    ...cur,
                    decay: {
                      ...cur.decay,
                      semanticHalfLifeDays: p.semanticHalfLifeDays,
                      episodicHalfLifeDays: p.episodicHalfLifeDays,
                      referenceHalfLifeDays: p.referenceHalfLifeDays,
                      reinforcementCap: p.reinforcementCap,
                    },
                  }))
                }
              >
                <div className="obs-preset-title">{p.label}</div>
                <div className="obs-preset-note">{p.note}</div>
              </button>
            )
          })}
        </div>

        <div className="obs-lab-grid">
          <DecayCurveChart
            semanticDays={draft.decay.semanticHalfLifeDays}
            episodicDays={draft.decay.episodicHalfLifeDays}
            referenceDays={draft.decay.referenceHalfLifeDays}
            reinforcementCap={draft.decay.reinforcementCap}
          />

          <div className="stack">
            <div className="obs-slider-list">
              <label className="obs-slider-row">
                <div className="spread">
                  <span className="obs-slider-lbl">
                    <i className="obs-dot-inline" style={{ background: '#f59e0b' }} /> 长期事实半衰期
                  </span>
                  <strong className="obs-mono">{draft.decay.semanticHalfLifeDays} 天</strong>
                </div>
                <input
                  type="range"
                  aria-label="长期事实半衰期"
                  min={30}
                  max={730}
                  step={15}
                  value={draft.decay.semanticHalfLifeDays}
                  onChange={(e) =>
                    setDraft((cur) => ({
                      ...cur,
                      decay: { ...cur.decay, semanticHalfLifeDays: Number(e.target.value) },
                    }))
                  }
                />
                <span className="obs-meta-text">身份、偏好、长期习惯与规则</span>
              </label>

              <label className="obs-slider-row">
                <div className="spread">
                  <span className="obs-slider-lbl">
                    <i className="obs-dot-inline" style={{ background: '#3b82f6' }} /> 日常经历半衰期
                  </span>
                  <strong className="obs-mono">{draft.decay.episodicHalfLifeDays} 天</strong>
                </div>
                <input
                  type="range"
                  aria-label="日常经历半衰期"
                  min={7}
                  max={180}
                  step={1}
                  value={draft.decay.episodicHalfLifeDays}
                  onChange={(e) =>
                    setDraft((cur) => ({
                      ...cur,
                      decay: { ...cur.decay, episodicHalfLifeDays: Number(e.target.value) },
                    }))
                  }
                />
                <span className="obs-meta-text">近期行程、会议纪要、日常聊过的事情</span>
              </label>

              <label className="obs-slider-row">
                <div className="spread">
                  <span className="obs-slider-lbl">
                    <i className="obs-dot-inline" style={{ background: '#64748b' }} /> 外部参考半衰期
                  </span>
                  <strong className="obs-mono">{draft.decay.referenceHalfLifeDays} 天</strong>
                </div>
                <input
                  type="range"
                  aria-label="外部参考半衰期"
                  min={1}
                  max={90}
                  step={1}
                  value={draft.decay.referenceHalfLifeDays}
                  onChange={(e) =>
                    setDraft((cur) => ({
                      ...cur,
                      decay: { ...cur.decay, referenceHalfLifeDays: Number(e.target.value) },
                    }))
                  }
                />
                <span className="obs-meta-text">导入的邮件通知、临时单据、外部摘录</span>
              </label>

              <label className="obs-slider-row">
                <div className="spread">
                  <span className="obs-slider-lbl">常用强化倍数上限</span>
                  <strong className="obs-mono">{draft.decay.reinforcementCap}×</strong>
                </div>
                <input
                  type="range"
                  aria-label="常用强化倍数上限"
                  min={1}
                  max={20}
                  step={1}
                  value={draft.decay.reinforcementCap}
                  onChange={(e) =>
                    setDraft((cur) => ({
                      ...cur,
                      decay: { ...cur.decay, reinforcementCap: Number(e.target.value) },
                    }))
                  }
                />
                <span className="obs-meta-text">
                  每次被回答命中都会延长半衰期，最高 {draft.decay.reinforcementCap} 倍
                </span>
              </label>
            </div>

            <div className="obs-heat-panel" aria-label="实时记忆库活跃度影响预览">
              <div className="spread" style={{ marginBottom: 8 }}>
                <span className="obs-slider-lbl">对当前 {liveHeat.total} 条记忆的实时影响</span>
                {dirty && <Tag tone="accent">模拟预览</Tag>}
              </div>
              <div className="obs-heat-grid">
                <div className="obs-heat-cell hot">
                  <div className="row" style={{ gap: 5 }}>
                    <Flame size={14} /> 热门
                  </div>
                  <div className="obs-heat-val">
                    {liveHeat.hot} {deltaBadge(liveHeat.hot, baseHeat.hot)}
                  </div>
                </div>
                <div className="obs-heat-cell fading">
                  <div className="row" style={{ gap: 5 }}>
                    <Sun size={14} /> 变淡
                  </div>
                  <div className="obs-heat-val">
                    {liveHeat.fading} {deltaBadge(liveHeat.fading, baseHeat.fading)}
                  </div>
                </div>
                <div className="obs-heat-cell dormant">
                  <div className="row" style={{ gap: 5 }}>
                    <Snowflake size={14} /> 沉睡
                  </div>
                  <div className="obs-heat-val">
                    {liveHeat.dormant} {deltaBadge(liveHeat.dormant, baseHeat.dormant)}
                  </div>
                </div>
                <div className="obs-heat-cell pinned">
                  <div className="row" style={{ gap: 5 }}>
                    <Pin size={14} /> 置顶
                  </div>
                  <div className="obs-heat-val">
                    {liveHeat.pinned} {deltaBadge(liveHeat.pinned, baseHeat.pinned)}
                  </div>
                </div>
              </div>
            </div>
          </div>
        </div>

        <div className="obs-override-box">
          <div className="obs-slider-lbl" style={{ marginBottom: 10 }}>
            <Sliders size={14} style={{ verticalAlign: '-2px', marginRight: 6 }} />
            按记忆分组设例外（例如将「家人」永久置顶）
          </div>

          {draft.decay.groupOverrides.length > 0 && (
            <div className="obs-override-list">
              {draft.decay.groupOverrides.map((ov) => (
                <span key={ov.groupKey} className="obs-override-pill">
                  <strong>{ov.groupName || ov.groupKey}</strong>
                  <span className="obs-meta-text">
                    {ov.pinned ? '永久置顶（永不衰减）' : `半衰期 ${ov.halfLifeDays} 天`}
                  </span>
                  <button
                    type="button"
                    className="obs-clear-btn"
                    aria-label={`移除分组例外 ${ov.groupName || ov.groupKey}`}
                    onClick={() => removeGroupOverride(ov.groupKey)}
                  >
                    <Trash2 size={13} />
                  </button>
                </span>
              ))}
            </div>
          )}

          <div className="obs-override-form">
            {groupOptions.length > 0 ? (
              <select
                aria-label="选择要设例外的记忆分组"
                className="input"
                value={newGroupKey}
                onChange={(e) => setNewGroupKey(e.target.value)}
              >
                <option value="">选择记忆分组…</option>
                {groupOptions.map((g) => (
                  <option key={g.key} value={g.key}>
                    {g.name}（{g.count} 条）
                  </option>
                ))}
              </select>
            ) : (
              <input
                type="text"
                className="input"
                placeholder="输入分组名（如 entity:xxx）"
                aria-label="输入分组键名"
                value={newGroupKey}
                onChange={(e) => setNewGroupKey(e.target.value)}
              />
            )}
            <label className="obs-check-inline">
              <input
                type="checkbox"
                checked={newGroupPinned}
                onChange={(e) => setNewGroupPinned(e.target.checked)}
              />
              <span>永久置顶</span>
            </label>
            {!newGroupPinned && (
              <input
                type="number"
                className="input obs-num-input"
                min={1}
                max={3650}
                aria-label="分组例外半衰期天数"
                value={newGroupDays}
                onChange={(e) => setNewGroupDays(Number(e.target.value) || 180)}
              />
            )}
            <Button size="sm" icon={<Plus size={14} />} onClick={addGroupOverride} disabled={!newGroupKey.trim()}>
              添加例外
            </Button>
          </div>
        </div>
      </div>
    </Sheet>
  )
}
