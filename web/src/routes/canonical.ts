/**
 * Centralized legacy URL -> canonical URL normalization table.
 *
 * Every redirect preserves unrelated query parameters and hash fragments so
 * backend-hardcoded deep links (OAuth callbacks, Telegram links, role
 * workspace routes, notifications) and user bookmarks never break.
 */

export interface CanonicalRule {
  /** Where this legacy URL originates (backend Go code or historical frontend). */
  source: string
  path: string
  match: (params: URLSearchParams) => boolean
  rewrite: (params: URLSearchParams) => { path: string; params: URLSearchParams }
}

function cloneParams(params: URLSearchParams): URLSearchParams {
  return new URLSearchParams(params.toString())
}

export const CANONICAL_RULES: CanonicalRule[] = [
  {
    source: 'frontend legacy /inputs?tab=models',
    path: '/inputs',
    match: (p) => p.get('tab') === 'models',
    rewrite: (p) => {
      const next = cloneParams(p)
      next.set('tab', 'models')
      return { path: '/settings', params: next }
    },
  },
  {
    source: 'frontend legacy /library?tab=memory',
    path: '/library',
    match: (p) => p.get('tab') === 'memory',
    rewrite: (p) => {
      const next = cloneParams(p)
      next.delete('tab')
      return { path: '/library', params: next }
    },
  },
  {
    source: 'backend roles.go:224,639 + legacy top bar /library?tab=graph',
    path: '/library',
    match: (p) => p.get('tab') === 'graph',
    rewrite: (p) => {
      const next = cloneParams(p)
      next.set('tab', 'repo')
      next.set('view', 'graph')
      return { path: '/library', params: next }
    },
  },
  {
    source: 'frontend legacy /library?tab=training',
    path: '/library',
    match: (p) => p.get('tab') === 'training',
    rewrite: (p) => {
      const next = cloneParams(p)
      next.set('tab', 'data')
      return { path: '/settings', params: next }
    },
  },
  {
    source: 'backend google_oauth.go:221-254 OAuth callback /inputs?tab=connectors',
    path: '/inputs',
    match: (p) => p.get('tab') === 'connectors',
    rewrite: (p) => {
      const next = cloneParams(p)
      next.delete('tab')
      return { path: '/inputs', params: next }
    },
  },
  {
    source: 'frontend legacy /inputs?tab=import',
    path: '/inputs',
    match: (p) => p.get('tab') === 'import',
    rewrite: (p) => {
      const next = cloneParams(p)
      next.delete('tab')
      next.set('panel', 'import')
      return { path: '/inputs', params: next }
    },
  },
  {
    source: 'backend roles.go:280 /inputs?tab=sensors',
    path: '/inputs',
    match: (p) => p.get('tab') === 'sensors',
    rewrite: (p) => {
      const next = cloneParams(p)
      next.delete('tab')
      next.set('panel', 'sensors')
      return { path: '/inputs', params: next }
    },
  },
  {
    source: 'frontend legacy /inputs?tab=calendar',
    path: '/inputs',
    match: (p) => p.get('tab') === 'calendar',
    rewrite: (p) => {
      const next = cloneParams(p)
      next.delete('tab')
      next.set('panel', 'calendar')
      return { path: '/inputs', params: next }
    },
  },
  {
    source: 'backend roles.go:308 + legacy /observe?tab=orders',
    path: '/observe',
    match: (p) => p.get('tab') === 'orders',
    rewrite: (p) => {
      const next = cloneParams(p)
      next.delete('tab')
      next.set('view', 'orders')
      return { path: '/observe', params: next }
    },
  },
  {
    source: 'frontend legacy /observe?tab=tidy',
    path: '/observe',
    match: (p) => p.get('tab') === 'tidy',
    rewrite: (p) => {
      const next = cloneParams(p)
      next.delete('tab')
      next.set('view', 'tidy')
      return { path: '/observe', params: next }
    },
  },
  {
    source: 'frontend legacy /observe?tab=activity',
    path: '/observe',
    match: (p) => p.get('tab') === 'activity',
    rewrite: (p) => {
      const next = cloneParams(p)
      next.delete('tab')
      return { path: '/observe', params: next }
    },
  },
  {
    source: 'frontend legacy /settings?tab=all',
    path: '/settings',
    match: (p) => p.get('tab') === 'all',
    rewrite: (p) => {
      const next = cloneParams(p)
      next.delete('tab')
      return { path: '/settings', params: next }
    },
  },
]

/**
 * Returns the canonical URL string (pathname + search + hash) when the current
 * location matches a legacy pattern, or null if it is already canonical.
 */
export function canonicalize(pathname: string, search: string, hash = ''): string | null {
  const params = new URLSearchParams(search)
  for (const rule of CANONICAL_RULES) {
    if (rule.path !== pathname) continue
    if (!rule.match(params)) continue
    const { path: nextPath, params: nextParams } = rule.rewrite(params)
    const qs = nextParams.toString()
    const candidate = `${nextPath}${qs ? `?${qs}` : ''}${hash}`
    const current = `${pathname}${search}${hash}`
    return candidate === current ? null : candidate
  }
  return null
}
