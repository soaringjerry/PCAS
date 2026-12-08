import type { RoleBadgeData } from '../domain/team'
import { useShell } from '../store/shell'

/** Clickable named role badge — opens that AI's 《岗位说明书》 playbook drawer. */
export function RoleBadge({
  role,
  compact,
  showTitle = false,
}: {
  role: RoleBadgeData
  compact?: boolean
  showTitle?: boolean
}) {
  const { openPlaybook } = useShell()
  return (
    <button
      type="button"
      className={`role-badge${compact ? ' compact' : ''}`}
      title={`查看「${role.name} · ${role.title}」的岗位说明书与规则`}
      onClick={(e) => {
        e.stopPropagation()
        openPlaybook(role.key)
      }}
    >
      <span className="role-badge-dot" style={{ backgroundColor: role.color || '#2563eb' }} aria-hidden="true" />
      <span className="role-badge-name">{role.name}</span>
      {showTitle && role.title && <span className="role-badge-title">· {role.title}</span>}
    </button>
  )
}
