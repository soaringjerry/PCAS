import { replayRounds, roundAttrs, type ObserveReplayBundle, type ReplayNode } from './types'

export const REDACTED = '〔已脱敏〕'

const hidden = (n: ReplayNode) => n.drawer === 'private' || n.drawer === 'vault'

/** Whitelist-only redacted copy: every field is copied by name, only numeric round metrics
 *  survive, and labels of private / vault nodes are replaced. Nothing unknown passes. */
export function redactReplay(b: ObserveReplayBundle): ObserveReplayBundle {
  const secret = new Set(b.nodes.filter(hidden).map((n) => n.id))
  const protectedEdges = new Set(b.edges.filter((e) => e.blocked?.reason === 'vault' ||
    e.blocked?.reason === 'private' || secret.has(e.from) || secret.has(e.to)).map((e) => e.id))
  return {
    schema: b.schema,
    id: b.id,
    createdAt: b.createdAt,
    query: { text: b.query.text },
    summary: { title: b.summary.title, durationMs: b.summary.durationMs, model: b.summary.model, ...(b.summary.costUsd !== undefined ? { costUsd: b.summary.costUsd } : {}) },
    stages: b.stages.map((s) => ({ key: s.key, label: s.label, startMs: s.startMs, endMs: s.endMs, summary: s.summary })),
    ...(b.rounds ? { rounds: replayRounds(b.rounds) } : {}),
    nodes: b.nodes.map((n) => ({
      id: n.id,
      kind: n.kind,
      label: hidden(n) ? REDACTED : n.label,
      stage: n.stage,
      lane: n.lane,
      atMs: n.atMs,
      ...(n.stage === 'rounds' && !hidden(n) ? { attrs: roundAttrs(n.attrs) } : {}),
      ...(n.drawer ? { drawer: n.drawer } : {}),
      ...(n.score !== undefined ? { score: n.score } : {}),
      ...(n.jev ? { jev: n.jev } : {}),
    })),
    edges: b.edges.map((e) => ({
      id: e.id,
      from: e.from,
      to: e.to,
      stage: e.stage,
      atMs: e.atMs,
      kind: e.kind,
      ...(e.via ? { via: e.via } : {}),
      ...(e.blocked ? { blocked: { reason: e.blocked.reason, label: protectedEdges.has(e.id) ? REDACTED : e.blocked.label } } : {}),
    })),
    events: b.events.map((e) => ({
      atMs: e.atMs,
      stage: e.stage,
      type: e.type,
      label: (e.nodeId && secret.has(e.nodeId)) || (e.edgeId && protectedEdges.has(e.edgeId)) ? REDACTED : e.label,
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
    privacyBlocks: b.privacyBlocks.map((p) => ({ edgeId: p.edgeId, nodeId: p.nodeId, reason: p.reason, label: p.reason === 'self_terminal' ? p.label : REDACTED })),
    selfNotes: b.selfNotes.map((n) => ({ id: n.id, atMs: n.atMs, text: n.text, terminal: n.terminal })),
    jevDecisions: b.jevDecisions.map((d) => ({
      nodeId: d.nodeId,
      verdict: d.verdict,
      reason: secret.has(d.nodeId) ? REDACTED : d.reason,
      ...(d.score !== undefined ? { score: d.score } : {}),
    })),
    // The X-ray carries prompt text windows; the redacted export leaves it out.
    cacheXRay: null,
    coverage: { complete: b.coverage.complete, nodes: b.coverage.nodes, edges: b.coverage.edges, missing: [...b.coverage.missing] },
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
