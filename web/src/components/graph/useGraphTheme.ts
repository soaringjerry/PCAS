import { useState, useSyncExternalStore } from 'react'

const systemDark = '(prefers-color-scheme: dark)'

function readDarkMode() {
  const mode = document.documentElement.dataset.theme
  return mode === 'dark' || (mode !== 'light' && window.matchMedia(systemDark).matches)
}

function subscribe(notify: () => void) {
  const observer = new MutationObserver(notify)
  observer.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] })
  const preference = window.matchMedia(systemDark)
  preference.addEventListener('change', notify)
  return () => {
    observer.disconnect()
    preference.removeEventListener('change', notify)
  }
}

/** Follow PCAS, with a local override until the graph is switched back or closed. */
export function useGraphTheme() {
  const workspaceDark = useSyncExternalStore(subscribe, readDarkMode)
  const [override, setOverride] = useState<boolean | null>(null)
  const dark = override ?? workspaceDark
  return {
    dark,
    toggle: () => setOverride(dark === workspaceDark ? !dark : null),
  }
}
