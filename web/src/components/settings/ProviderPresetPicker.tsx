import { useMemo } from 'react'
import { Check, Globe, Search, Server } from 'lucide-react'
import { Tag } from '../ui'
import { type PresetCategory, type ProviderPreset, CATEGORY_TABS, PRESETS } from './providerPresets'

export function ProviderPresetPicker({
  category, setCategory, presetQuery, setPresetQuery, presetKey, applyPreset,
}: {
  category: PresetCategory
  setCategory: (category: PresetCategory) => void
  presetQuery: string
  setPresetQuery: (query: string) => void
  presetKey: string
  applyPreset: (preset: ProviderPreset) => void
}) {
  const filteredPresets = useMemo(() => {
    const q = presetQuery.trim().toLowerCase()
    return PRESETS.filter((p) => {
      if (category !== 'all' && p.category !== category && p.key !== 'custom') return false
      if (!q) return true
      return (
        p.label.toLowerCase().includes(q) ||
        p.desc.toLowerCase().includes(q) ||
        p.keywords.toLowerCase().includes(q) ||
        p.models.some((m) => m.toLowerCase().includes(q))
      )
    })
  }, [category, presetQuery])

  return (
    <div className="stack-sm">
      <div className="tiny muted">第一步：选一个常用厂家（已内置 {PRESETS.length - 1} 个海内外与本地模板，点选自动填好地址与协议）</div>

      <div className="provider-filter-bar">
        <div className="provider-cat-row" role="group" aria-label="按类别筛选厂家">
          {CATEGORY_TABS.map((tab) => (
            <button
              key={tab.key}
              type="button"
              className={`provider-model-chip${category === tab.key ? ' on' : ''}`}
              aria-pressed={category === tab.key}
              onClick={() => setCategory(tab.key)}
            >
              {tab.label}
            </button>
          ))}
        </div>
        <div className="provider-search-wrap">
          <Search size={13} className="muted" aria-hidden />
          <input
            className="input provider-search-input"
            aria-label="筛选模型厂家"
            placeholder="搜厂家或模型，如 通义 / Kimi / Claude / Perplexity…"
            value={presetQuery}
            onChange={(e) => setPresetQuery(e.target.value)}
          />
        </div>
      </div>

      <div className="provider-preset-grid provider-preset-scroll" role="group" aria-label="常用模型供应商模板">
        {filteredPresets.map((preset) => {
          const selected = preset.key === presetKey
          return (
            <button
              key={preset.key}
              type="button"
              className={`provider-preset-card${selected ? ' active' : ''}`}
              aria-pressed={selected}
              onClick={() => applyPreset(preset)}
            >
              <div className="spread" style={{ gap: 6 }}>
                <strong className="small">{preset.label}</strong>
                {selected ? (
                  <Check size={14} className="provider-preset-check" aria-hidden />
                ) : preset.search ? (
                  <Tag tone="info">联网</Tag>
                ) : preset.local ? (
                  <Server size={13} className="muted" aria-hidden />
                ) : (
                  <Globe size={13} className="muted" aria-hidden />
                )}
              </div>
              <span className="tiny muted">{preset.desc}</span>
            </button>
          )
        })}
        {filteredPresets.length === 0 && (
          <div className="tiny muted" style={{ gridColumn: '1 / -1', padding: '8px 4px' }}>
            没找到匹配的预设，可清空搜索词或选「自定义兼容」。
          </div>
        )}
      </div>
    </div>
  )
}
