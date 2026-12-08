import { useMemo, useState } from 'react'
import { Link } from 'react-router'
import {
  ArrowUpRight,
  BookOpen,
  Check,
  Code2,
  Copy,
  Plus,
  ShieldAlert,
  Sparkles,
  Trash2,
} from 'lucide-react'
import { formatHitPct, formatYuan, type RoleProfile } from '../domain/team'
import { api } from '../store/api'
import { useShell } from '../store/shell'
import { useToast } from '../store/toast'
import { SideSheet } from './Overlay'
import { Button, Spinner, Tag } from './ui'

const SWATCHES = ['#2563eb', '#7c3aed', '#0d9488', '#d97706', '#059669', '#475569', '#db2777', '#dc2626']

function RoleDetailPanel({ active, onClose }: { active: RoleProfile; onClose: () => void }) {
  const { refreshRoster } = useShell()
  const toast = useToast()

  const [customName, setCustomName] = useState(active.name)
  const [customTitle, setCustomTitle] = useState(active.title)
  const [badgeColor, setBadgeColor] = useState(active.badgeColor || '#2563eb')
  const [preferredTier, setPreferredTier] = useState(active.preferredTier ?? '')
  const [rules, setRules] = useState<string[]>(active.standingRules ?? [])
  const [newRule, setNewRule] = useState('')
  const [saving, setSaving] = useState(false)
  const [showRawPrompt, setShowRawPrompt] = useState(false)
  const [copiedHash, setCopiedHash] = useState('')

  const addRule = () => {
    const t = newRule.trim()
    if (!t) return
    if (rules.includes(t)) {
      setNewRule('')
      return
    }
    setRules((prev) => [...prev, t])
    setNewRule('')
  }

  const saveProfile = async () => {
    setSaving(true)
    try {
      const nextRules = newRule.trim() ? [...rules, newRule.trim()] : rules
      await api(
        `/v1/workspace/roles/${encodeURIComponent(active.key)}`,
        {
          customName: customName.trim() === active.defaultName ? '' : customName.trim(),
          customTitle: customTitle.trim() === active.defaultTitle ? '' : customTitle.trim(),
          badgeColor,
          standingRules: nextRules,
          preferredProvider: active.preferredProvider ?? '',
          preferredTier,
        },
        'PUT',
      )
      setNewRule('')
      await refreshRoster()
      toast.show(`已更新「${customName.trim() || active.defaultName}」的工牌与岗位便签`)
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '保存角色配置失败')
    } finally {
      setSaving(false)
    }
  }

  const copyPrompt = async (hash: string, text: string) => {
    try {
      await navigator.clipboard.writeText(text)
      setCopiedHash(hash)
      toast.show('已复制底层系统说明书原文')
      window.setTimeout(() => setCopiedHash(''), 1800)
    } catch {
      toast.show('复制失败')
    }
  }

  return (
    <>
      <div className="playbook-hero">
        <div className="grow">
          <div className="playbook-hero-title">
            <span className="role-badge-dot" style={{ backgroundColor: active.badgeColor, width: 11, height: 11 }} />
            <span>{active.name}</span>
            <span className="muted" style={{ fontWeight: 500, fontSize: 14 }}>· {active.title}</span>
            {active.isFrontDoor && <Tag tone="accent">唯一总入口</Tag>}
            <Tag>{active.authorityLabel}</Tag>
          </div>
          <p className="playbook-hero-sub">{active.charter}</p>
        </div>
        <Link
          to={active.workspaceRoute}
          className="sit-action-btn"
          onClick={onClose}
          style={{ textDecoration: 'none' }}
        >
          <span>推门进「{active.workspaceLabel}」</span>
          <ArrowUpRight size={13} />
        </Link>
      </div>

      {active.category === 'core' && (
        <div className="playbook-stats">
          <div className="playbook-stat">
            <div className="playbook-stat-k">近 7 天接单调用</div>
            <div className="playbook-stat-v">{active.stats7d.calls} 次</div>
          </div>
          <div className="playbook-stat">
            <div className="playbook-stat-k">Prompt 缓存命中</div>
            <div className="playbook-stat-v">{formatHitPct(active.stats7d.cacheHitRatePct)}</div>
          </div>
          <div className="playbook-stat">
            <div className="playbook-stat-k">缓存已省费用</div>
            <div className="playbook-stat-v saved">{formatYuan(active.stats7d.cacheSavings)}</div>
          </div>
          <div className="playbook-stat">
            <div className="playbook-stat-k">近 7 天实付</div>
            <div className="playbook-stat-v">{formatYuan(active.stats7d.cost)}</div>
          </div>
        </div>
      )}

      <div className="playbook-section">
        <h3><BookOpen size={14} /> 岗位职责与上下文配方</h3>
        <ul className="playbook-list">
          {active.responsibilities.map((item, i) => <li key={i}>{item}</li>)}
        </ul>
        <div style={{ marginTop: 10 }}>
          <div className="small muted" style={{ fontWeight: 600, marginBottom: 4 }}>上下文三层缓存装配（质量 × 成本最优）：</div>
          <ul className="playbook-list">
            {active.contextRecipe.map((item, i) => <li key={i}>{item}</li>)}
          </ul>
        </div>
      </div>

      <div className="playbook-section">
        <h3><ShieldAlert size={14} /> 行为红线（绝不越界）</h3>
        <ul className="playbook-list guardrails">
          {active.guardrails.map((item, i) => <li key={i}>{item}</li>)}
        </ul>
      </div>

      <div className="playbook-section">
        <h3><Sparkles size={14} /> 自定义工牌与主人便签（实时生效）</h3>
        <div className="playbook-form-grid">
          <div className="playbook-field">
            <label htmlFor="role-custom-name">给 TA 起个好记的名字</label>
            <input
              id="role-custom-name"
              value={customName}
              maxLength={48}
              placeholder={active.defaultName}
              onChange={(e) => setCustomName(e.target.value)}
            />
          </div>
          <div className="playbook-field">
            <label htmlFor="role-custom-title">岗位称呼</label>
            <input
              id="role-custom-title"
              value={customTitle}
              maxLength={64}
              placeholder={active.defaultTitle}
              onChange={(e) => setCustomTitle(e.target.value)}
            />
          </div>
          <div className="playbook-field">
            <label>工牌色标</label>
            <div className="playbook-swatches">
              {SWATCHES.map((c) => (
                <button
                  key={c}
                  type="button"
                  className={`playbook-swatch${badgeColor.toLowerCase() === c ? ' active' : ''}`}
                  style={{ backgroundColor: c }}
                  aria-label={`选择颜色 ${c}`}
                  onClick={() => setBadgeColor(c)}
                />
              ))}
            </div>
          </div>
          <div className="playbook-field">
            <label htmlFor="role-tier-select">算力档位偏好</label>
            <select
              id="role-tier-select"
              value={preferredTier}
              onChange={(e) => setPreferredTier(e.target.value)}
            >
              <option value="">跟随自动路由默认</option>
              <option value="reasoning">Reasoning · 最高质量</option>
              <option value="balanced">Balanced · 均衡主力</option>
              <option value="fast">Fast · 极速低价</option>
              <option value="local">Local · 本地零费隐私</option>
            </select>
            <span className="small muted">
              由单一模型网关自动生效，同角色优先粘性复用上次模型以吃满 Prompt 缓存折扣；预算触发红线时自动降级。
            </span>
          </div>
        </div>

        <div className="playbook-field" style={{ marginTop: 12 }}>
          <label>主人补充便签（自动注入此角色的上下文，随时增删）</label>
          <div className="standing-rules-list">
            {rules.map((r, idx) => (
              <div key={idx} className="standing-rule-row">
                <span>{r}</span>
                <button
                  type="button"
                  className="order-foot-btn danger"
                  aria-label={`删除便签：${r}`}
                  onClick={() => setRules((prev) => prev.filter((_, i) => i !== idx))}
                >
                  <Trash2 size={13} />
                </button>
              </div>
            ))}
            {rules.length === 0 && (
              <div className="small muted">还没有给「{active.name}」贴专属便签。可以写一句工作习惯，比如“方案先给结论表格”。</div>
            )}
          </div>
          <div className="standing-rule-add">
            <input
              value={newRule}
              maxLength={240}
              placeholder="贴一条新便签，例如：回复控制在三行以内、预算超 200 元先问我"
              onChange={(e) => setNewRule(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault()
                  addRule()
                }
              }}
            />
            <Button variant="quiet" icon={<Plus size={14} />} onClick={addRule}>
              贴上
            </Button>
          </div>
        </div>

        <div className="row" style={{ marginTop: 12, justifyContent: 'flex-end', gap: 8 }}>
          <Button variant="primary" disabled={saving} onClick={() => void saveProfile()}>
            {saving ? '保存中…' : '保存工牌与便签'}
          </Button>
        </div>
      </div>

      <div className="playbook-section">
        <div className="row" style={{ justifyContent: 'space-between' }}>
          <h3 style={{ margin: 0 }}><Code2 size={14} /> 底层真实系统 Prompt（只读审计 · 来自 internal/prompts）</h3>
          <button
            type="button"
            className="order-foot-btn"
            onClick={() => setShowRawPrompt((v) => !v)}
          >
            {showRawPrompt ? '收起原文' : `展开 ${active.prompts.length} 份底层说明书`}
          </button>
        </div>
        {showRawPrompt && (
          <div style={{ marginTop: 10, display: 'flex', flexDirection: 'column', gap: 10 }}>
            {active.prompts.map((pr) => (
              <div key={pr.name}>
                <div className="row" style={{ justifyContent: 'space-between', fontSize: 12 }}>
                  <span><strong>{pr.name}</strong> <code className="muted">sha256:{pr.hash.slice(0, 12)}</code></span>
                  <button
                    type="button"
                    className="order-foot-btn"
                    onClick={() => void copyPrompt(pr.hash, pr.text)}
                  >
                    {copiedHash === pr.hash ? <Check size={12} /> : <Copy size={12} />} 复制
                  </button>
                </div>
                <pre className="prompt-raw-box">{pr.text.trim()}</pre>
              </div>
            ))}
          </div>
        )}
      </div>
    </>
  )
}

/** Interactive Team Directory & 《岗位说明书》 drawer. */
export function RolePlaybookSheet({ initialRoleKey, onClose }: { initialRoleKey?: string; onClose: () => void }) {
  const { roster } = useShell()
  const allRoles = useMemo<RoleProfile[]>(() => {
    if (!roster) return []
    return [...roster.core, ...roster.shopkeepers, ...roster.areas]
  }, [roster])

  const [selectedKey, setSelectedKey] = useState(initialRoleKey || 'secretary')
  const active = useMemo(
    () => allRoles.find((r) => r.key === selectedKey) ?? roster?.frontDoor ?? allRoles[0] ?? null,
    [allRoles, roster, selectedKey],
  )

  return (
    <SideSheet title="团队名录与岗位说明书" className="playbook-sheet" onClose={onClose}>
      {!roster || !active ? (
        <div className="row" style={{ padding: 24, justifyContent: 'center' }}>
          <Spinner />
          <span>正在加载团队名录…</span>
        </div>
      ) : (
        <>
          <div className="playbook-nav" role="tablist" aria-label="选择团队角色">
            <div className="playbook-nav-group">常驻核心班子（前台唯一总入口 + 内部专家子角色）</div>
            {roster.core.map((r) => (
              <button
                key={r.key}
                type="button"
                role="tab"
                aria-selected={active.key === r.key}
                className={`playbook-pill${active.key === r.key ? ' active' : ''}`}
                onClick={() => setSelectedKey(r.key)}
              >
                <span className="role-badge-dot" style={{ backgroundColor: r.badgeColor }} />
                <span>{r.name}</span>
                <span className="muted" style={{ fontSize: 11 }}>{r.title}</span>
              </button>
            ))}

            {roster.shopkeepers.length > 0 && (
              <>
                <div className="playbook-nav-group">项目门店掌门人（按需唤醒 · 门店缓存前缀）</div>
                {roster.shopkeepers.map((r) => (
                  <button
                    key={r.key}
                    type="button"
                    role="tab"
                    aria-selected={active.key === r.key}
                    className={`playbook-pill${active.key === r.key ? ' active' : ''}`}
                    onClick={() => setSelectedKey(r.key)}
                  >
                    <span className="role-badge-dot" style={{ backgroundColor: r.badgeColor }} />
                    <span>{r.name}</span>
                  </button>
                ))}
              </>
            )}

            {roster.areas.length > 0 && (
              <>
                <div className="playbook-nav-group">区域态势经理（0-LLM 离线巡店聚合）</div>
                {roster.areas.map((r) => (
                  <button
                    key={r.key}
                    type="button"
                    role="tab"
                    aria-selected={active.key === r.key}
                    className={`playbook-pill${active.key === r.key ? ' active' : ''}`}
                    onClick={() => setSelectedKey(r.key)}
                  >
                    <span className="role-badge-dot" style={{ backgroundColor: r.badgeColor }} />
                    <span>{r.name}</span>
                  </button>
                ))}
              </>
            )}
          </div>

          <RoleDetailPanel key={`${active.key}:${active.updatedAt ?? ''}`} active={active} onClose={onClose} />
        </>
      )}
    </SideSheet>
  )
}
