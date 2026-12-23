import { useState } from 'react'
import type { RoleBadgeData } from '../domain/team'
import { useShell } from '../store/shell'

export function RoleAvatar({ url, color }: { url?: string; color: string }) {
  const [failed, setFailed] = useState<string>()
  if (url && url !== failed) {
    return <img className="role-avatar" src={url} alt="" onError={() => setFailed(url)} />
  }
  return <span className="role-badge-dot" style={{ backgroundColor: color || '#2563eb' }} aria-hidden="true" />
}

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
      <RoleAvatar url={role.avatarUrl} color={role.color} />
      <span className="role-badge-name">{role.name}</span>
      {showTitle && (role.worldlineLabel || role.title) && <span className="role-badge-title">· {role.worldlineLabel || role.title}</span>}
    </button>
  )
}
