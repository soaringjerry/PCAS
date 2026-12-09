import { Link } from 'react-router'
import { ArrowUpRight, Compass, Users } from 'lucide-react'
import type { RoleProfile } from '../../domain/team'
import { useShell } from '../../store/shell'
import { Button, Sheet, Spinner, Tag } from '../ui'

const TIER_LABELS: Record<string, string> = {
  reasoning: '深度推理',
  balanced: '均衡主力',
  fast: '轻量高速',
  local: '本地零费',
}

function RoleListRow({ role, onOpen }: { role: RoleProfile; onOpen: (key: string) => void }) {
  return (
    <div className="setting team-dir-row">
      <button
        type="button"
        className="team-dir-main"
        onClick={() => onOpen(role.key)}
      >
        <div className="row" style={{ gap: 8, flexWrap: 'wrap' }}>
          <span className="role-badge-dot" style={{ backgroundColor: role.badgeColor }} />
          <strong className="team-dir-name">{role.name}</strong>
          <span className="small muted">{role.title}</span>
          {role.isFrontDoor && <Tag tone="accent">前台总管</Tag>}
          {role.preferredTier && (
            <Tag tone="info">档位：{TIER_LABELS[role.preferredTier] ?? role.preferredTier}</Tag>
          )}
        </div>
        <div className="small muted team-dir-charter">{role.charter}</div>
      </button>
      <div className="row" style={{ gap: 6, flex: 'none' }}>
        <Button size="sm" variant="quiet" onClick={() => onOpen(role.key)}>
          岗位说明书
        </Button>
      </div>
    </div>
  )
}

/**
 * Team directory inside Settings (/settings?tab=team).
 * Lists core team members, project shopkeepers, and area managers with
 * 1-click access to each member's playbook & standing rules.
 */
export function TeamSettings() {
  const { roster, situation, openPlaybook, openSituation } = useShell()

  return (
    <div className="stack">
      <section className="section">
        <div className="spread" style={{ gap: 10, flexWrap: 'wrap', marginBottom: 10 }}>
          <div>
            <h2 className="section-title" style={{ margin: 0 }}>此刻现场</h2>
            <p className="section-note" style={{ margin: '4px 0 0' }}>
              团队成员协作时默认会参考你的身份偏好、所在地点与当前焦点。
            </p>
          </div>
          <Button size="sm" icon={<Compass size={14} />} onClick={openSituation}>
            调整此刻现场
          </Button>
        </div>
        {situation && (
          <Sheet>
            <div className="setting">
              <div className="setting-text">
                <div className="ink">{situation.where.summary} · {situation.what.summary}</div>
                <div className="small muted">{situation.who.summary}</div>
              </div>
              <Button size="sm" variant="quiet" onClick={openSituation}>
                修改
              </Button>
            </div>
          </Sheet>
        )}
      </section>

      <section className="section">
        <div className="spread" style={{ gap: 10, flexWrap: 'wrap', marginBottom: 10 }}>
          <div>
            <h2 className="section-title" style={{ margin: 0 }}>团队成员与岗位说明书</h2>
            <p className="section-note" style={{ margin: '4px 0 0' }}>
              点任意成员可以修改称呼、贴专属便签，或在「高级」里单独指定算力档位。
            </p>
          </div>
          <Link className="btn btn-quiet btn-sm" to="/settings?tab=models">
            全局模型与预算 <ArrowUpRight size={13} />
          </Link>
        </div>

        {!roster ? (
          <Sheet pad>
            <div className="row" style={{ gap: 8 }}>
              <Spinner />
              <span className="small muted">正在加载团队名录…</span>
            </div>
          </Sheet>
        ) : (
          <div className="stack-sm">
            <div className="set-sub">
              <Users size={13} style={{ verticalAlign: '-2px', marginRight: 5 }} />
              常驻核心成员（{roster.core.length}）
            </div>
            <Sheet>
              {roster.core.map((r) => (
                <RoleListRow key={r.key} role={r} onOpen={openPlaybook} />
              ))}
            </Sheet>

            {roster.shopkeepers.length > 0 && (
              <>
                <div className="set-sub" style={{ marginTop: 14 }}>
                  项目掌门人（{roster.shopkeepers.length}）
                </div>
                <Sheet>
                  {roster.shopkeepers.map((r) => (
                    <RoleListRow key={r.key} role={r} onOpen={openPlaybook} />
                  ))}
                </Sheet>
              </>
            )}

            {roster.areas.length > 0 && (
              <>
                <div className="set-sub" style={{ marginTop: 14 }}>
                  区域经理（{roster.areas.length}）
                </div>
                <Sheet>
                  {roster.areas.map((r) => (
                    <RoleListRow key={r.key} role={r} onOpen={openPlaybook} />
                  ))}
                </Sheet>
              </>
            )}
          </div>
        )}
      </section>
    </div>
  )
}
