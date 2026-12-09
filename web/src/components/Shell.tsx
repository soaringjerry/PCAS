import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link, Navigate, NavLink, Outlet, useLocation } from 'react-router'
import { Activity, BookOpen, Radio, Search, Settings, Users } from 'lucide-react'
import type { RosterResponse, Situation } from '../domain/team'
import { findThing, thingTitle } from '../domain/things'
import { canonicalize } from '../routes/canonical'
import { api as fetchApi } from '../store/api'
import { useStore } from '../store/context'
import { ShellContext, type ShellApi } from '../store/shell'
import type { ToastOptions } from '../store/toast'
import { CommandPalette } from './CommandPalette'
import { ImportCenterTab } from './inputs/ImportCenterTab'
import { SideSheet } from './Overlay'
import { RolePlaybookSheet } from './RolePlaybookSheet'
import { SituationSheet } from './SituationSheet'

const KEY = 'pcas.shell'

interface Persisted {
  drafts: Record<string, string>
  agents: Record<string, string>
}

function load(): Persisted {
  try {
    const raw = localStorage.getItem(KEY)
    if (raw) return { drafts: {}, agents: {}, ...(JSON.parse(raw) as Partial<Persisted>) }
  } catch {
    // Defaults are fine.
  }
  return { drafts: {}, agents: {} }
}

const titles: Record<string, string> = { '/library': '知识库', '/inputs': '接入中心', '/observe': '观察面板', '/settings': '设置' }
const isMac = /Mac|iPhone|iPad/.test(navigator.platform)

export function Shell() {
  const { state } = useStore()
  const { pathname, search, hash } = useLocation()
  // Keep drafts in a ref + debounced localStorage so typing in Secretary never triggers app-wide re-renders.
  const initial = useMemo(() => load(), [])
  const draftsRef = useRef<Record<string, string>>(initial.drafts)
  const [agentsMap, setAgentsMap] = useState<Record<string, string>>(initial.agents)
  const agentsRef = useRef<Record<string, string>>(initial.agents)
  const persistTimer = useRef<number | undefined>(undefined)
  const [palette, setPalette] = useState(false)
  const [playbookRole, setPlaybookRole] = useState<string | null>(null)
  const [situationOpen, setSituationOpen] = useState(false)
  const [importOpen, setImportOpen] = useState(false)
  const [roster, setRoster] = useState<RosterResponse | null>(null)
  const [situation, setSituation] = useState<Situation | null>(null)
  const prefillListeners = useRef(new Set<(key: string, text: string) => void>())
  const slashHandlers = useRef<Array<() => void>>([])

  const refreshRoster = useCallback(async () => {
    try {
      const next = await fetchApi<RosterResponse>('/v1/workspace/roles')
      if (next?.frontDoor?.key && Array.isArray(next.core)) setRoster(next)
    } catch {
      // Optional enrichment; keep UI resilient when offline or unauthenticated.
    }
  }, [])

  const refreshSituation = useCallback(async () => {
    try {
      const next = await fetchApi<Situation>('/v1/workspace/situation')
      if (next?.who && next?.where && next?.what && next?.cache) setSituation(next)
    } catch {
      // Optional enrichment.
    }
  }, [])

  useEffect(() => {
    let alive = true
    fetchApi<RosterResponse>('/v1/workspace/roles')
      .then((next) => {
        if (alive && next?.frontDoor?.key && Array.isArray(next.core)) setRoster(next)
      })
      .catch(() => {})
    fetchApi<Situation>('/v1/workspace/situation')
      .then((next) => {
        if (alive && next?.who && next?.where && next?.what && next?.cache) setSituation(next)
      })
      .catch(() => {})
    return () => {
      alive = false
    }
  }, [])

  const schedulePersist = useCallback(() => {
    window.clearTimeout(persistTimer.current)
    persistTimer.current = window.setTimeout(() => {
      try {
        localStorage.setItem(KEY, JSON.stringify({ drafts: draftsRef.current, agents: agentsRef.current }))
      } catch {
        // Drafts are a convenience.
      }
    }, 300)
  }, [])

  useEffect(() => () => window.clearTimeout(persistTimer.current), [])

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        setPalette(true)
        return
      }
      if (e.key !== '/' || e.metaKey || e.ctrlKey || e.altKey || e.isComposing) return
      const el = e.target as HTMLElement | null
      const typing = !el || ['INPUT', 'TEXTAREA', 'SELECT'].includes(el.tagName) || el.isContentEditable
      if (typing) return
      // Never leak "/" through an open modal dialog or side sheet.
      if (document.querySelector('[aria-modal="true"]')) return
      e.preventDefault()
      const topHandler = slashHandlers.current[slashHandlers.current.length - 1]
      if (topHandler) topHandler()
      else setPalette(true)
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])

  const api = useMemo<ShellApi>(
    () => ({
      openPalette: () => setPalette(true),
      openPlaybook: (roleKey?: string) => {
        setPlaybookRole(roleKey || 'secretary')
        void refreshRoster()
      },
      openSituation: () => {
        setSituationOpen(true)
        void refreshSituation()
      },
      openImport: () => setImportOpen(true),
      roster,
      situation,
      refreshRoster,
      refreshSituation,
      draft: (id) => draftsRef.current[id] ?? '',
      setDraft: (id, text) => {
        draftsRef.current = { ...draftsRef.current, [id]: text }
        schedulePersist()
      },
      prefill: (key, text) => {
        draftsRef.current = { ...draftsRef.current, [key]: text }
        schedulePersist()
        prefillListeners.current.forEach((listener) => listener(key, text))
      },
      onPrefill: (listener) => {
        prefillListeners.current.add(listener)
        return () => void prefillListeners.current.delete(listener)
      },
      registerSlash: (handler) => {
        slashHandlers.current = [...slashHandlers.current, handler]
        return () => {
          slashHandlers.current = slashHandlers.current.filter((h) => h !== handler)
        }
      },
      agentFor: (id) => state.agents.find((a) => a.id === agentsMap[id] && a.enabled)?.id ?? state.agents.find((a) => a.enabled && a.default)?.id ?? state.agents.find((a) => a.enabled && a.available && a.protocol !== 'siwc')?.id ?? 'manual',
      setAgentFor: (id, agentId) => {
        const next = { ...agentsRef.current, [id]: agentId }
        agentsRef.current = next
        setAgentsMap(next)
        schedulePersist()
      },
    }),
    [agentsMap, refreshRoster, refreshSituation, roster, schedulePersist, situation, state.agents],
  )
  const closePalette = useCallback(() => setPalette(false), [])

  const thingId = pathname.match(/^\/t\/(.+)$/)?.[1]
  const thing = thingId ? findThing(state, thingId) : undefined
  // The hall needs no title; everywhere else says where you are.
  const title = thing ? thingTitle(thing) : titles[pathname]
  const tab = ({ isActive }: { isActive: boolean }) => `bar-btn${isActive ? ' active' : ''}`
  const canonicalTarget = canonicalize(pathname, search, hash)

  return (
    <ShellContext.Provider value={api}>
      <div className="shell">
        <header className="bar">
          <Link to="/" className="bar-mark" aria-label="回到大厅">
            <img src="/favicon.svg" alt="" width={22} height={22} />
            PCAS
          </Link>
          {title && (
            <>
              <span className="bar-sep" aria-hidden="true">
                /
              </span>
              <span className="bar-title">{title}</span>
            </>
          )}
          <nav className="bar-end" aria-label="导航">
            <button type="button" className="bar-btn bar-search" aria-label="搜索" aria-keyshortcuts={isMac ? 'Meta+K' : 'Control+K'} onClick={() => setPalette(true)}>
              <Search size={16} />
              <span className="label">搜索</span>
              <kbd>{isMac ? '⌘K' : 'Ctrl K'}</kbd>
            </button>
            <button type="button" className="bar-btn" aria-label="团队与说明书" onClick={() => setPlaybookRole('secretary')}>
              <Users size={16} />
              <span className="label">团队</span>
            </button>
            <NavLink to="/library?tab=graph" className={tab} aria-label="知识库">
              <BookOpen size={16} />
              <span className="label">知识库</span>
            </NavLink>
            <NavLink to="/inputs" className={tab} aria-label="接入">
              <Radio size={16} />
              <span className="label">接入</span>
            </NavLink>
            <NavLink to="/observe" className={tab} aria-label="观察">
              <Activity size={16} />
              <span className="label">观察</span>
            </NavLink>
            <NavLink to="/settings" className={tab} aria-label="设置">
              <Settings size={16} />
              <span className="label">设置</span>
            </NavLink>
          </nav>
        </header>
        <main className="main">
          {canonicalTarget ? <Navigate to={canonicalTarget} replace /> : <Outlet />}
        </main>
      </div>
      {palette && <CommandPalette onClose={closePalette} />}
      {playbookRole !== null && <RolePlaybookSheet key={playbookRole} initialRoleKey={playbookRole} onClose={() => setPlaybookRole(null)} />}
      {situationOpen && <SituationSheet onClose={() => setSituationOpen(false)} />}
      {importOpen && (
        <SideSheet
          title="导入文件与归档"
          top={<span className="tiny muted">支持 ChatGPT / Claude / IM / 转录 / .eml / .ics，自动识别</span>}
          onClose={() => setImportOpen(false)}
        >
          <ImportCenterTab />
        </SideSheet>
      )}
    </ShellContext.Provider>
  )
}

export interface ToastEntry extends ToastOptions {
  text: string
  key: number
}

/** A one-line note at the bottom. With 【撤销】 it stays 8 seconds, and pointing at it pauses the clock. */
export function Toast({ toast, onClose }: { toast: ToastEntry; onClose: () => void }) {
  const [paused, setPaused] = useState(false)
  const left = useRef(toast.undo ? 8000 : 2800)
  useEffect(() => {
    if (paused) return
    const started = Date.now()
    const t = window.setTimeout(onClose, left.current)
    return () => {
      window.clearTimeout(t)
      left.current -= Date.now() - started
    }
  }, [paused, onClose])

  return (
    <div className="toast" role="status" onMouseEnter={() => setPaused(true)} onMouseLeave={() => setPaused(false)} onFocus={() => setPaused(true)} onBlur={() => setPaused(false)}>
      {toast.text}
      {toast.link && (
        <Link to={toast.link.to} onClick={onClose}>
          {toast.link.label}
        </Link>
      )}
      {toast.undo && (
        <button
          type="button"
          onClick={() => {
            onClose()
            void toast.undo?.()
          }}
        >
          撤销
        </button>
      )}
    </div>
  )
}
