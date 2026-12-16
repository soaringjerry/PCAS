import { memoryCategoryLabel } from '../domain/labels'
import type { Memory } from '../domain/types'

export const hasEventTime = (m: Memory) => Boolean(m.eventFrom && m.eventPrecision && m.eventPrecision !== 'unknown')
/** What a memory is, once it has been sorted; nothing before that. */
export const categoryOf = (m: Memory) => (m.category && m.category !== 'unknown' ? memoryCategoryLabel[m.category] : undefined)
