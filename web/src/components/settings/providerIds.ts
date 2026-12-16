export const RESERVED_IDS = new Set(['manual', 'auto', 'chatgpt', 'chatgpt-direct', 'openai-api', 'openai-embedding', 'transcription-api'])

export function isOpenRouterHost(rawURL: string): boolean {
  try {
    const h = new URL(rawURL).hostname.toLowerCase()
    return h === 'openrouter.ai' || h.endsWith('.openrouter.ai')
  } catch {
    return false
  }
}

export function slugifyId(raw: string): string {
  return raw
    .toLowerCase()
    .replace(/[^a-z0-9_-]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .replace(/-{2,}/g, '-')
    .slice(0, 48)
}

export function buildUniqueId(presetKey: string, model: string, name: string, existingIds: Set<string>): string {
  const modelPart = slugifyId(model.split('/').pop() ?? model)
  const prefix = presetKey && presetKey !== 'custom' ? slugifyId(presetKey) : ''
  const combined =
    prefix && modelPart
      ? modelPart === prefix || modelPart.startsWith(`${prefix}-`)
        ? modelPart
        : `${prefix}-${modelPart}`
      : modelPart || slugifyId(name) || 'custom-model'
  const baseCandidate = slugifyId(combined) || 'custom-model'
  const id = RESERVED_IDS.has(baseCandidate) ? `${baseCandidate}-custom` : baseCandidate
  if (!existingIds.has(id) && !RESERVED_IDS.has(id)) return id
  for (let i = 2; i <= 99; i++) {
    const next = `${id.slice(0, 56)}-${i}`
    if (!existingIds.has(next) && !RESERVED_IDS.has(next)) return next
  }
  return `${id.slice(0, 52)}-${Date.now().toString(36).slice(-4)}`
}

export function looksLocalHost(rawURL: string): boolean {
  try {
    const h = new URL(rawURL).hostname.toLowerCase()
    return (
      h === 'localhost' ||
      h === '127.0.0.1' ||
      h === '::1' ||
      h.endsWith('.local') ||
      h.endsWith('.internal') ||
      /^10\./.test(h) ||
      /^192\.168\./.test(h) ||
      /^172\.(1[6-9]|2\d|3[01])\./.test(h)
    )
  } catch {
    return false
  }
}
