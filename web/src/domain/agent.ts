export function parseChecklist(output: string): string[] {
  return output
    .split('\n')
    .map((l) => l.match(/^\s*- \[[ x]\]\s+(.+)$/)?.[1]?.trim())
    .filter((l): l is string => Boolean(l))
}
