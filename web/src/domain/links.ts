export function safeHref(url: string): string | null {
  const trimmed = url.trim()
  if (/^https?:\/\/[^\s]+$/i.test(trimmed)) return trimmed
  return null
}
