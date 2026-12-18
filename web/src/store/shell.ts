import { createContext, useContext } from 'react'
import type { RosterResponse, Situation } from '../domain/team'

export interface ShellApi {
  openPalette: () => void
  openPlaybook: (roleKey?: string) => void
  openSituation: () => void
  openImport: () => void
  roster: RosterResponse | null
  situation: Situation | null
  refreshRoster: () => Promise<void>
  refreshSituation: () => Promise<void>
  /** Unsent instruction per thing, so leaving and coming back keeps it. */
  draft: (thingId: string) => string
  setDraft: (thingId: string, text: string) => void
  /** Puts text into that secretary's draft and focuses its input. */
  prefill: (key: string, text: string) => void
  /** Secretary inputs listen here to take focus after a prefill of their key. */
  onPrefill: (listener: (key: string, text: string) => void) => () => void
  /** Registers the current page's handler for the "/" shortcut; last registered wins. */
  registerSlash: (handler: () => void) => () => void
  agentFor: (thingId: string) => string
  setAgentFor: (thingId: string, agentId: string) => void
  /** Anti-shoulder-surfing blur over sensitive text; Alt+B toggles it. */
  privacyBlur: boolean
  togglePrivacyBlur: () => void
}

export const PRIVACY_BLUR_KEY = 'pcas.privacyBlur'

export function readPrivacyBlur(): boolean {
  try {
    return localStorage.getItem(PRIVACY_BLUR_KEY) === 'on'
  } catch {
    return false
  }
}

export function savePrivacyBlur(on: boolean) {
  try {
    localStorage.setItem(PRIVACY_BLUR_KEY, on ? 'on' : 'off')
  } catch {
    // The blur still applies for this visit.
  }
}

export const ShellContext = createContext<ShellApi | null>(null)

export function useShell(): ShellApi {
  const api = useContext(ShellContext)
  if (!api) throw new Error('useShell must be used inside Shell')
  return api
}
