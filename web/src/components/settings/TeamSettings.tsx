import { useState } from 'react'
import { Link } from 'react-router'
import { ArrowUpRight, Compass } from 'lucide-react'
import type { SkinPack, SkinSelection } from '../../domain/self'
import type { RoleProfile } from '../../domain/team'
import { api } from '../../store/api'
import { useSelfAction } from '../../store/self'
import { useShell } from '../../store/shell'
import { useRead } from '../../store/studio'
import { RoleAvatar } from '../RoleBadge'
import { Button, Fold, Sheet, Spinner, Tag } from '../ui'

const TIER_LABELS: Record<string, string> = {
  reasoning: '深度推理',
  balanced: '均衡主力',
  fast: '轻量高速',
  local: '本地零费',
}

function RoleListRow({ role }: { role: RoleProfile }) {
  const { openPlaybook } = useShell()
  const open = () => openPlaybook(role.key)
  return (
    <div className="setting team-dir-row">
      <button type="button" className="team-dir-main" onClick={open}>
        <span className="row companion-row">
          <RoleAvatar url={role.avatarUrl} color={role.badgeColor} />
          <strong className="team-dir-name">{role.name}</strong>
          <span className="small muted">{role.worldlineLabel || role.title}</span>
          {role.isFrontDoor && <Tag tone="accent">大厅</Tag>}
          {role.category === 'shopkeeper' && <Tag>{role.workspaceLabel}</Tag>}
          {role.preferredTier && <Tag tone="info">档位：{TIER_LABELS[role.preferredTier] ?? role.preferredTier}</Tag>}
        </span>
        <span className="small muted team-dir-charter">{role.personaNote || role.charter}</span>
      </button>
      <Button size="sm" variant="quiet" onClick={open}>岗位说明书</Button>
    </div>
  )
}

const skinsPath = '/v1/workspace/skins'

function SkinSettings({ projects }: { projects: RoleProfile[] }) {
  const { refreshRoster } = useShell()
  const [read] = useRead(skinsPath, 0, () => api<SkinSelection & { skins: SkinPack[] }>(skinsPath))
  const [saved, setSaved] = useState<SkinSelection>()
  const { busy, run } = useSelfAction()
  if (read.phase !== 'ready' || !read.value?.skins?.length) return null
  const { skins } = read.value
  const { skinId, worldlineSkins = {} } = saved ?? read.value
  const active = skins.find((skin) => skin.id === skinId)
  const save = (selection: SkinSelection) => run(async () => {
    const next = await api<SkinSelection>(skinsPath + '/active', selection, 'PUT')
    setSaved(next?.skinId ? next : selection)
    await refreshRoster()
  })
  const bind = (id: string, key: string) => {
    const next = { ...worldlineSkins }
    if (key) next[id] = key
    else delete next[id]
    void save({ skinId, worldlineSkins: next })
  }
  return (
    <section className="section stack-sm">
      <h2 className="section-title">换装皮肤包与平行世界观</h2>
      <p className="companion-note">跨模型同一块意识芯片 · 核心记忆互通 · 工作区卷宗隔离 · 自然克制不抢麦</p>
      {Object.keys(worldlineSkins).length > 0 && <p className="small muted">切换皮肤包后，项目会使用新皮肤包的默认世界线。</p>}
      <div className="skin-grid">
        {skins.map((skin) => (
          <article className="skin-card" key={skin.id} data-active={skin.id === skinId}>
            <div className="row companion-row">
              <RoleAvatar url={skin.avatar && skinsPath + '/' + skin.id + '/assets/' + encodeURIComponent(skin.avatar)} color={skin.accentColor} />
              <strong>{skin.name}</strong>
              {skin.builtIn && <Tag>内置</Tag>}
            </div>
            <div className="small">{skin.companionName} · {skin.companionTitle}</div>
            <p className="small muted">{skin.description}</p>
            <Button size="sm" disabled={busy || skin.id === skinId} onClick={() => {
              const allowed = new Set([
                ...(skin.worldlinePresets ?? []).map((p) => p.key),
                ...Object.keys(skin.worldlines ?? {}),
              ])
              const kept = Object.fromEntries(Object.entries(worldlineSkins).filter(([, k]) => allowed.has(k)))
              void save({ skinId: skin.id, worldlineSkins: kept })
            }}>
              {skin.id === skinId ? '已启用' : '启用'}
            </Button>
          </article>
        ))}
      </div>
      {active?.worldlinePresets?.length && projects.length > 0 ? (
        <Sheet title="项目世界线预设">
          {projects.map(({ targetId, workspaceLabel }) => {
            if (!targetId) return null
            const fixed = active.worldlines?.[targetId]
            const key = worldlineSkins[targetId] ?? ''
            return (
              <label key={targetId} className="setting">
                <span className="setting-text">{workspaceLabel}</span>
                {fixed ? <Tag>{fixed.label || '皮肤包指定'}</Tag> : (
                  <select className="input companion-select" aria-label={workspaceLabel + ' 世界线预设'} disabled={busy}
                    value={key} onChange={(e) => bind(targetId, e.target.value)}>
                    <option value="">跟随项目默认</option>
                    {key && !active.worldlinePresets?.some((p) => p.key === key) && <option value={key}>{active.worldlines?.[key]?.label || key}</option>}
                    {active.worldlinePresets?.map((p) => <option key={p.key} value={p.key}>{active.worldlines?.[p.key]?.label || p.label || p.key}</option>)}
                  </select>
                )}
              </label>
            )
          })}
        </Sheet>
      ) : null}
    </section>
  )
}

export function TeamSettings() {
  const { roster, situation, openSituation } = useShell()
  const projects = roster?.shopkeepers ?? []
  const silent = [...(roster?.core ?? []), ...(roster?.areas ?? [])].filter((role) =>
    role.executionMode ? role.executionMode === 'silent_subthread' : role.key !== roster?.frontDoor.key)
  return (
    <div className="stack companion-settings">
      <SkinSettings projects={projects} />
      <section className="section stack-sm">
        <div className="spread companion-row">
          <h2 className="section-title">平行世界线（大厅与项目工作区）</h2>
          <Link className="btn btn-quiet btn-sm" to="/settings?tab=models">全局模型与预算 <ArrowUpRight size={13} /></Link>
        </div>
        <p className="small muted">点击世界线可设置常驻规则，在「高级」里可单独指定算力档位。</p>
        <Sheet>
          {roster ? <>
            <RoleListRow role={roster.frontDoor} />
            {projects.map((role) => <RoleListRow key={role.key} role={role} />)}
          </> : <div className="setting"><Spinner /> 正在读取世界线…</div>}
          <div className="setting">
            <div className="setting-text">
              <div className="ink">此刻现场</div>
              {situation && <div className="small muted">{situation.where.summary} · {situation.what.summary} · {situation.who.summary}</div>}
            </div>
            <Button size="sm" icon={<Compass size={14} />} onClick={openSituation}>调整此刻现场</Button>
          </div>
        </Sheet>
      </section>
      {silent.length > 0 && (
        <Fold title="后台静默子线程" summary={silent.length + ' 项'}>
          <p className="section-note">检索、起草和核对都在后台完成。子线程不会单独发言。</p>
          <Sheet>{silent.map((role) => <RoleListRow key={role.key} role={role} />)}</Sheet>
        </Fold>
      )}
    </div>
  )
}
