import { useState } from 'react'
import { Lightbulb } from 'lucide-react'
import type { TaskDossier } from '../domain/team'
import { RoleBadge } from './RoleBadge'
import { SourceSheet } from './SourceSheet'

export function OriginLine({ dossier }: { dossier: TaskDossier | null }) {
  const [sourceOpen, setSourceOpen] = useState(false)
  if (!dossier) return null

  const originText = dossier.origin.turnQuestion || dossier.origin.excerpt || dossier.origin.summary
  const hasSource = Boolean(dossier.origin.sourceId)

  return (
    <div className="origin-line" role="region" aria-label="来源与工作区">
      <Lightbulb size={13} className="origin-line-icon" aria-hidden="true" />
      <span className="origin-line-copy">
        {hasSource ? (
          <button type="button" className="origin-source-btn" onClick={() => setSourceOpen(true)}>
            {originText}
          </button>
        ) : (
          <span>{originText}</span>
        )}
      </span>
      <span className="origin-line-end">
        {dossier.shopkeeper && <RoleBadge role={dossier.shopkeeper} compact />}
      </span>
      {sourceOpen && dossier.origin.sourceId && (
        <SourceSheet id={dossier.origin.sourceId} onClose={() => setSourceOpen(false)} />
      )}
    </div>
  )
}
