import { useState, type ReactNode } from 'react'
import { Settings2 } from 'lucide-react'
import { SideSheet } from '../Overlay'
import { Button, Tag } from '../ui'

export interface DAppChannelCardProps {
  icon: ReactNode
  title: string
  statusLabel: string
  statusTone?: 'success' | 'info' | 'warning' | 'danger' | 'neutral'
  summary: ReactNode
  actionLabel?: string
  triggerAriaLabel?: string
  sheetTitle?: string
  extraActions?: ReactNode
  open?: boolean
  onOpenChange?: (open: boolean) => void
  children: ReactNode
}

/**
 * Clean 2-column DApp-style status card (matching /inputs external connectors)
 * whose configuration form opens in a dedicated right-hand SideSheet drawer
 * rather than expanding multi-screen inline accordions on the main page.
 */
export function DAppChannelCard({
  icon,
  title,
  statusLabel,
  statusTone = 'neutral',
  summary,
  actionLabel = '配置',
  triggerAriaLabel,
  sheetTitle,
  extraActions,
  open: controlledOpen,
  onOpenChange,
  children,
}: DAppChannelCardProps) {
  const [uncontrolledOpen, setUncontrolledOpen] = useState(false)
  const isOpen = controlledOpen ?? uncontrolledOpen
  const setOpen = (next: boolean) => {
    if (onOpenChange) onOpenChange(next)
    else setUncontrolledOpen(next)
  }

  return (
    <>
      <article className="in-channel-card mhub-dapp-card">
        <div className="in-channel-top">
          <span className="in-icon-badge" aria-hidden="true">
            {icon}
          </span>
          <div className="grow" style={{ minWidth: 0 }}>
            <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
              <h3 className="in-channel-name">{title}</h3>
              <Tag tone={statusTone}>{statusLabel}</Tag>
            </div>
            <p className="tiny muted in-channel-meta">{summary}</p>
          </div>
        </div>
        <div className="in-channel-actions">
          <Button
            type="button"
            size="sm"
            aria-label={triggerAriaLabel || `${title} · ${ typeof summary === 'string' ? summary : statusLabel }`}
            aria-haspopup="dialog"
            onClick={() => setOpen(true)}
          >
            <Settings2 size={12} /> {actionLabel}
          </Button>
          {extraActions}
        </div>
      </article>

      {isOpen && (
        <SideSheet title={sheetTitle || title} onClose={() => setOpen(false)}>
          <div className="stack">{children}</div>
        </SideSheet>
      )}
    </>
  )
}
