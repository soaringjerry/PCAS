import type { Lens } from './SignalKey'
import { recordedRelations } from './recordedRelations'
import { reviewPath, paths, reviewStart } from './review'
import { currentContext, contextPath, reasonLabel, rejected } from './contextTimeline'
import { contextActors, contextRole, contextSources } from './contextEvents'
import './context.css'
import { useId, useMemo, useState } from 'react'
import { needsOverview, overviewLabels } from './overview'
import './overview.css'
import { Cell } from './SignalCell'
import { retrievals, routeLabel, type RetrievalRoute } from './retrieval'
import type { MapLayout } from './skyLayout'
import { Axon } from './Axon'
import { toolMemories, toolBranch } from './evidence'
import { type MapScene, isMemory } from './memoryMap'
import { canvasLabel, type ObserveReplayBundle as Bundle } from './types'
import { activeRoundAt, toolContext, verdictText } from './signal'
import { deliveryTime, delivered, inputState, formLabel } from './delivery'
import type { ReplayFrame } from './replayFrame'
import './synapses.css'
import './routes.css'

type XY = { x: number; y: number }
type Props = {
  bundle: Bundle
  scene: MapScene
  frame: ReplayFrame
  playing: boolean
  selectedId: string | null
  onSelect: (id: string) => void
  width: number
  layout: MapLayout
  scale: number
  lens: Lens | null
  foundId?: string
}
export function Synapses({
  bundle: b,
  frame: f,
  scene,
  width: w,
  layout,
  scale,
  lens,
  foundId,
  playing,
  selectedId,
  onSelect,
}: Props) {
  const uid = useId().replace(/:/g, '')
  const { sites: chosen, input, hub, guard, diary: diaryPoint } = layout
  const { origin, locations, tools } = useMemo(() => {
    const origin = b.nodes.find((n) => n.stage === 'origin' && n.drawer !== 'private' && n.drawer !== 'vault')
    const locations = new Map<string, XY>(layout.sites.map((p) => [p.n.id, p]))
    if (origin) locations.set(origin.id, layout.input)
    const tools = b.nodes.filter(
      (n) => n.kind === 'tool' && n.lane === 'main' && n.drawer !== 'private' && n.drawer !== 'vault',
    )
    return { origin, locations, tools }
  }, [b, layout])
  const routes = retrievals(b)
  const matches = useMemo(() => new Map(scene.points.filter((p) => p.node).map((p) => [p.node!.id, p.match])), [scene])
  const t = f.cursorMs,
    seen = f.visibleNodes
  const turn = activeRoundAt(b, t)
  const round = b.nodes.find((n) => n.kind === 'round' && n.attrs?.round === turn)
  const small = w < 660
  const timing = (key: string) => b.stages.find((s) => s.key === key)
  const span = (key: string) => Math.max(1, (timing(key)?.endMs ?? 1) - (timing(key)?.startMs ?? 0))
  const fire = (span('expand') / Math.max(1, b.nodes.filter(isMemory).length)) * 0.8
  const time = (span('rounds') / Math.max(1, b.nodes.filter((n) => n.stage === 'rounds').length)) * 0.78
  const age = (ms: number, duration: number) => (playing ? (t - ms) / duration : 2)
  const [peek, setPeek] = useState('')
  const compact = needsOverview(chosen.length, scale)
  const split = f.stage === 'sieve' && t < (reviewStart(b) ?? 0)
  const sites = chosen
    .filter((p) => seen.has(p.n.id))
    .map((p) => {
      const n = p.n
      const d = b.jevDecisions.find((a) => (a.refNodeId ?? a.nodeId) === n.id)
      const key = d?.nodeId ?? n.id
      const verdict = f.jev.get(key)
      const judgment = b.events.find((e) => e.type === 'sieve' && e.nodeId === key)?.atMs
      const arrival = deliveryTime(b, n.id)
      const context = currentContext(n, f)
      const delivery = inputState(b, f, n, key)
      const placement = delivered(b, f, n)
      const relation = routes.get(n.id)
      const parent =
        relation && f.visibleEdges.has(relation.edge.id) && seen.has(relation.edge.from) ? relation.edge : undefined
      const src = parent && locations.get(parent.from)
      const route: RetrievalRoute = parent && relation ? relation.route : 'reference'
      // A budget event or an unrelated later dependency must not erase
      // the visible discovery. Never infer a vector or hop from a label.
      const history = contextPath(n, f)
      const discovery = history.find((e) => e.action === 'admit' && !e.toolIndex && e.source !== 'context_dependency')
      const track = route !== 'reference' ? route : (discovery?.source ?? context?.source ?? reviewPath(n, f))
      return { ...p, context, track, key, verdict, judgment, arrival, delivery, placement, src, parent, route }
    })
  const assembly = b.nodes.filter((n) => n.stage === 'assemble' && seen.has(n.id)).at(-1)

  const probes = tools.map((n, i) => {
    const p = layout.probes[i]
    const { role, tool } = toolContext(n, b)
    const out = b.edges.find(
      (e) =>
        e.basis === 'recorded' &&
        !e.blocked &&
        e.to === n.id &&
        e.via === 'tool' &&
        seen.has(e.from) &&
        b.nodes.some((x) => x.id === e.from && x.kind === 'round'),
    )
    const back = b.edges.find(
      (e) =>
        e.basis === 'recorded' &&
        !e.blocked &&
        e.from === n.id &&
        e.via === 'append' &&
        seen.has(n.id) &&
        b.nodes.some((x) => x.id === e.to && x.kind === 'round'),
    )
    const sources = toolMemories(b, n, f)
    const backSpan = Math.min(
      time,
      Math.max(1, (b.nodes.find((r) => r.id === back?.to)?.atMs ?? t) - (back?.atMs ?? t)),
    )
    const destination = back && f.visibleEdges.has(back.id) ? b.nodes.find((r) => r.id === back.to) : undefined
    return { n, p, role, tool, out, back, i, sources, destination, backSpan }
  })
  const selectedProbe = probes.find((p) => p.n.id === selectedId)
  const selectedRound = b.nodes.find((n) => n.id === selectedId && n.kind === 'round')
  const inspecting = !!(selectedProbe || selectedRound)
  const probeFocus = new Set(
    probes.filter(
      ({ n, destination }) =>
        selectedProbe?.n === n ||
        (selectedRound && (selectedRound.attrs?.round === n.attrs?.round || destination === selectedRound)),
    ),
  )
  const linkedMemoryIds = new Set(probes.flatMap((p) => p.sources.map((m) => m.id)))
  const activeEvidence = new Set([...probeFocus].flatMap((p) => p.sources.map((n) => n.id)))
  const answered =
    f.cursorMs >= f.durationMs && b.summary.status === 'returned' && !b.coverage.missing.includes('incomplete_trace')
  const sent = sites.filter((s) => s.delivery === 'sent')
  if (selectedRound?.attrs?.round === 1) for (const s of sent) activeEvidence.add(s.n.id)
  // Only a recorded placement or return can light up the hub on arrival.
  const placementSpan = span('assemble') * 0.16
  const arrivals = [
    ...sent.map((s) => s.arrival + placementSpan),
    ...probes.flatMap(({ back, backSpan }) => (back && f.visibleEdges.has(back.id) ? [back.atMs + backSpan] : [])),
  ]
  const latestArrival = Math.max(-Infinity, ...arrivals.filter((at) => at <= t))
  const safeguard = b.nodes.find((n) => n.drawer === 'vault' && Number(n.attrs?.recordedCount) > 0 && seen.has(n.id))
  const stop =
    safeguard &&
    b.edges.find(
      (e) =>
        e.to === safeguard.id && e.blocked?.reason === 'vault' && e.basis === 'recorded' && f.visibleEdges.has(e.id),
    )
  const stopFrom = stop && seen.has(stop.from) && locations.get(stop.from)
  const self = b.nodes
    .filter((n) => n.attrs?.fromTool === 1 && n.lane === 'self' && seen.has(n.id))
    .sort((a, b) => b.atMs - a.atMs)[0]
  const read =
    self &&
    b.edges.find(
      (e) =>
        e.to === self.id &&
        e.basis === 'recorded' &&
        e.via === 'tool' &&
        e.blocked?.reason === 'self_terminal' &&
        f.visibleEdges.has(e.id),
    )
  const selected = sites.find((s) => s.n.id === (selectedId ?? foundId) || s.key === selectedId)
  const path = new Set<string>()
  let cursor = selected
  while (cursor && !path.has(cursor.n.id)) {
    path.add(cursor.n.id)
    const parent = cursor.parent?.from
    cursor = sites.find((s) => s.n.id === parent)
  }
  // Following a result must keep the intermediary source of its hop visible.
  if (selected)
    for (const probe of probes) {
      let item = probe.sources.find((n) => n === selected.n)
      const seenBranch = new Set<string>()
      while (item && !seenBranch.has(item.id)) {
        path.add(item.id)
        seenBranch.add(item.id)
        item = toolBranch(b, probe.n, item, f)?.parent
      }
    }
  const relations = recordedRelations(b, f)
  const related = new Set(
    relations
      .filter((edge) => edge.source === 'plan_entity' || edge.source === 'graph_hop')
      .flatMap(({ from, to }) => [from, to]),
  )
  const directoryTargets = new Set(relations.filter((edge) => edge.source === 'plan_entity').map((edge) => edge.to))
  const trace = selected?.n.id ?? (compact ? peek : '')
  for (const { from, to } of relations) {
    if (trace === from || trace === to) {
      path.add(from)
      path.add(to)
    }
  }
  const inspectBarrier = safeguard?.id === selectedId || self?.id === selectedId
  const fade = (id: string) =>
    inspectBarrier ? 0.24 : inspecting && !activeEvidence.has(id) ? 0.18 : selected && !path.has(id) ? 0.2 : 1
  const dimProbe = (n: (typeof tools)[number]) =>
    inspectBarrier ||
    (selected ? !toolMemories(b, n, f).includes(selected.n) : inspecting && ![...probeFocus].some((p) => p.n === n))
  const diaryFocus =
    (!selected && (!inspectBarrier || selectedId === self?.id) && !inspecting) ||
    (self && self.attrs?.round === selectedRound?.attrs?.round)
  const { tracks } = layout
  const focus = selected?.n.id ?? (compact && seen.has(peek) ? peek : undefined)
  const highlights = lens
    ? new Set(
        sites
          .filter((s) => {
            if (lens === 'jev') return !!s.verdict
            if (lens === 'hop') return related.has(s.n.id) || s.route === 'hop'
            if (lens === 'agent') return linkedMemoryIds.has(s.n.id)
            if (lens === 'input') return s.delivery === 'sent'
            return s.route === 'vector'
          })
          .map((s) => s.n.id),
      )
    : undefined
  const overview = compact
    ? overviewLabels(layout, sites, scale, focus, new Set([...path, ...activeEvidence]), highlights)
    : undefined
  const labels = overview?.labels ?? layout.labels
  const common = { id: uid, pick: onSelect, small, labelScale: overview?.scale }
  const focusBox = compact && focus ? labels.get(focus) : undefined
  const stationOpacity = (s: (typeof sites)[number]) => {
    if (
      focusBox &&
      s.n.id !== focus &&
      Math.abs(s.x - focusBox.x) < focusBox.width / 2 + 10 &&
      Math.abs(s.y - focusBox.y) < focusBox.height / 2 + 10
    )
      return 0.08
    return fade(s.n.id)
  }
  const lineOpacity = (id: string) => {
    if (highlights) return highlights.has(id) && lens !== 'agent' ? 1 : 0.13
    if (!compact) return fade(id)
    if (focus || inspecting) return id === focus || path.has(id) || activeEvidence.has(id) ? 1 : 0.075
    return 1
  }
  // Fade the whole set together. Applying opacity to overlapping strokes
  // one at a time would make an inactive trunk look fully illuminated.
  const returns = new Map<number, typeof sent>()
  for (const s of sent) {
    const alpha = lineOpacity(s.n.id)
    if (!returns.has(alpha)) returns.set(alpha, [])
    returns.get(alpha)!.push(s)
  }
  const isHub = !!(assembly || round)
  return (
    <g className="sn-field" data-focused={!!selected} data-overview={compact} data-hub={isHub}>
      <defs>
        <linearGradient id={uid + 'core'} x2="95%" y2="65%">
          <stop stopColor="#47d2ff" />
          <stop offset=".56" stopColor="#057bfb" />
          <stop offset="1" stopColor="#4354ed" />
        </linearGradient>
        <radialGradient id={uid + 'light'} cx="55%" cy="98%" r="72%">
          <stop stopColor="#96feff" />
          <stop offset=".65" stopColor="#24daff" stopOpacity=".35" />
          <stop offset="1" stopColor="#24daff" stopOpacity="0" />
        </radialGradient>
        <radialGradient id={uid + 'veil'}>
          <stop offset=".42" stopColor="var(--bg)" />
          <stop offset="1" stopColor="var(--bg)" stopOpacity="0" />
        </radialGradient>
        <radialGradient id={uid + 'wash'}>
          <stop stopColor="var(--blue)" stopOpacity=".34" />
          <stop offset=".42" stopColor="var(--blue)" stopOpacity=".105" />
          <stop offset="1" stopColor="var(--blue)" stopOpacity="0" />
        </radialGradient>
      </defs>

      {(assembly || round) && (
        <circle cx={hub.x} cy={hub.y} r={small ? 50 : 72} fill={'url(#' + uid + 'veil)'} pointerEvents="none" />
      )}
      {stop && stopFrom && (
        <Axon
          a={stopFrom}
          b={guard}
          t={t}
          at={stop.atMs}
          span={span('guard') * 0.3}
          playing={playing}
          route="vault"
          path={tracks.get('vault')}
        />
      )}
      {read && (
        <Axon
          a={hub}
          b={diaryPoint}
          t={t}
          at={read.atMs}
          span={time}
          playing={playing}
          bend={0.12}
          route="terminal"
          path={tracks.get('diary')}
          opacity={diaryFocus ? 1 : 0.18}
        />
      )}
      {relations.map((edge) => {
        const a = locations.get(edge.from),
          end = locations.get(edge.to)
        if (!a || !end) return null
        const active = trace === edge.from || trace === edge.to
        return (
          <Axon
            key={edge.id}
            a={a}
            b={end}
            fromId={edge.from}
            toId={edge.to}
            route={edge.source === 'graph_hop' ? 'hop' : 'relation'}
            track={edge.source}
            path={tracks.get(edge.id)}
            t={t}
            at={edge.atMs}
            span={fire * 0.62}
            playing={playing}
            opacity={active ? 1 : trace || inspecting || inspectBarrier ? 0.1 : 1}
          />
        )
      })}
      {sites.map(
        (s, i) =>
          s.src &&
          !(s.route === 'reference' && directoryTargets.has(s.n.id)) && (
            <Axon
              key={s.n.id}
              a={s.src}
              route={s.route}
              track={s.track}
              fromId={s.parent?.from}
              toId={s.n.id}
              path={s.parent && tracks.get(s.parent.id)}
              b={s}
              t={t}
              playing={playing}
              at={s.parent?.atMs ?? s.n.atMs}
              span={fire * 0.62}
              bend={chosen.length > 5 ? (i % 2 ? -0.12 : 0.12) : i % 2 ? -0.21 : 0.19}
              dim={!!round && !selected}
              opacity={compact && !selected && s.route === 'reference' && s.n.id !== focus ? 0.25 : fade(s.n.id)}
              muted={s.delivery === 'dropped'}
            />
          ),
      )}
      {probes.map(({ n, p, out, back, i, sources, backSpan }) => (
        <g key={n.id} opacity={dimProbe(n) ? 0.14 : 1}>
          {out && (
            <Axon
              a={hub}
              route="tool"
              path={tracks.get('out-' + n.id)}
              opacity={back && f.visibleEdges.has(back.id) ? 0 : 1}
              b={p}
              at={out.atMs}
              t={t}
              span={Math.min(time, Math.max(1, n.atMs - out.atMs))}
              playing={playing}
              dim={n.attrs?.round !== turn}
              bend={i === 0 ? -0.26 : 0.28}
            />
          )}
          {sources.map((m) => {
            const pos = locations.get(m.id)
            if (!pos) return null
            const link = toolBranch(b, n, m, f)
            const from = link?.parent
            const start = Math.max(m.atMs, n.atMs, from?.atMs ?? 0)
            const sourceSpan = Math.min(time * 0.42, Math.max(1, (back?.atMs ?? start + time) - start))
            return (
              <Axon
                key={m.id}
                fromId={from?.id ?? n.id}
                toId={m.id}
                via={link?.via}
                a={from ? (locations.get(from.id) ?? p) : p}
                b={pos}
                t={t}
                at={start}
                span={sourceSpan}
                playing={playing}
                route="source"
                path={tracks.get('source-' + n.id + '-' + m.id)}
                opacity={selected && !path.has(m.id) ? 0.15 : selectedProbe || selected ? 1 : 0.9}
              />
            )
          })}
          {back && (
            <Axon
              a={p}
              b={hub}
              at={back.atMs}
              t={t}
              span={backSpan}
              playing={playing}
              dim={n.attrs?.round !== turn}
              route="append"
              arrowScale={compact ? Math.min(1.95, 0.78 / scale) : 1}
              path={tracks.get('back-' + n.id)}
              bend={i === 0 ? -0.26 : 0.28}
            />
          )}
        </g>
      ))}
      {[...returns]
        .sort(([a], [b]) => a - b)
        .map(([alpha, batch]) => (
          <g key={alpha} opacity={alpha}>
            {batch
              .sort((a, b) => Number(a.n.id === focus) - Number(b.n.id === focus))
              .map((s, i) => (
                <Axon
                  key={s.n.id}
                  a={s}
                  route="assemble"
                  arrowScale={compact ? Math.min(1.92, 0.72 / scale) : 1}
                  track={s.verdict === 'keep' || s.verdict === 'open' ? 'jev' : s.track}
                  fromId={s.n.id}
                  via={s.route}
                  path={tracks.get('sent-' + s.n.id)}
                  b={hub}
                  t={t}
                  playing={playing}
                  at={s.arrival}
                  span={placementSpan}
                  bend={chosen.length > 5 ? (i % 2 ? 0.085 : -0.085) : i % 2 ? 0.17 : -0.19}
                />
              ))}
          </g>
        ))}
      {origin && seen.has(origin.id) && !isHub && (
        <Cell
          {...common}
          p={input}
          caption={labels.get('hub')}
          label="提问"
          node={origin}
          kind="input"
          r={12}
          age={age(origin.atMs, span('origin'))}
        />
      )}
      {sites.map((s) => {
        const n = s.n,
          muted = s.delivery === 'dropped'
        const verdict = verdictText(s.verdict)
        const form = formLabel(s.placement)
        const review = reviewPath(n, f)
        const dispatch = probes.find((p) => p.sources.includes(n))
        const link = dispatch && toolBranch(b, dispatch.n, n, f)
        const agentInfo =
          dispatch?.tool?.tool === 'archivist_investigate_graph'
            ? '图谱依据'
            : link?.via === 'hop'
              ? '联想命中'
              : link?.via === 'vector'
                ? '向量命中'
                : dispatch?.tool?.tool === 'scout_check_gmail'
                  ? '邮件命中'
                  : '工具命中'
        const e = s.context
        let sub = ''
        if (s.delivery === 'sent' && s.verdict === 'dropped')
          sub = ['候选筛除 · 已送入', s.placement?.layer].filter(Boolean).join(' ')
        else if (s.delivery === 'sent') sub = ['已送入', s.placement?.layer ?? form].filter(Boolean).join(' · ')
        else if (e && rejected(e)) sub = (e.action === 'block' ? '受限' : '筛除') + ' · ' + reasonLabel(e)
        else if (e?.retained) sub = e.actor === 'jev_sieve' ? '候选筛除 · 另有保留' : '副本移除 · 仍保留'
        else if (muted) sub = dispatch ? '筛除 · 再命中' : '已筛除'
        else if (s.delivery === 'unknown') {
          if (review === 'plan') sub = paths.plan[0]
          else if (review && review !== 'candidate') sub = paths[review][0]
          else if (n.memoryStatus === 'unavailable') sub = '版本不可用'
          else if (n.memoryStatus === 'unlinked') sub = '未绑定候选'
          else sub = '送入未确认'
        } else if (verdict) sub = verdict + ' · 待组装'
        else if (e?.action === 'upgrade') sub = '升格 · 调原文'
        else if (review) sub = paths[review][0]
        else if (n.memorySource === 'tool') sub = agentInfo
        else if (n.memoryStatus === 'unavailable') sub = '版本不可用'
        else if (n.memoryStatus === 'unlinked') sub = '未绑定候选'
        else if (e?.source) sub = contextSources[e.source]
        else if (s.route === 'reference') sub = '调用引用'
        else if (f.stage === 'expand') sub = s.route === 'vector' ? '向量命中' : '联想唤醒'
        const detail = e?.retained
          ? e.actor === 'jev_sieve'
            ? '候选筛除 · 另有保留'
            : e.reason === 'duplicate'
              ? '去重后保留'
              : '另有副本保留'
          : e?.actor
            ? contextActors[e.actor]
            : e?.toolIndex
              ? contextRole(e)
              : e?.source
                ? contextSources[e.source]
                : ''
        const info = e
          ? [
              '#' + e.seq,
              !e.retained && e.round && (e.toolIndex || e.round > 1) ? 'R' + e.round : '',
              detail !== sub ? detail : '',
              !compact && e.layer && s.delivery !== 'sent' && !rejected(e) ? '目标 ' + e.layer : '',
            ]
              .filter(Boolean)
              .join(' ')
          : [
              n.alias,
              n.memorySource === 'tool' ? agentInfo : routeLabel[s.route],
              n.score != null ? n.score.toFixed(2) : '',
            ]
              .filter((x) => x && x !== sub)
              .join(' · ')
        return (
          <Cell
            {...common}
            key={n.id}
            context={e}
            track={s.track}
            extra={compact && focus !== n.id ? undefined : info}
            onPeek={compact ? setPeek : undefined}
            peek={focus === n.id}
            inputLayer={s.placement?.layer}
            caption={labels.get(n.id)}
            review={review}
            delivery={s.delivery}
            related={related.has(n.id)}
            evidence={linkedMemoryIds.has(n.id)}
            node={n}
            opacity={stationOpacity(s) * (split && review && review !== 'candidate' && !selected ? 0.64 : 1)}
            label={canvasLabel(n)}
            sub={sub}
            p={s}
            r={s.size}
            above={s.above}
            route={s.route}
            verdict={s.verdict}
            match={foundId === n.id}
            mapMatch={matches.get(n.id)}
            muted={muted}
            age={age(
              Math.max(e?.atMs ?? 0, s.verdict && s.judgment ? s.judgment : n.atMs),
              s.verdict ? span('sieve') * 0.28 : fire,
            )}
            selected={selectedId === n.id || selectedId === s.key}
            captionId={s.verdict && s.key !== n.id ? s.key : undefined}
          />
        )
      })}
      {safeguard && (
        <Cell
          {...common}
          p={guard}
          label="保险箱拦截"
          opacity={inspecting || selected || selectedId === self?.id ? 0.42 : 1}
          sub={String(safeguard.attrs?.recordedCount) + ' 次 · 查看条目 ›'}
          selected={selectedId === safeguard.id}
          caption={labels.get('vault')}
          kind="block"
          node={safeguard}
          r={10}
          age={age(safeguard.atMs, span('guard') * 0.5)}
        />
      )}
      {self && (
        <Cell
          {...common}
          p={diaryPoint}
          above={diaryPoint.y < hub.y && diaryPoint.y > 74}
          label="读取日记"
          selected={self.id === selectedId}
          opacity={diaryFocus ? 1 : 0.2}
          sub={'第 ' + self.attrs?.round + ' 轮 · 一跳即止'}
          caption={labels.get('diary')}
          kind="note"
          context={currentContext(self, f)}
          node={self}
          r={9}
          age={age(self.atMs, time)}
        />
      )}
      {(assembly || round) && (
        <Cell
          {...common}
          p={hub}
          node={round ?? assembly}
          selected={selectedId === (round ?? assembly)?.id}
          caption={labels.get('hub')}
          kind="hub"
          label="主脑"
          sub={
            round
              ? inspecting
                ? '查看第 ' + (selectedProbe?.n.attrs?.round ?? selectedRound?.attrs?.round) + ' 轮'
                : answered && small
                  ? '已回答'
                  : '第 ' + turn + ' 轮' + (answered ? ' · 已回答' : '')
              : sent.length
                ? '已接收 ' + sent.length + ' 条'
                : '准备首轮输入'
          }
          r={23}
          age={age(latestArrival, f.stage === 'assemble' ? placementSpan : time)}
        />
      )}
      {probes.map(
        ({ n, p, role, tool, destination, sources }) =>
          seen.has(n.id) && (
            <Cell
              key={n.id}
              {...common}
              p={p}
              node={n}
              kind="agent"
              selected={selectedId === n.id}
              opacity={dimProbe(n) ? 0.2 : 1}
              caption={labels.get(n.id)}
              label={'第 ' + n.attrs?.round + ' 轮 · ' + (role || '工具')}
              sub={[canvasLabel(n).split(' · ')[0], tool?.error ? '失败' : tool?.countKnown ? tool.count + ' 条' : '']
                .filter(Boolean)
                .join(' · ')}
              extra={[
                sources.length ? '来源 ' + sources.length : tool?.durationMs ? tool.durationMs + ' ms' : '',
                destination ? '→ 第 ' + destination.attrs?.round + ' 轮' : '',
              ]
                .filter(Boolean)
                .join(' · ')}
              above={p.above}
              r={14}
              age={age(n.atMs, time)}
            />
          ),
      )}
    </g>
  )
}
