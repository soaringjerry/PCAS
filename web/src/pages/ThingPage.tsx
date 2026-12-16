import { Link, useParams, useSearchParams } from 'react-router'
import { ArrowRight, BookOpen, Sparkles } from 'lucide-react'
import { DossierSheet } from '../components/DossierSheet'
import { PlanTimeline } from '../components/PlanTimeline'
import { Secretary } from '../components/Secretary'
import { StatusBlock } from '../components/StatusBlock'
import { StudioFiles } from '../components/StudioFiles'
import type { RoleBadgeData } from '../domain/team'
import { findThing, type Thing } from '../domain/things'
import { useStore } from '../store/context'
import { useItemDossier } from '../store/dossier'
import { useShell } from '../store/shell'
import { NotFound } from './NotFound'
import { Header } from './ThingHeader'
import { IdeaBanner, Checklist, ProjectItems } from './ThingItems'
import { Docs } from './ThingDocuments'
import { Activity } from './ThingActivity'
import '../styles/thing.css'

// A thing page keeps the title, notes and facts at the top, its working
// sections down the main column, instant property controls & files in a right
// workspace rail on desktop, and the secretary pinned at the bottom.

/* ---------- Right Workspace Rail: Quick Delegation & Project Assets ---------- */

function ThingRail({ thing }: { thing: Thing }) {
  const { prefill } = useShell()
  const quickActions =
    thing.kind === 'project'
      ? [
          { label: '梳理下一步行动', fill: '结合目前进展，帮我梳理这个项目的下一步行动。' },
          { label: '拆出具体子待办', fill: '把下一步拆成几件具体的待办放进项目里。' },
          { label: '查相关记忆与约束', fill: '关于这个项目，系统里目前记住了哪些关键背景和约束？' },
        ]
      : thing.kind === 'task'
        ? [
            { label: '拆成可执行步骤', fill: '把这件事拆成几个可执行的小步骤。' },
            { label: '找相关背景记忆', fill: '查一下之前关于这件事说过什么背景或要求。' },
            { label: '起草一份方案草稿', fill: '结合已知背景，帮我起草这件事的执行方案或草稿。' },
          ]
        : [
            { label: '评估可行性与优先级', fill: '结合我现在的精力与项目，帮我评估这个想法值不值得现在推进。' },
            { label: '规划第一步怎么做', fill: '如果现在开始做这个想法，第一步应该做什么？' },
          ]

  return (
    <aside className="thing-rail">
      <div className="rail-card" role="group" aria-label="快捷交办">
        <div className="rail-card-head">
          <span className="rail-card-title">
            <Sparkles size={13} aria-hidden />
            {thing.kind === 'project' ? '让掌门人帮忙' : '让秘书帮忙'}
          </span>
          <span className="thing-kbd-tip">
            按 <kbd>/</kbd> 对话
          </span>
        </div>
        <div className="rail-ai-list">
          {quickActions.map((act) => (
            <button key={act.label} type="button" className="rail-ai-btn" onClick={() => prefill(thing.id, act.fill)}>
              <span>{act.label}</span>
              <ArrowRight size={13} aria-hidden />
            </button>
          ))}
        </div>
        {thing.kind === 'project' && (
          <Link className="rail-link-btn" to={`/library?q=${encodeURIComponent(thing.item.name)}`}>
            <BookOpen size={14} aria-hidden />
            <span>在资料库查相关记忆</span>
            <ArrowRight size={13} aria-hidden />
          </Link>
        )}
      </div>

      {thing.kind === 'project' && <StudioFiles itemId={thing.id} />}
    </aside>
  )
}

export function ThingPage() {
  const { id = '' } = useParams()
  const [params, setParams] = useSearchParams()
  const { state } = useStore()
  const { roster } = useShell()
  const thing = findThing(state, id)
  const { dossier, refresh } = useItemDossier(id)
  if (!thing) return <NotFound />

  const dossierOpen = params.get('panel') === 'dossier'
  const openDossier = () => {
    void refresh()
    setParams(
      (cur) => {
        const next = new URLSearchParams(cur)
        next.set('panel', 'dossier')
        return next
      },
      { replace: true },
    )
  }
  const closeDossier = () => {
    setParams(
      (cur) => {
        const next = new URLSearchParams(cur)
        next.delete('panel')
        return next
      },
      { replace: true },
    )
  }

  const speaker: RoleBadgeData | undefined =
    thing.kind === 'project' && dossier?.shopkeeper
      ? dossier.shopkeeper
      : roster?.frontDoor
        ? {
            key: roster.frontDoor.key,
            name: roster.frontDoor.name,
            title: roster.frontDoor.title,
            color: roster.frontDoor.badgeColor,
          }
        : undefined

  return (
    <div className="doc-page thing-page" key={thing.id}>
      <Header thing={thing} dossier={dossier} onOpenDossier={openDossier} />
      {thing.kind === 'project' && <StatusBlock projectId={thing.id} />}
      {thing.kind === 'project' && <PlanTimeline projectId={thing.id} />}
      {thing.kind === 'idea' && <IdeaBanner thing={thing} />}
      {thing.kind === 'task' && <Checklist task={thing.item} />}
      {thing.kind === 'project' && <ProjectItems projectId={thing.id} />}
      <Docs thing={thing} />
      <Activity thing={thing} />
      <ThingRail thing={thing} />
      <Secretary thingId={thing.id} variant="latest" speaker={speaker} />
      {dossierOpen && dossier && (
        <DossierSheet
          dossier={dossier}
          isProject={thing.kind === 'project'}
          onUndone={() => void refresh()}
          onClose={closeDossier}
        />
      )}
    </div>
  )
}
