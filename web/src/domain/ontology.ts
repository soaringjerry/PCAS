export interface EntityKindMeta {
  label: string
  color: string
  bg: string
}

/** Single source of truth for knowledge-graph & ontology entity types across the app. */
export const ENTITY_KIND_META: Record<string, EntityKindMeta> = {
  me: { label: '我的核心', color: '#4f46e5', bg: '#eef2ff' },
  area: { label: '领域', color: '#7c3aed', bg: '#f5f3ff' },
  project: { label: '项目', color: '#2563eb', bg: '#eff6ff' },
  person: { label: '人物', color: '#059669', bg: '#ecfdf5' },
  place: { label: '地点', color: '#d97706', bg: '#fffbeb' },
  topic: { label: '话题', color: '#0891b2', bg: '#ecfeff' },
  organization: { label: '机构', color: '#64748b', bg: '#f1f5f9' },
}

export const MEMORY_LAYER_META: Record<string, { label: string; color: string; desc: string }> = {
  semantic: { label: '长期事实', color: '#2563eb', desc: '身份、规则、偏好与稳定事实' },
  episodic: { label: '经历进展', color: '#059669', desc: '事件、会议、计划与阶段推进' },
  reference: { label: '参考资料', color: '#64748b', desc: '外部引述、文章与临时参考' },
}

export const EDITABLE_ENTITY_KINDS: Array<{ value: string; label: string }> = [
  { value: 'project', label: '项目 / 课程' },
  { value: 'area', label: '长期领域' },
  { value: 'person', label: '人物' },
  { value: 'place', label: '地点' },
  { value: 'topic', label: '话题' },
]
