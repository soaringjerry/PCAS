import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { Link, Navigate, NavLink, Outlet, useLocation } from 'react-router'
import { Activity, BookOpen, Eye, EyeOff, Search, Settings } from 'lucide-react'
import type { RosterResponse, Situation } from '../domain/team'
import { findThing, thingTitle } from '../domain/things'
import { canonicalize } from '../routes/canonical'
import { api as fetchApi } from '../store/api'
import { useStore } from '../store/context'
import { readPrivacyBlur, savePrivacyBlur, ShellContext, type ShellApi } from '../store/shell'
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

const titles: Record<string, string> = { '/library': '知识库', '/inputs': '外部接入', '/observe': '观察面板', '/settings': '设置' }
const isMac = /Mac|iPhone|iPad/.test(navigator.platform)

export function Shell() {
  const { state } = useStore()
  const { pathname, search, hash } = useLocation()
  // Keep drafts in a ref + debounced localStorage so typing in Secretary never triggers app-wide re-renders.
  const initial = useMemo(() => load(), [])
  const draftsRef = useRef<Record<string, string>>(initial.drafts)
  const [agentsMap, setAgentsMap] = useState<Record<string, string>>(initial.agents)
  const agentsRef = useRef<Record<string, string>>(initial.agents)
  const [palette, setPalette] = useState(false)
  const [playbookRole, setPlaybookRole] = useState<string | null>(null)
  const [situationOpen, setSituationOpen] = useState(false)
  const [importOpen, setImportOpen] = useState(false)
  const [roster, setRoster] = useState<RosterResponse | null>(null)
  const [situation, setSituation] = useState<Situation | null>(null)
  const [privacyBlur, setPrivacyBlur] = useState(readPrivacyBlur)
  const togglePrivacyBlur = useCallback(() => setPrivacyBlur((on) => !on), [])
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

  // Sheets and dialogs render outside .shell, so the page root carries the flag too.
  useEffect(() => {
    savePrivacyBlur(privacyBlur)
    if (privacyBlur) document.documentElement.dataset.privacyBlur = 'on'
    else delete document.documentElement.dataset.privacyBlur
    return () => { delete document.documentElement.dataset.privacyBlur }
  }, [privacyBlur])

  const persistNow = useCallback(() => {
    try {
      localStorage.setItem(KEY, JSON.stringify({ drafts: draftsRef.current, agents: agentsRef.current }))
    } catch {
      // Drafts are a convenience.
    }
  }, [])

  useLayoutEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        setPalette(true)
        return
      }
      if (e.altKey && !e.metaKey && !e.ctrlKey && e.code === 'KeyB') {
        e.preventDefault()
        setPrivacyBlur((on) => !on)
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

  const draft = useCallback((id: string) => draftsRef.current[id] ?? '', [])
  const setDraft = useCallback(
    (id: string, text: string) => {
      draftsRef.current = { ...draftsRef.current, [id]: text }
      persistNow()
    },
    [persistNow],
  )
  const prefill = useCallback(
    (key: string, text: string) => {
      draftsRef.current = { ...draftsRef.current, [key]: text }
      persistNow()
      prefillListeners.current.forEach((listener) => listener(key, text))
    },
    [persistNow],
  )
  const onPrefill = useCallback((listener: (key: string, text: string) => void) => {
    prefillListeners.current.add(listener)
    return () => void prefillListeners.current.delete(listener)
  }, [])
  const registerSlash = useCallback((handler: () => void) => {
    slashHandlers.current = [...slashHandlers.current, handler]
    return () => {
      slashHandlers.current = slashHandlers.current.filter((h) => h !== handler)
    }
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
      draft,
      setDraft,
      prefill,
      onPrefill,
      registerSlash,
      agentFor: (id) => state.agents.find((a) => a.id === agentsMap[id] && a.enabled)?.id ?? state.agents.find((a) => a.enabled && a.default)?.id ?? state.agents.find((a) => a.enabled && a.available && a.protocol !== 'siwc')?.id ?? 'manual',
      setAgentFor: (id, agentId) => {
        const next = { ...agentsRef.current, [id]: agentId }
        agentsRef.current = next
        setAgentsMap(next)
        persistNow()
      },
      privacyBlur,
      togglePrivacyBlur,
    }),
    [agentsMap, draft, onPrefill, persistNow, prefill, privacyBlur, refreshRoster, refreshSituation, registerSlash, roster, setDraft, situation, state.agents, togglePrivacyBlur],
  )
  const closePalette = useCallback(() => setPalette(false), [])

  const thingId = pathname.match(/^\/t\/(.+)$/)?.[1]
  const thing = thingId ? findThing(state, thingId) : undefined
  // The hall needs no title; everywhere else says where you are.
  const title = thing
    ? thingTitle(thing)
    : pathname.startsWith('/observe/trace')
      ? '执行解剖'
      : titles[pathname]
  const tab = ({ isActive }: { isActive: boolean }) => `bar-btn${isActive ? ' active' : ''}`
  const settingsActive = pathname.startsWith('/settings') || pathname.startsWith('/inputs')
  const canonicalTarget = canonicalize(pathname, search, hash)

  return (
    <ShellContext.Provider value={api}>
      <div className="shell" data-privacy-blur={privacyBlur ? 'on' : 'off'}>
        <header className="bar">
          <Link to="/" className="bar-mark" aria-label="回到大厅" aria-current={pathname === '/' ? 'page' : undefined}>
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
          <div className="bar-end">
            <nav className="bar-nav" aria-label="导航">
              <button type="button" className="bar-btn bar-search" aria-label="搜索" aria-keyshortcuts={isMac ? 'Meta+K' : 'Control+K'} onClick={() => setPalette(true)}>
                <Search size={16} />
                <span className="label">搜索</span>
                <kbd>{isMac ? '⌘K' : 'Ctrl K'}</kbd>
              </button>
              <NavLink to="/library" className={tab} aria-label="知识库">
                <BookOpen size={16} />
                <span className="label">知识库</span>
              </NavLink>
              <NavLink to="/observe" className={tab} aria-label="观察">
                <Activity size={16} />
                <span className="label">观察</span>
              </NavLink>
              <Link to="/settings" className={`bar-btn${settingsActive ? ' active' : ''}`} aria-label="设置" aria-current={settingsActive ? 'page' : undefined}>
                <Settings size={16} />
                <span className="label">设置</span>
              </Link>
            </nav>
            <button
              type="button"
              className={`bar-btn bar-blur${privacyBlur ? ' on' : ''}`}
              aria-label="防社死模糊"
              aria-pressed={privacyBlur}
              aria-keyshortcuts="Alt+B"
              title={privacyBlur ? '一键模糊防社死：已开（Alt+B 关闭）' : '一键模糊防社死（Alt+B）'}
              onClick={togglePrivacyBlur}
            >
              {privacyBlur ? <EyeOff size={16} /> : <Eye size={16} />}
            </button>
          </div>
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
          top={<span className="tiny muted">支持粘贴文字、ChatGPT / Claude / IM / 转录 / .eml / .ics，自动识别</span>}
          onClose={() => setImportOpen(false)}
        >
          <ImportCenterTab onDone={() => setImportOpen(false)} />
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
