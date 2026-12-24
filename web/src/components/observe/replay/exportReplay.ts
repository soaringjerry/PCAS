import { replayRounds, roundAttrs, type ObserveReplayBundle, type ReplayNode } from './types'

export const REDACTED = '〔已脱敏〕'

const hidden = (n: ReplayNode) => n.drawer === 'private' || n.drawer === 'vault'

/** Whitelist-only redacted copy: every field is copied by name, only numeric round metrics
 *  survive, and labels of private / vault nodes are replaced. Nothing unknown passes. */
export function redactReplay(b: ObserveReplayBundle): ObserveReplayBundle {
  const secret = new Set(b.nodes.filter(hidden).map((n) => n.id))
  // The owner inventory can mark a legacy, otherwise unclassified node
  // private. Protect both its alias and all adjacent event labels.
  for (const d of b.memoryDetails ?? []) {
    if (d.drawer !== 'private' && d.drawer !== 'vault' && d.drawer !== 'system_self') continue
    if (d.nodeId) secret.add(d.nodeId)
    if (d.alias) secret.add(d.alias)
    for (const node of b.nodes) if (node.memoryId === d.id) secret.add(node.id)
  }
  for (const decision of b.jevDecisions)
    if (decision.refNodeId && secret.has(decision.refNodeId)) secret.add(decision.nodeId)
  const hideQuestion =
    secret.size > 0 ||
    b.privacyBlocks.length > 0 ||
    b.nodes.some((n) => n.lane === 'self') ||
    b.memoryDetails?.some((d) => d.drawer === 'private' || d.drawer === 'vault' || d.drawer === 'system_self')
  const hideLabels = new Set(secret)
  if (hideQuestion) for (const n of b.nodes) if (n.stage === 'origin') hideLabels.add(n.id)
  const journal =
    b.contextEvents?.length && b.memoryDetails?.length
      ? {
          contextEvents: b.contextEvents.map(
            ({
              seq,
              action,
              memoryId,
              parentId,
              source,
              role,
              round,
              layer,
              actor,
              reason,
              drawer,
              toolIndex,
              alias,
              retained,
            }) => ({
              seq,
              action,
              memoryId,
              parentId,
              source,
              role,
              round,
              layer,
              actor,
              reason,
              drawer,
              toolIndex,
              alias,
              retained,
            }),
          ),
          memoryDetails: b.memoryDetails.map(
            ({
              id,
              source,
              status,
              drawer,
              alias,
              kind,
              via,
              parentId,
              nodeId,
              decision,
              segmentId,
              inputSegmentId,
              inputForm,
              reviewPath,
            }) => ({
              id,
              source,
              status,
              drawer,
              alias,
              kind,
              via,
              parentId,
              nodeId,
              decision,
              segmentId,
              inputSegmentId,
              inputForm,
              reviewPath,
            }),
          ),
        }
      : undefined
  const bindings = journal
    ? new Set(journal.memoryDetails.filter((d) => d.status === 'visible').map((d) => d.id))
    : undefined
  const protectedEdges = new Set(
    b.edges
      .filter(
        (e) =>
          e.blocked?.reason === 'vault' ||
          e.blocked?.reason === 'private' ||
          hideLabels.has(e.from) ||
          hideLabels.has(e.to),
      )
      .map((e) => e.id),
  )
  return {
    schema: b.schema,
    id: b.id,
    createdAt: b.createdAt,
    query: hideQuestion ? { text: '', redacted: true } : { text: b.query.text },
    summary: {
      status: b.summary.status,
      title: b.summary.title,
      durationMs: b.summary.durationMs,
      model: b.summary.model,
      ...(b.summary.costUsd !== undefined ? { costUsd: b.summary.costUsd } : {}),
    },
    stages: b.stages.map((s) => ({
      key: s.key,
      label: s.label,
      startMs: s.startMs,
      endMs: s.endMs,
      status: s.status,
      timing: s.timing,
      summary: s.summary,
    })),
    ...journal,
    ...(b.rounds ? { rounds: replayRounds(b.rounds, bindings) } : {}),
    nodes: b.nodes.map((n) => ({
      id: n.id,
      kind: n.kind,
      label: hideLabels.has(n.id) ? REDACTED : n.label,
      stage: n.stage,
      lane: n.lane,
      atMs: n.atMs,
      ...(!secret.has(n.id)
        ? { alias: n.alias, attrs: roundAttrs(n.attrs) }
        : { attrs: roundAttrs({ recordedCount: n.attrs?.recordedCount, currentCount: n.attrs?.currentCount }) }),
      ...(secret.has(n.id) && n.stage !== 'sieve'
        ? { drawer: n.drawer === 'vault' ? ('vault' as const) : ('private' as const) }
        : n.drawer
          ? { drawer: n.drawer }
          : {}),
      ...(!secret.has(n.id) && n.score !== undefined ? { score: n.score } : {}),
      ...(n.jev ? { jev: n.jev } : {}),
    })),
    edges: b.edges.map((e) => ({
      id: e.id,
      from: e.from,
      to: e.to,
      stage: e.stage,
      atMs: e.atMs,
      kind: e.kind,
      basis: e.basis,
      ...(e.via ? { via: e.via } : {}),
      ...(e.blocked
        ? { blocked: { reason: e.blocked.reason, label: protectedEdges.has(e.id) ? REDACTED : e.blocked.label } }
        : {}),
    })),
    events: b.events.map((e) => ({
      atMs: e.atMs,
      stage: e.stage,
      type: e.type,
      label:
        (hideQuestion && e.stage === 'origin') ||
        (e.nodeId && hideLabels.has(e.nodeId)) ||
        (e.edgeId && protectedEdges.has(e.edgeId))
          ? REDACTED
          : e.label,
      ...(e.nodeId ? { nodeId: e.nodeId } : {}),
      ...(e.edgeId ? { edgeId: e.edgeId } : {}),
    })),
    assembly: b.assembly
      ? {
          segments: b.assembly.segments.map((s) => ({ id: s.id, label: s.label, bp: s.bp, bytes: s.bytes })),
          totalBytes: b.assembly.totalBytes,
          commonPrefixBytes: b.assembly.commonPrefixBytes,
        }
      : null,
    privacyBlocks: b.privacyBlocks.map((p) => ({
      edgeId: p.edgeId,
      nodeId: p.nodeId,
      reason: p.reason,
      label: p.reason === 'self_terminal' ? p.label : REDACTED,
    })),
    selfNotes: b.selfNotes.map((n) => ({
      id: n.id,
      atMs: n.atMs,
      text: secret.has(n.id) ? REDACTED : n.text,
      terminal: n.terminal,
      source: n.source,
      round: n.round,
      hitsKnown: n.hitsKnown,
    })),
    jevDecisions: b.jevDecisions.map((d) => ({
      nodeId: d.nodeId,
      verdict: d.verdict,
      refNodeId: d.refNodeId,
      segmentId: d.segmentId,
      reason: secret.has(d.nodeId) || secret.has(d.refNodeId ?? '') ? REDACTED : d.reason,
      ...(d.score !== undefined ? { score: d.score } : {}),
    })),
    // The X-ray carries prompt text windows; the redacted export leaves it out.
    cacheXRay: null,
    coverage: {
      complete: b.coverage.complete,
      nodes: b.coverage.nodes,
      edges: b.coverage.edges,
      missing: [...b.coverage.missing],
    },
  }
}

export function downloadReplayJSON(b: ObserveReplayBundle): void {
  const text = JSON.stringify(redactReplay(b), null, 2)
  const blob = new Blob([text], { type: 'application/json;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `coyume-replay-${b.id.replace(/[^a-z0-9_-]/gi, '').slice(0, 24) || 'export'}.json`
  a.click()
  window.setTimeout(() => URL.revokeObjectURL(url), 0)
}
