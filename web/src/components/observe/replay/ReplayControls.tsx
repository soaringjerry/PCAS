import { useEffect, useMemo, useRef, type KeyboardEvent } from 'react'
import { ChevronLeft, ChevronRight, Pause, Play } from 'lucide-react'
import { formatReplayMs, type ReplayFrame } from './replayFrame'
import { storySteps } from './story'
import { STAGE_LABEL, type ObserveReplayBundle, type ReplayStage } from './types'
import { REPLAY_SPEEDS, type ReplayClock } from './useReplayClock'
import './chapters.css'

function chaptersFor(bundle: ObserveReplayBundle, stages: ReplayStage[]) {
  const steps = storySteps(bundle)
  // Missing per-round timestamps may collapse several rounds to the same instant.
  // Keep distinct intervals navigable and give a shared interval a neutral name.
  const sharedStarts = new Set(steps.filter((s) => s.key.startsWith('rounds-') && s.end <= s.start).map((s) => s.start))
  return steps.flatMap((s) => {
    const stage = stages.find((item) => s.key.startsWith(item.key + '-'))
    if (!stage) return []
    const start = Math.max(stage.startMs, s.start)
    const end = Math.min(stage.endMs, s.end)
    if (end <= start) return []
    const unknownRound = stage.key === 'rounds' && (sharedStarts.has(start) || !/^第 \d+ 轮$/.test(s.label))
    const label = unknownRound ? '查证' : s.label
    const suffix = stage.status === 'skipped' ? ' · 跳过' : stage.status === 'partial' ? ' · 记录不全' : ''
    const detail = STAGE_LABEL[stage.key] + suffix
    return [{ key: s.key, label, start, end, detail }]
  })
}

export function ReplayControls({
  clock,
  frame,
  bundle,
  stages,
  onNavigate,
}: {
  clock: ReplayClock
  frame: ReplayFrame
  bundle: ObserveReplayBundle
  stages: ReplayStage[]
  onNavigate: () => void
}) {
  const railRef = useRef<HTMLDivElement>(null)
  const dur = Math.max(1, frame.durationMs)
  const progressPct = Math.min(100, Math.max(0, (frame.cursorMs / dur) * 100))
  const chapters = useMemo(() => chaptersFor(bundle, stages), [bundle, stages])
  const active = Math.max(0, chapters.findLastIndex((s) => s.start <= frame.cursorMs))
  const chapter = chapters[active]
  const listRef = useRef<HTMLOListElement>(null)
  const position = chapter ? `${chapter.label} · 第 ${active + 1}/${chapters.length} 段` : stages[frame.stageIndex]?.label
  const valueText = `${position || '回放'} · ${formatReplayMs(frame.cursorMs)} / ${formatReplayMs(dur)}`

  useEffect(() => {
    const list = listRef.current
    const item = list?.querySelector<HTMLElement>('[aria-current="step"]')
    if (!list || !item) return
    const updateEdges = () => {
      list.toggleAttribute('data-before', list.scrollLeft > 1)
      list.toggleAttribute('data-after', list.scrollLeft + list.clientWidth < list.scrollWidth - 1)
    }
    const reveal = () => {
      const left = item.offsetLeft - list.scrollLeft
      if (list.scrollWidth > list.clientWidth && (left < 14 || left + item.offsetWidth > list.clientWidth - 14)) {
        // Keep the page and canvas stationary when following a long round list.
        list.scrollLeft = item.offsetLeft - (list.clientWidth - item.offsetWidth) / 2
      }
      updateEdges()
    }
    reveal()
    list.addEventListener('scroll', updateEdges)
    const observer = new ResizeObserver(reveal)
    observer.observe(list)
    return () => {
      observer.disconnect()
      list.removeEventListener('scroll', updateEdges)
    }
  }, [chapter])

  const seekAtClientX = (clientX: number) => {
    const el = railRef.current
    if (!el) return
    const rect = el.getBoundingClientRect()
    if (rect.width <= 0) return
    const ratio = Math.min(1, Math.max(0, (clientX - rect.left) / rect.width))
    clock.seek(Math.round(ratio * dur))
  }

  const onRailClick = (e: React.PointerEvent<HTMLDivElement>) => {
    onNavigate()
    e.currentTarget.setPointerCapture(e.pointerId)
    clock.pause()
    seekAtClientX(e.clientX)
  }

  const onSliderKey = (e: KeyboardEvent<HTMLDivElement>) => {
    onNavigate()
    const step = Math.max(50, Math.round(dur / 40))
    if (e.key === 'ArrowLeft') {
      e.preventDefault()
      e.stopPropagation()
      clock.pause()
      clock.seek(Math.max(0, frame.cursorMs - step))
    } else if (e.key === 'ArrowRight') {
      e.preventDefault()
      e.stopPropagation()
      clock.pause()
      clock.seek(Math.min(dur, frame.cursorMs + step))
    } else if (e.key === 'Home') {
      e.preventDefault()
      e.stopPropagation()
      clock.pause()
      clock.seek(0)
    } else if (e.key === 'End') {
      e.preventDefault()
      e.stopPropagation()
      clock.pause()
      clock.seek(dur)
    }
  }

  return (
    <div className="rp-controls" onClickCapture={onNavigate}>
      <div className="rp-transport-left">
        <button type="button" className="rp-btn" aria-label="上一步" onClick={clock.stepPrev}>
          <ChevronLeft size={15} />
        </button>
        <button
          type="button"
          className="rp-btn rp-play"
          aria-label={clock.playing ? '暂停' : '播放'}
          aria-pressed={clock.playing}
          onClick={clock.toggle}
        >
          {clock.playing ? <Pause size={14} /> : <Play size={14} />}
        </button>
        <button type="button" className="rp-btn" aria-label="下一步" onClick={clock.stepNext}>
          <ChevronRight size={15} />
        </button>
        <div className="rp-speeds" role="group" aria-label="回放速度">
          {REPLAY_SPEEDS.map((s) => (
            <button
              key={s}
              type="button"
              className={`rp-speed${clock.speed === s ? ' on' : ''}`}
              aria-pressed={clock.speed === s}
              onClick={() => clock.setSpeed(s)}
            >
              {s}x
            </button>
          ))}
        </div>
      </div>

      <div className="rp-timeline-center">
        <div
          ref={railRef}
          className="rp-rail"
          role="slider"
          tabIndex={0}
          aria-label="回放进度"
          aria-valuemin={0}
          aria-valuemax={Math.round(dur)}
          aria-valuenow={Math.round(frame.cursorMs)}
          aria-valuetext={valueText}
          onPointerDown={onRailClick}
          onPointerMove={(e) => {
            if (e.currentTarget.hasPointerCapture(e.pointerId)) seekAtClientX(e.clientX)
          }}
          onKeyDown={onSliderKey}
        >
          <div className="rp-rail-fill" style={{ width: `${progressPct}%` }} />
          {chapters.map((s, idx) =>
            idx > 0 ? (
              <span
                key={s.key}
                className="rp-rail-notch"
                style={{ left: `${Math.min(99, Math.max(1, (s.start / dur) * 100))}%` }}
              />
            ) : null,
          )}
          <span className="rp-rail-thumb" style={{ left: `${progressPct}%` }} />
        </div>

        <ol ref={listRef} className="rp-chapters" aria-label="回放章节">
          {chapters.map((s, idx) => (
            <li key={s.key}>
              <button
                type="button"
                className={`rp-chapter${idx === active ? ' on' : ''}${idx < active ? ' done' : ''}`}
                aria-current={idx === active ? 'step' : undefined}
                aria-label={s.label === '联想' || s.label.startsWith('第 ') ? s.label : s.label + ' · ' + s.detail}
                title={s.detail}
                onClick={() => {
                  clock.pause()
                  clock.seek(idx === chapters.length - 1 ? dur : Math.max(s.start, s.end - 1))
                }}
              >
                {s.label}
              </button>
            </li>
          ))}
        </ol>
      </div>

      <div className="rp-transport-right">
        <span className="rp-time obs-mono">
          {formatReplayMs(frame.cursorMs)} / {formatReplayMs(dur)}
        </span>
      </div>
    </div>
  )
}
