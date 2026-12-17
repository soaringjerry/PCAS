import { Compass, Moon } from 'lucide-react'
import { safeHref } from '../domain/links'
import { useCuriosityStatus, useDreamStatus, useSelfAction } from '../store/self'
import { useShell } from '../store/shell'
import { Button } from './ui'

export function SelfSource({ url, title }: { url?: string; title?: string }) {
  const href = url && safeHref(url)
  return href ? <a href={href} target="_blank" rel="noopener noreferrer">{title || '查看来源'} ↗</a> : null
}

export function SelfHomeStrip() {
  const { prefill, draft } = useShell()
  const { questions: [question], answer } = useDreamStatus()
  const { nudges: [nudge], respond } = useCuriosityStatus()
  const { busy, run } = useSelfAction()
  if (!question && !nudge) return null

  return (
    <section className="hall-proactive-stack self-checkin" aria-label="待确认与见闻">
      {question && (
        <div className="hall-proactive-line">
          <Moon size={15} className="hall-proactive-icon" aria-hidden />
          <div className="hall-proactive-copy">
            <div className="muted">昨晚复盘有个小地方想跟你确认</div>
            {question.question}
          </div>
          <div className="row">
            <Button size="sm" disabled={busy} onClick={() => run(() => answer(question.id, 'resolved'))}>确认过啦</Button>
            <Button size="sm" variant="quiet" disabled={busy} onClick={() => run(() => answer(question.id, 'dismissed'))}>先忽略</Button>
            <Button size="sm" variant="quiet" onClick={() => {
              const prompt = '关于「' + question.question + '」，'
              const text = draft('desk')
              prefill('desk', text.includes(prompt) ? text : [text, prompt].filter(Boolean).join('\n'))
            }}>去跟她细聊</Button>
          </div>
        </div>
      )}
      {nudge && (
        <div className="hall-proactive-line">
          <Compass size={15} className="hall-proactive-icon" aria-hidden />
          <div className="hall-proactive-copy">
            <div className="muted">顺手看到个有意思的</div>
            {nudge.shareLine} <SelfSource url={nudge.sourceUrl} />
          </div>
          <div className="row">
            <Button size="sm" disabled={busy} onClick={() => run(() => respond(nudge.id, 'liked'))}>喜欢</Button>
            <Button size="sm" variant="quiet" disabled={busy} onClick={() => run(() => respond(nudge.id, 'dismissed'))}>不太感兴趣</Button>
          </div>
        </div>
      )}
    </section>
  )
}
