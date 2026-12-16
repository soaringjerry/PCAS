import { useEffect, useRef } from 'react'

/** Brings what a link pointed at into view, once. */
export function useArrive<T extends HTMLElement>(arrived: boolean) {
  const row = useRef<T>(null)
  useEffect(() => {
    if (arrived) row.current?.scrollIntoView({ block: 'center' })
  }, [arrived])
  return row
}
