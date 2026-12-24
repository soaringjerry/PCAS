import { useCallback, useEffect, useRef, useState, type KeyboardEvent } from 'react'
import { stageIndexAt } from './replayFrame'
import type { ReplayStage, ReplayStageKey } from './types'

export type ReplaySpeed = 0.5 | 1 | 2
export const REPLAY_SPEEDS: ReplaySpeed[] = [0.5, 1, 2]

export interface ReplayClock {
  cursorMs: number
  playing: boolean
  speed: ReplaySpeed
  play: () => void
  pause: () => void
  toggle: () => void
  seek: (ms: number) => void
  setSpeed: (s: ReplaySpeed) => void
  stepPrev: () => void
  stepNext: () => void
  jumpStage: (key: ReplayStageKey) => void
  /** Keyboard: Space play/pause, ←/→ step, 1/2/3 speed. Returns true when the key was used. */
  handleKey: (e: KeyboardEvent) => boolean
}

/** Playback clock for one replay. Starts at the end so the full picture is visible;
 *  Play from the end restarts at 0. `stops` are the instants step buttons move between. */
export function useReplayClock(
  durationMs: number,
  stops: number[],
  stages: ReplayStage[],
  resetKey: string,
  roundCount = 1,
  memoryCount = 1,
  decisionStart?: number,
): ReplayClock {
  const [clock, setClock] = useState({ key: resetKey, cursorMs: durationMs, playing: false })
  const [speed, setSpeed] = useState<ReplaySpeed>(1)
  const current = clock.key === resetKey ? clock : { key: resetKey, cursorMs: durationMs, playing: false }
  const { cursorMs, playing } = current
  const speedRef = useRef(speed)
  useEffect(() => {
    speedRef.current = speed
  }, [speed])

  const patch = useCallback(
    (next: Partial<{ cursorMs: number; playing: boolean }>) =>
      setClock((prev) => ({
        ...(prev.key === resetKey ? prev : { key: resetKey, cursorMs: durationMs, playing: false }),
        ...next,
      })),
    [durationMs, resetKey],
  )

  useEffect(() => {
    if (!playing) return
    let raf = 0
    let last = performance.now()
    const tick = (now: number) => {
      const dt = Math.min(100, now - last)
      last = now
      setClock((prev) => {
        if (prev.key !== resetKey || !prev.playing) return prev
        // Stretch short stages and compress long waits without altering event positions.
        const stage = stages[stageIndexAt(stages, prev.cursorMs)]
        const span = stage ? stage.endMs - stage.startMs : 0
        const beat = {
          origin: 1400,
          expand: Math.min(60000, Math.max(4400, memoryCount * 490)),
          guard: 1900,
          sieve: Math.min(30000, Math.max(3000, memoryCount * 260)),
          assemble: 2800,
          rounds: Math.max(4000, roundCount * 3100),
        }
        // Hold the candidate split long enough to read even when the first
        // decision follows very quickly. Keep all recorded timestamps intact.
        let rate = span > 0 && stage && prev.cursorMs < stage.endMs ? span / beat[stage.key] : 1
        if (
          stage?.key === 'sieve' &&
          decisionStart !== undefined &&
          decisionStart > stage.startMs &&
          decisionStart < stage.endMs
        ) {
          rate =
            prev.cursorMs < decisionStart
              ? (decisionStart - stage.startMs) / 2100
              : (stage.endMs - decisionStart) / beat.sieve
        }
        const advance = prev.cursorMs + dt * speedRef.current * rate
        const next = stage && prev.cursorMs < stage.endMs ? Math.min(advance, stage.endMs) : advance
        return next >= durationMs ? { ...prev, cursorMs: durationMs, playing: false } : { ...prev, cursorMs: next }
      })
      raf = window.requestAnimationFrame(tick)
    }
    raf = window.requestAnimationFrame(tick)
    return () => window.cancelAnimationFrame(raf)
  }, [durationMs, playing, resetKey, stages, roundCount, memoryCount, decisionStart])

  const play = useCallback(
    () => patch({ playing: true, ...(cursorMs >= durationMs ? { cursorMs: 0 } : {}) }),
    [cursorMs, durationMs, patch],
  )
  const pause = useCallback(() => patch({ playing: false }), [patch])
  const toggle = useCallback(() => (playing ? pause() : play()), [pause, play, playing])
  const seek = useCallback((ms: number) => patch({ cursorMs: Math.min(durationMs, Math.max(0, ms)) }), [durationMs, patch])
  const stepNext = useCallback(() => {
    const next = stops.find((s) => s > cursorMs + 0.5)
    patch({ playing: false, cursorMs: next ?? durationMs })
  }, [cursorMs, durationMs, patch, stops])
  const stepPrev = useCallback(() => {
    const prev = [...stops].reverse().find((s) => s < cursorMs - 0.5)
    patch({ playing: false, cursorMs: prev ?? 0 })
  }, [cursorMs, patch, stops])
  const jumpStage = useCallback(
    (key: ReplayStageKey) => {
      const stage = stages.find((s) => s.key === key)
      // The stage's last instant: everything it added is visible, and the next stage has not begun.
      if (stage) patch({ playing: false, cursorMs: Math.max(stage.startMs, stage.endMs - 1) })
    },
    [patch, stages],
  )

  const handleKey = useCallback(
    (e: KeyboardEvent) => {
      if (e.metaKey || e.ctrlKey || e.altKey || e.nativeEvent.isComposing) return false
      const el = e.target as HTMLElement
      const tag = el.tagName
      if (
        tag === 'TEXTAREA' ||
        tag === 'SELECT' ||
        (tag === 'INPUT' && (el as HTMLInputElement).type !== 'range') ||
        el.isContentEditable
      )
        return false
      if (e.key === ' ' || e.code === 'Space') {
        if (tag === 'BUTTON') return false
        toggle()
        return true
      }
      if (e.key === 'ArrowRight') {
        stepNext()
        return true
      }
      if (e.key === 'ArrowLeft') {
        stepPrev()
        return true
      }
      const idx = ['1', '2', '3'].indexOf(e.key)
      if (idx >= 0) {
        setSpeed(REPLAY_SPEEDS[idx])
        return true
      }
      return false
    },
    [stepNext, stepPrev, toggle],
  )

  return { cursorMs, playing, speed, play, pause, toggle, seek, setSpeed, stepPrev, stepNext, jumpStage, handleKey }
}

export function chapterOf(stages: ReplayStage[], cursorMs: number): number {
  return stageIndexAt(stages, cursorMs)
}
