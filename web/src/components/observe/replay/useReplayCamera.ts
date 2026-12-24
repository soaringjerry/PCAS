import { useCallback, useLayoutEffect, useRef, useState, type PointerEvent } from 'react'
import type { Point } from './layoutReplay'

const initial = { x: 0, y: 0, zoom: 1 }

function scaleAt(camera: typeof initial, factor: number, point: Point) {
  const zoom = Math.min(24, Math.max(0.55, camera.zoom * factor))
  return {
    x: point.x - ((point.x - camera.x) * zoom) / camera.zoom,
    y: point.y - ((point.y - camera.y) * zoom) / camera.zoom,
    zoom,
  }
}

function coordinates(svg: SVGSVGElement, e: MouseEvent | PointerEvent) {
  return new DOMPoint(e.clientX, e.clientY).matrixTransform(svg.getScreenCTM()?.inverse())
}

export function useReplayCamera() {
  const svg = useRef<SVGSVGElement>(null)
  const [{ width, height }, resize] = useState({ width: 1120, height: 510 })
  const [camera, setCamera] = useState(initial)
  const drag = useRef<{ pointer: number; start: Point; camera: typeof initial } | null>(null)

  useLayoutEffect(() => {
    const el = svg.current
    if (!el) return
    const parent = el.parentElement
    const observer = new ResizeObserver(() => {
      const h = parent?.clientHeight || el.clientHeight
      const width = parent?.clientWidth || el.clientWidth
      if (width && h) resize({ width, height: h })
      setCamera(initial)
    })
    observer.observe(el)
    if (parent) observer.observe(parent)
    const wheel = (event: WheelEvent) => {
      if (el.clientWidth < 600 && !event.ctrlKey) return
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

  const zoom = useCallback((factor: number) => {
    const el = svg.current
    if (!el) return
    const box = el.viewBox.baseVal
    setCamera((c) =>
      scaleAt(c, factor, {
        x: box.width / 2,
        y: (el.parentElement?.scrollTop ?? 0) + (el.parentElement?.clientHeight ?? box.height) / 2,
      }),
    )
  }, [])

  const pan = useCallback((dx: number, dy: number) => {
    setCamera((c) => ({ ...c, x: c.x + dx, y: c.y + dy }))
  }, [])

  const center = useCallback((p: Point, scale: number) => {
    const el = svg.current
    const viewport = el?.parentElement
    if (!el || !viewport) return
    const w = el.viewBox.baseVal.width,
      h = viewport.clientHeight
    viewport.scrollTo({ top: Math.max(0, Math.min(el.clientHeight - h, p.y - h / 2)), behavior: 'instant' })
    const zoom = Math.min(24, Math.max(scale, 1))
    setCamera({ zoom, x: w * 0.5 - p.x * zoom, y: viewport.scrollTop + h * 0.5 - p.y * zoom })
  }, [])
  const reset = useCallback(() => {
    setCamera(initial)
  }, [])

  function onPointerDown(e: PointerEvent<SVGSVGElement>) {
    if (e.pointerType === 'touch' && width < 600 && camera.zoom === 1) return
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
    width,
    height,
    camera,
    center,
    pan,
    zoom,
    reset,
    bindings: {
      ref: svg,
      onPointerDown,
      onPointerMove,
      onLostPointerCapture: () => {
        drag.current = null
      },
    },
  }
}
