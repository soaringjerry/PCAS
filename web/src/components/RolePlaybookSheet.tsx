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
import { formatHitPct, workspaceLabel, type RoleProfile } from '../domain/team'
import { api } from '../store/api'
import { useShell } from '../store/shell'
import { useToast } from '../store/toast'
import { SideSheet } from './Overlay'
import { Button, Fold, Spinner, Tag } from './ui'

const SWATCHES = ['#2563eb', '#7c3aed', '#0d9488', '#d97706', '#059669', '#475569', '#db2777', '#dc2626']

const TIER_SUMMARY: Record<string, string> = {
  reasoning: '深度推理',
  balanced: '均衡主力',
  fast: '轻量高速',
  local: '本地零费',
}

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

  const saveProfile = async (scope: 'profile' | 'tier' = 'profile') => {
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
      const displayName = customName.trim() || active.defaultName
      toast.show(scope === 'tier' ? `已更新「${displayName}」的算力档位偏好` : `已更新「${displayName}」的称呼与专属便签`)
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

  const tierSummary = preferredTier ? `档位：${TIER_SUMMARY[preferredTier] ?? preferredTier}` : '跟随全局路由'

  return (
    <>
      <div className="playbook-hero">
        <div className="grow">
          <div className="playbook-hero-title">
            <span className="role-badge-dot" style={{ backgroundColor: active.badgeColor, width: 11, height: 11 }} />
            <span>{workspaceLabel(active.name)}</span>
            <span className="muted" style={{ fontWeight: 500, fontSize: 14 }}>· {workspaceLabel(active.title)}</span>
            {active.isFrontDoor && <Tag tone="accent">大厅</Tag>}
            <Tag>{active.authorityLabel}</Tag>
          </div>
          <p className="playbook-hero-sub">{workspaceLabel(active.charter)}</p>
        </div>
        <Link
          to={active.workspaceRoute}
          className="sit-action-btn"
          onClick={onClose}
          style={{ textDecoration: 'none' }}
        >
          <span>打开「{workspaceLabel(active.workspaceLabel)}」</span>
          <ArrowUpRight size={13} />
        </Link>
      </div>

      <div className="playbook-section">
        <h3><BookOpen size={14} /> 岗位职责</h3>
        <ul className="playbook-list">
          {active.responsibilities.map((item, i) => <li key={i}>{workspaceLabel(item)}</li>)}
        </ul>
      </div>

      <div className="playbook-section">
        <h3><ShieldAlert size={14} /> 行为边界</h3>
        <ul className="playbook-list guardrails">
          {active.guardrails.map((item, i) => <li key={i}>{workspaceLabel(item)}</li>)}
        </ul>
      </div>

      <div className="playbook-section">
        <h3><Sparkles size={14} /> 称呼与专属便签（实时生效）</h3>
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
            <label>角色色标</label>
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
        </div>

        <div className="playbook-field" style={{ marginTop: 12 }}>
          <label>专属便签（自动交给这位成员参考，随时增删）</label>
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
              <div className="small muted">还没有给「{workspaceLabel(active.name)}」贴专属便签。可以写一句工作习惯，比如“方案先给结论表格”。</div>
            )}
          </div>
          <div className="standing-rule-add">
            <input
              value={newRule}
              maxLength={240}
              placeholder="贴一条新便签，例如：回复控制在三行以内、预算超 $30 先问我"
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
            {saving ? '保存中…' : '保存称呼与便签'}
          </Button>
        </div>
      </div>

      <div className="playbook-section" style={{ padding: 0, overflow: 'hidden' }}>
        <Fold title="高级：算力档位与底层说明书" summary={`${tierSummary} · ${active.prompts.length} 份原文`}>
          <div className="stack" style={{ paddingTop: 4 }}>
            <div className="playbook-field">
              <label htmlFor="role-tier-select">算力档位偏好</label>
              <select
                id="role-tier-select"
                value={preferredTier}
                onChange={(e) => setPreferredTier(e.target.value)}
              >
                <option value="">跟随自动路由默认</option>
                <option value="reasoning">Reasoning · 深度推理</option>
                <option value="balanced">Balanced · 均衡主力</option>
                <option value="fast">Fast · 轻量高速</option>
                <option value="local">Local · 本地零费隐私</option>
              </select>
              <span className="small muted">
                单独设定档位时，会优先于「模型与预算」里的场景指定；留空则按全局规则调度（项目世界线未单独设定时沿用副手档位）。{' '}
                <Link to="/settings?tab=models" onClick={onClose}>去模型与预算 ›</Link>
              </span>
              <div className="row" style={{ justifyContent: 'flex-end', marginTop: 6 }}>
                <Button size="sm" variant="primary" disabled={saving} onClick={() => void saveProfile('tier')}>
                  {saving ? '保存中…' : '保存档位偏好'}
                </Button>
              </div>
            </div>

            {active.contextRecipe.length > 0 && (
              <div>
                <div className="small muted" style={{ fontWeight: 600, marginBottom: 4 }}>上下文装配说明</div>
                <ul className="playbook-list">
                  {active.contextRecipe.map((item, i) => <li key={i}>{workspaceLabel(item)}</li>)}
                </ul>
              </div>
            )}

            {active.category === 'core' && (
              <div className="small muted">
                近 7 天调用：{active.stats7d.calls} 次 · 缓存命中 {formatHitPct(active.stats7d.cacheHitRatePct)} ·{' '}
                <Link to="/observe?tab=usage" onClick={onClose}>在观察面板看 ›</Link>
              </div>
            )}

            <div>
              <div className="row" style={{ justifyContent: 'space-between' }}>
                <span className="small muted" style={{ fontWeight: 600, display: 'inline-flex', alignItems: 'center', gap: 5 }}>
                  <Code2 size={13} /> 底层真实系统 Prompt（只读 · internal/prompts）
                </span>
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
          </div>
        </Fold>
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
    <SideSheet title="世界线与岗位说明书" className="playbook-sheet" onClose={onClose}>
      {!roster || !active ? (
        <div className="row" style={{ padding: 24, justifyContent: 'center' }}>
          <Spinner />
          <span>正在加载团队名录…</span>
        </div>
      ) : (
        <>
          <div className="playbook-nav" role="tablist" aria-label="选择世界线或后台线程">
            <div className="playbook-nav-group">大厅与后台线程</div>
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
                <span>{workspaceLabel(r.name)}</span>
                <span className="muted" style={{ fontSize: 11 }}>{workspaceLabel(r.title)}</span>
              </button>
            ))}

            {roster.shopkeepers.length > 0 && (
              <>
                <div className="playbook-nav-group">项目世界线</div>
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
                    <span>{workspaceLabel(r.workspaceLabel)} · {workspaceLabel(r.worldlineLabel || r.name)}</span>
                  </button>
                ))}
              </>
            )}

            {roster.areas.length > 0 && (
              <>
                <div className="playbook-nav-group">区域汇总</div>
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
                    <span>{workspaceLabel(r.name)}</span>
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
