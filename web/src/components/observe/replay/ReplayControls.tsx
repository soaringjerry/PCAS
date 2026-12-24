import type { ReactNode } from 'react'
import { ChevronLeft, ChevronRight, Pause, Play } from 'lucide-react'
import { formatReplayMs, type ReplayFrame } from './replayFrame'
import { REPLAY_SPEEDS, type ReplayClock } from './useReplayClock'
import { STAGE_LABEL, type ReplayStage } from './types'

/** Play/Pause, step, 0.5x/1x/2x and a chaptered range scrubber with spoken position. */
export function ReplayControls({ clock, frame, stages, children }: { children: ReactNode; clock: ReplayClock; frame: ReplayFrame; stages: ReplayStage[] }) {
  const stage = stages[frame.stageIndex]
  const valueText = `${stage?.label ?? ''} · 第 ${frame.stageIndex + 1}/${stages.length} 段 · ${formatReplayMs(frame.cursorMs)} / ${formatReplayMs(frame.durationMs)}`
  const dur = frame.durationMs
  return (
    <div className="rp-controls">
      <div className="rp-buttons">
        <button type="button" className="rp-btn" aria-label="上一步" onClick={clock.stepPrev}>
          <ChevronLeft size={16} />
        </button>
        <button type="button" className="rp-btn rp-play" aria-label={clock.playing ? '暂停' : '播放'} aria-pressed={clock.playing} onClick={clock.toggle}>
          {clock.playing ? <Pause size={16} /> : <Play size={16} />}
        </button>
        <button type="button" className="rp-btn" aria-label="下一步" onClick={clock.stepNext}>
          <ChevronRight size={16} />
        </button>
        <div className="rp-speeds" role="group" aria-label="回放速度">
          {REPLAY_SPEEDS.map((s) => (
            <button key={s} type="button" className={`rp-speed${clock.speed === s ? ' on' : ''}`} aria-pressed={clock.speed === s} onClick={() => clock.setSpeed(s)}>
              {s}x
            </button>
          ))}
        </div>
      </div>
      <div className="rp-scrub">
        <input
          type="range"
          className="rp-range"
          min={0}
          max={Math.round(dur)}
          step={1}
          value={Math.round(frame.cursorMs)}
          aria-label="回放进度"
          aria-valuetext={valueText}
          onChange={(e) => clock.seek(Number(e.target.value))}
        />
        <div className="rp-chapter-ticks" aria-hidden="true">
          {stages.map((s) => (
            <span key={s.key} className="rp-tick" style={{ left: `${(s.startMs / dur) * 100}%` }} />
          ))}
        </div>
      </div>
      <ol className="rp-chapters" aria-label="回放章节">
        {stages.map((s, i) => (
          <li key={s.key}>
            <button
              type="button"
              className={`rp-chapter${i === frame.stageIndex ? ' on' : ''}${i < frame.stageIndex ? ' done' : ''}`}
              aria-current={i === frame.stageIndex ? 'step' : undefined}
              onClick={() => clock.jumpStage(s.key)}
            >
              <span className="rp-chapter-no">{i + 1}</span>
              {STAGE_LABEL[s.key]}
            </button>
          </li>
        ))}
      </ol>
      <div className="rp-meta">
        <span className="rp-time obs-mono" aria-hidden="true">
          {formatReplayMs(frame.cursorMs)} / {formatReplayMs(dur)}
        </span>
        {children}
      </div>
    </div>
  )
}
