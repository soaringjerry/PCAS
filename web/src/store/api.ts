export class APIError extends Error {
  status: number
  /** The server's error code, e.g. `changed_since`. */
  code?: string
  constructor(status: number, message: string, code?: string) { super(message); this.status = status; this.code = code }
}
const messages: Record<string, string> = {
  unauthorized: '请先登录 PCAS', version_conflict: '数据已在其他窗口或后台更新。已刷新，请检查后重试。',
  daily_budget_exceeded: '超过每日预算，可在设置中调整。', capability_not_configured: '服务尚未配置或登录，请检查设置。',
  invalid_input: '内容或状态不符合要求，请检查输入。', reimport_blocked: '这份内容已删除并阻止重新导入。',
  invalid_timezone: '时区无法识别，请选择有效的 IANA 时区（例如 Australia/Melbourne）。',
  telegram_token_invalid: 'token 不对，请从 BotFather 重新复制',
  telegram_webhook_active: '这个 bot 设置过 webhook，请换一个 bot 或先删除 webhook',
  telegram_no_chat: '请先在 Telegram 里给你的 bot 发一句话，再保存',
  telegram_send_failed: '测试消息没发出去，请检查 chat ID',
  forbidden: '没有此操作的权限。', not_found: '记录已不存在，请刷新后重试。',
  newer_action: '后面还有改动，请先撤销它',
  changed_since: '这件事之后又改过，没法直接撤销。', work_started: '副手已经开始做了，没法撤销。', already_undone: '已经撤销过了。',
  expired: '超过 30 天或相关资料已删除，无法撤销',
  google_oauth_not_configured: '请先填写 Google OAuth Client ID 与 Client Secret 并保存，或配置服务端环境变量。',
  google_not_connected: '尚未连接 Google 账号，请先点击「使用 Google 登录并连接 Gmail」。',
  google_token_refresh_failed: 'Google 授权令牌已失效，请重新点击「使用 Google 登录」重新授权。',
  gmail_fetch_failed: '读取 Gmail 邮件失败，请检查网络连接或确认 Google Cloud 已启用 Gmail API。',
  already_running: '当前已有同类后台分析任务正在进行中，请稍候片刻再试。',
  rate_limited: '操作频率达到上限，请稍后再试。',
  provider_unavailable: '当前未配置可用的生产 AI 模型，请先在「接入 / 设置」中配置。',
  curiosity_disabled: '请先开启好奇心沙盒开关后再试。',
}
export async function api<T>(path: string, body?: unknown, method?: string, init?: { signal?: AbortSignal }): Promise<T> {
  const response = await fetch(path, {
    method: method ?? (body === undefined ? 'GET' : 'POST'), credentials: 'same-origin',
    signal: init?.signal,
    headers: { ...(body === undefined ? {} : { 'Content-Type': 'application/json' }),
      ...(path === '/v1/workspace' ? { 'X-PCAS-Timezone': Intl.DateTimeFormat().resolvedOptions().timeZone } : {}) },
    body: body === undefined ? undefined : JSON.stringify(body, (_key, value) => value === undefined ? null : value),
  })
  const value = await response.json().catch(() => ({}))
  if (!response.ok) {
    const serverMsg = typeof value.message === 'string' && value.message.trim() ? value.message.trim() : undefined
    throw new APIError(
      response.status,
      serverMsg ?? messages[value.error] ?? '服务暂时不可用，操作没有确认保存。',
      typeof value.error === 'string' ? value.error : undefined,
    )
  }
  return value as T
}
/**
 * The workspace as it is now, or nothing when it is still what `etag` named.
 * The server answers an unchanged workspace with no body, which is most polls.
 */
export async function readWorkspace<T>(etag?: string): Promise<{ state: T; etag?: string } | undefined> {
  const response = await fetch('/v1/workspace', {
    credentials: 'same-origin',
    headers: { 'X-PCAS-Timezone': Intl.DateTimeFormat().resolvedOptions().timeZone, ...(etag ? { 'If-None-Match': etag } : {}) },
  })
  if (response.status === 304) return undefined
  const value = await response.json().catch(() => ({}))
  if (!response.ok) throw new APIError(response.status, messages[value.error] ?? '服务暂时不可用，操作没有确认保存。', typeof value.error === 'string' ? value.error : undefined)
  return { state: value as T, etag: response.headers.get('ETag') ?? undefined }
}
export async function apiUpload<T>(path: string, formData: FormData): Promise<T> {
  const response = await fetch(path, {
    method: 'POST',
    credentials: 'same-origin',
    body: formData,
  })
  const value = await response.json().catch(() => ({}))
  if (!response.ok) {
    throw new APIError(
      response.status,
      messages[value.error] ?? (typeof value.message === 'string' && value.message ? value.message : undefined) ?? '上传或处理失败，请检查文件格式与大小。',
      typeof value.error === 'string' ? value.error : undefined,
    )
  }
  return value as T
}

export function triggerBlobDownload(blob: Blob, filename: string) {
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  a.style.display = 'none'
  document.body.appendChild(a)
  a.click()
  document.body.removeChild(a)
  window.setTimeout(() => URL.revokeObjectURL(url), 1000)
}

export async function downloadExport(training = false, confirmedOnly = false) {
  const response = await fetch(`/v1/workspace/export?training=${training}&confirmedOnly=${confirmedOnly}`, { credentials: 'same-origin' })
  if (!response.ok) throw new APIError(response.status, response.status === 401 ? messages.unauthorized : '导出失败，请重新登录后重试')
  triggerBlobDownload(await response.blob(), training ? 'pcas-training.jsonl' : 'pcas-export.json')
}
