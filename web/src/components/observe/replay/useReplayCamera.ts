import { useLayoutEffect, useRef, useState, type PointerEvent } from 'react'
import type { Point } from './layoutReplay'

const initial = { x: 0, y: 0, zoom: 1 }

function scaleAt(camera: typeof initial, factor: number, point: Point) {
  const zoom = Math.min(2.4, Math.max(0.55, camera.zoom * factor))
  return {
    x: point.x - (point.x - camera.x) * zoom / camera.zoom,
    y: point.y - (point.y - camera.y) * zoom / camera.zoom,
    zoom,
  }
}

function coordinates(svg: SVGSVGElement, e: MouseEvent | PointerEvent) {
  return new DOMPoint(e.clientX, e.clientY).matrixTransform(svg.getScreenCTM()?.inverse())
}

export function useReplayCamera() {
  const svg = useRef<SVGSVGElement>(null)
  const [width, setWidth] = useState(1000)
  const [camera, setCamera] = useState(initial)
  const drag = useRef<{ pointer: number; start: Point; camera: typeof initial } | null>(null)

  useLayoutEffect(() => {
    const el = svg.current
    if (!el) return
    const observer = new ResizeObserver(() => {
      setWidth(el.parentElement!.offsetWidth)
      setCamera(initial)
    })
    observer.observe(el)
    const wheel = (event: WheelEvent) => {
      event.preventDefault()
      const point = coordinates(el, event)
      setCamera((c) => scaleAt(c, event.deltaY < 0 ? 1.13 : 1 / 1.13, point))
    }
    el.addEventListener('wheel', wheel, { passive: false })
    return () => {
      observer.disconnect()
      el.removeEventListener('wheel', wheel)
    }
  }, [])

  function zoom(factor: number) {
    const box = svg.current!.viewBox.baseVal
    setCamera((c) => scaleAt(c, factor, { x: box.width / 2, y: box.height / 2 }))
  }

  function onPointerDown(e: PointerEvent<SVGSVGElement>) {
    if (e.button !== 0 || !e.isPrimary || (e.target as Element).closest('[role="button"]')) return
    e.currentTarget.setPointerCapture(e.pointerId)
    drag.current = { pointer: e.pointerId, start: coordinates(e.currentTarget, e), camera }
  }
  function onPointerMove(e: PointerEvent<SVGSVGElement>) {
    const state = drag.current
    if (state?.pointer !== e.pointerId) return
    const point = coordinates(e.currentTarget, e)
    setCamera({
      ...state.camera,
      x: state.camera.x + point.x - state.start.x,
      y: state.camera.y + point.y - state.start.y,
    })
  }

  return {
    width, camera, zoom, reset: () => setCamera(initial),
    bindings: {
      ref: svg, onPointerDown, onPointerMove,
      onLostPointerCapture: () => { drag.current = null },
    },
  }
}
