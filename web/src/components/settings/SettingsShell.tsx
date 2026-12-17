import type { ReactNode } from 'react'
import { Link } from 'react-router'
import { Cpu, Database, Radio, SlidersHorizontal, Palette, NotebookPen } from 'lucide-react'
import { spentToday } from '../../domain/lines'
import { useStore } from '../../store/context'
import '../../styles/settings.css'

export type SettingsGroupKey = 'general' | 'team' | 'self' | 'models' | 'inputs' | 'data'

interface NavItem {
  key: SettingsGroupKey
  label: string
  to: string
  icon: ReactNode
  warn?: boolean
}

/**
 * Shared grouped layout for /settings and /inputs:
 * desktop left navigation rail + single-column content area;
 * mobile wraps cleanly into compact pills with zero sideways overflow.
 */
export function SettingsShell({
  active,
  title = '设置',
  subtitle,
  headerAside,
  warnGeneral = false,
  children,
}: {
  active: SettingsGroupKey
  title?: string
  subtitle?: string
  headerAside?: ReactNode
  warnGeneral?: boolean
  children: ReactNode
}) {
  const { state } = useStore()
  const s = state.settings
  const usableModels = state.agents.filter((a) => a.enabled && a.available && a.channel !== 'manual').length
  const spent = spentToday(state)
  const warnModels = usableModels === 0 || (s.dailyBudget > 0 && spent >= s.dailyBudget)

  const items: NavItem[] = [
    { key: 'general', label: '通用', to: '/settings', icon: <SlidersHorizontal size={15} />, warn: warnGeneral },
    { key: 'team', label: '皮肤与世界线', to: '/settings?tab=team', icon: <Palette size={15} /> },
    { key: 'self', label: '自我意识', to: '/settings?tab=self', icon: <NotebookPen size={15} /> },
    { key: 'models', label: '模型与预算', to: '/settings?tab=models', icon: <Cpu size={15} />, warn: warnModels },
    { key: 'inputs', label: '接入', to: '/inputs', icon: <Radio size={15} /> },
    { key: 'data', label: '数据', to: '/settings?tab=data', icon: <Database size={15} /> },
  ]

  return (
    <div className="page settings settings-wide">
      <div className="page-head">
        <div>
          <h1>{title}</h1>
          {subtitle && <p>{subtitle}</p>}
        </div>
        {headerAside}
      </div>

      <div className="set-layout">
        <nav className="set-sidebar" aria-label="设置分组">
          {items.map((item) => {
            const isCurrent = active === item.key
            return (
              <Link
                key={item.key}
                to={item.to}
                className={`set-side-link${isCurrent ? ' active' : ''}`}
                aria-current={isCurrent ? 'page' : undefined}
              >
                {item.icon}
                <span className="set-side-label">{item.label}</span>
                {item.warn && <span className="set-side-dot" aria-label="需要关注" />}
              </Link>
            )
          })}
        </nav>

        <div className="set-content">{children}</div>
      </div>
    </div>
  )
}
