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
