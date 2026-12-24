import { useRef, type KeyboardEvent, type MouseEvent, type ReactNode } from 'react'
import { ChevronLeft, ChevronRight, Pause, Play } from 'lucide-react'
import { formatReplayMs, type ReplayFrame } from './replayFrame'
import { STAGE_LABEL, type ReplayStage } from './types'
import { REPLAY_SPEEDS, type ReplayClock } from './useReplayClock'

/** Linear 4.0 precision playback dock with a custom segmented stage progress rail
 *  (zero native browser <input type="range"> slider). */
export function ReplayControls({
  clock,
  frame,
  stages,
  children,
}: {
  children: ReactNode
  clock: ReplayClock
  frame: ReplayFrame
  stages: ReplayStage[]
}) {
  const railRef = useRef<HTMLDivElement>(null)
  const dur = Math.max(1, frame.durationMs)
  const progressPct = Math.min(100, Math.max(0, (frame.cursorMs / dur) * 100))
  const currentStage = stages[frame.stageIndex]
  const valueText = `${currentStage?.label ?? ''} · 第 ${frame.stageIndex + 1}/${stages.length} 段 · ${formatReplayMs(frame.cursorMs)} / ${formatReplayMs(dur)}`

  const seekAtClientX = (clientX: number) => {
    const el = railRef.current
    if (!el) return
    const rect = el.getBoundingClientRect()
    if (rect.width <= 0) return
    const ratio = Math.min(1, Math.max(0, (clientX - rect.left) / rect.width))
    clock.seek(Math.round(ratio * dur))
  }

  const onRailClick = (e: MouseEvent<HTMLDivElement>) => {
    seekAtClientX(e.clientX)
  }

  const onSliderKey = (e: KeyboardEvent<HTMLDivElement>) => {
    const step = Math.max(50, Math.round(dur / 40))
    if (e.key === 'ArrowLeft') {
      e.preventDefault()
      clock.seek(Math.max(0, frame.cursorMs - step))
    } else if (e.key === 'ArrowRight') {
      e.preventDefault()
      clock.seek(Math.min(dur, frame.cursorMs + step))
    } else if (e.key === 'Home') {
      e.preventDefault()
      clock.seek(0)
    } else if (e.key === 'End') {
      e.preventDefault()
      clock.seek(dur)
    }
  }

  return (
    <div className="rp-controls">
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
          onClick={onRailClick}
          onKeyDown={onSliderKey}
        >
          <div className="rp-rail-fill" style={{ width: `${progressPct}%` }} />
          {stages.map((s, idx) =>
            idx > 0 ? (
              <span
                key={s.key}
                className="rp-rail-notch"
                style={{ left: `${Math.min(99, Math.max(1, (s.startMs / dur) * 100))}%` }}
              />
            ) : null,
          )}
          <span className="rp-rail-thumb" style={{ left: `${progressPct}%` }} />
        </div>

        <ol className="rp-chapters" aria-label="回放章节">
          {stages.map((s, idx) => (
            <li key={s.key}>
              <button
                type="button"
                className={`rp-chapter${idx === frame.stageIndex ? ' on' : ''}${idx < frame.stageIndex ? ' done' : ''}`}
                aria-current={idx === frame.stageIndex ? 'step' : undefined}
                onClick={() => clock.jumpStage(s.key)}
              >
                <span className="rp-chapter-no">{idx + 1}</span>
                <span>{STAGE_LABEL[s.key]}</span>
              </button>
            </li>
          ))}
        </ol>
      </div>

      <div className="rp-transport-right">
        <span className="rp-time obs-mono">
          {formatReplayMs(frame.cursorMs)} / {formatReplayMs(dur)}
        </span>
        {children}
      </div>
    </div>
  )
}
