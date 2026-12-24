import { useCallback, useEffect, useLayoutEffect, useRef, useState, type PointerEvent } from 'react'
import type { PositionedNode } from './types'

type Point = { x: number; y: number }
type Camera = { zoom: number; offset: Point }
const center: Camera = { zoom: 1, offset: { x: 0, y: 0 } }

function magnify(current: Camera, factor: number, cursor: Point): Camera {
  const zoom = Math.min(4, Math.max(.45, current.zoom * factor))
  const ratio = zoom / current.zoom
  return { zoom, offset: {
    x: cursor.x - (cursor.x - current.offset.x) * ratio,
    y: cursor.y - (cursor.y - current.offset.y) * ratio,
  } }
}

export function useMapCamera() {
  const plotRef = useRef<HTMLDivElement>(null)
  const [size, setSize] = useState({ width: 960, height: 540 })
  const [camera, setCamera] = useState(center)
  const [dragOverrides, setDragOverrides] = useState<Record<string, Point>>({})
  const drag = useRef<{ pointer: number; start: Point; offset: Point; key?: string; moved: boolean } | null>(null)

  useLayoutEffect(() => {
    const plot = plotRef.current
    if (!plot) return
    const observer = new ResizeObserver(([entry]) => {
      const { width, height } = entry.contentRect
      if (width && height) {
        setSize({ width, height })
        setCamera(center)
        setDragOverrides({})
      }
    })
    observer.observe(plot)
    return () => observer.disconnect()
  }, [])

  useEffect(() => {
    const plot = plotRef.current
    if (!plot) return
    function wheel(e: WheelEvent) {
      e.preventDefault()
      const bounds = plot!.getBoundingClientRect()
      const cursor = { x: e.clientX - bounds.left - bounds.width / 2, y: e.clientY - bounds.top - bounds.height / 2 }
      const delta = e.deltaMode ? e.deltaY * 18 : e.deltaY
      setCamera(prev => magnify(prev, Math.exp(-Math.max(-180, Math.min(180, delta)) * .0018), cursor))
    }
    plot.addEventListener('wheel', wheel, { passive: false })
    return () => plot.removeEventListener('wheel', wheel)
  }, [])

  const onNodePointerDown = useCallback((event: PointerEvent<SVGGElement>, n: PositionedNode) => {
    event.stopPropagation()
    if (!event.isPrimary || event.button !== 0) return
    event.currentTarget.ownerSVGElement?.setPointerCapture(event.pointerId)
    drag.current = {
      pointer: event.pointerId, key: n.key, start: { x: event.clientX, y: event.clientY },
      offset: { x: n.x, y: n.y }, moved: false,
    }
  }, [])

  const onCanvasPointerDown = (event: PointerEvent<SVGSVGElement>) => {
    if (!event.isPrimary || event.button !== 0 || (event.target as Element).closest('.gkg-node,.gkg-edge-hit,.gkg-edge-pill-g')) return
    event.currentTarget.setPointerCapture(event.pointerId)
    drag.current = {
      pointer: event.pointerId, start: { x: event.clientX, y: event.clientY }, offset: camera.offset, moved: false,
    }
  }

  const onPointerMove = (event: PointerEvent<SVGSVGElement>) => {
    const state = drag.current
    if (!state || state.pointer !== event.pointerId) return
    const dx = event.clientX - state.start.x
    const dy = event.clientY - state.start.y
    if (!state.moved && Math.hypot(dx, dy) < 4) return
    state.moved = true
    if (state.key) {
      const key = state.key
      const point = { x: state.offset.x + dx / camera.zoom, y: state.offset.y + dy / camera.zoom }
      setDragOverrides(prev => ({ ...prev, [key]: point }))
    } else {
      setCamera(prev => ({ ...prev, offset: { x: state.offset.x + dx, y: state.offset.y + dy } }))
    }
  }

  const finishPointer = (event: PointerEvent<SVGSVGElement>) => {
    const state = drag.current
    if (!state || state.pointer !== event.pointerId) return
    drag.current = null
    if (event.currentTarget.hasPointerCapture(event.pointerId)) event.currentTarget.releasePointerCapture(event.pointerId)
    if (state.moved || event.type === 'pointercancel') return
    return state.key ?? ''
  }

  const resetCamera = useCallback(() => { setCamera(center); setDragOverrides({}) }, [])
  const zoomBy = (factor: number) => setCamera(prev => magnify(prev, factor, { x: 0, y: 0 }))
  const nudge = (x: number, y: number) => setCamera(prev => ({ ...prev, offset: { x: prev.offset.x + x, y: prev.offset.y + y } }))
  return {
    plotRef, size, zoom: camera.zoom, offset: camera.offset, zoomBy, nudge, resetCamera,
    dragOverrides, setDragOverrides, onNodePointerDown, onCanvasPointerDown, onPointerMove, finishPointer,
  }
}
