import { useState } from 'react'
import { Link } from 'react-router'
import { ArrowUpRight, CalendarDays, FileText, FolderKanban, Mail, MessageSquare, Sparkles, Upload } from 'lucide-react'
import type { EmailImportResult } from '../../domain/inputs'
import { api, apiUpload } from '../../store/api'
import { useStore } from '../../store/context'
import { useToast } from '../../store/toast'
import { ChatImportFlow, ImportList } from '../ChatImport'
import { FileDrop } from '../controls'
import { SideSheet } from '../Overlay'
import { Button, Progress, Switch, Tag } from '../ui'
import { isChatExport, sendArchive, useImports } from '../useImports'

/**
 * Single unified file & archive import hub for the entire PCAS product:
 * 1. ChatGPT / Claude / Telegram / WhatsApp / Yufolo archives + live batch import progress
 * 2. School / Project emails (.eml upload or quick paste) with automatic Studio preparation
 * 3. Calendar .ics files (upload or paste) straight into Conflict Radar at 0 LLM cost
 */
export function ImportCenterTab({ onImported, onDone }: { onImported?: () => void; onDone?: () => void }) {
  const { importText, importAttachment } = useStore()
  const toast = useToast()
  const imports = useImports()

  // 0. Plain text / notes quick paste (restores direct importText flow inside the unified drawer)
  const [textTitle, setTextTitle] = useState('')
  const [textBody, setTextBody] = useState('')
  const [textBusy, setTextBusy] = useState(false)

  // 1. Unified archive drop
  const [archiveBusy, setArchiveBusy] = useState(false)
  const [archiveSent, setArchiveSent] = useState<number | null>(null)
  const [archiveMsg, setArchiveMsg] = useState('')
  const [archiveErr, setArchiveErr] = useState('')
  const [archivePick, setArchivePick] = useState(0)
  const [chatFile, setChatFile] = useState<File | null>(null)

  // 2. Email -> Auto-Studio
  const [emailSubj, setEmailSubj] = useState('')
  const [emailFrom, setEmailFrom] = useState('')
  const [emailBody, setEmailBody] = useState('')
  const [emailAutoStudio, setEmailAutoStudio] = useState(true)
  const [emailBusy, setEmailBusy] = useState(false)
  const [emailResult, setEmailResult] = useState<EmailImportResult | null>(null)

  // 3. Calendar .ics quick import
  const [icsText, setIcsText] = useState('')
  const [icsBusy, setIcsBusy] = useState(false)
  const [icsMsg, setIcsMsg] = useState('')

  const handleArchiveFile = async (file: File) => {
    if (archiveBusy) return
    setArchivePick((n) => n + 1)
    setArchiveErr('')
    setArchiveMsg('')
    const lower = file.name.toLowerCase()
    if (lower.endsWith('.eml')) {
      await handleEmlFile(file)
      return
    }
    if (lower.endsWith('.ics')) {
      await handleIcsFile(file)
      return
    }
    if (isChatExport(file)) {
      setChatFile(file)
      return
    }
    if (/\.(pdf|png|jpe?g|webp|tiff|mp3|wav|m4a)$/i.test(lower)) {
      if (file.size > 20 * 1024 * 1024) {
        setArchiveErr('附件上限为 20 MB。')
        return
      }
      setArchiveBusy(true)
      try {
        if (await importAttachment(file)) {
          setArchiveMsg(`「${file.name}」已保存并进入后台解析。`)
          toast.show('附件已导入')
          onImported?.()
        }
      } catch (e) {
        setArchiveErr(e instanceof Error ? e.message : '导入附件失败')
      } finally {
        setArchiveBusy(false)
      }
      return
    }
    setArchiveBusy(true)
    try {
      const result = await sendArchive<{ gaps?: string[] }>('/v1/connectors/archive', file, '导入', (done, total) => setArchiveSent(total ? done / total : null))
      const msg = result.gaps?.join('；') || `「${file.name}」已收到，原文已保存并进入后台整理。`
      setArchiveMsg(msg)
      toast.show('文件已导入')
      imports.reload()
      onImported?.()
    } catch (e) {
      setArchiveErr(e instanceof Error ? e.message : '导入失败')
    } finally {
      setArchiveSent(null)
      setArchiveBusy(false)
    }
  }

  const submitPlainText = async () => {
    const text = textBody.trim()
    if (!text) return
    setTextBusy(true)
    try {
      const ok = await importText(textTitle.trim() || '导入资料', text)
      if (!ok) return
      setTextTitle('')
      setTextBody('')
      toast.show('已导入资料，后台开始整理')
      onImported?.()
      onDone?.()
    } finally {
      setTextBusy(false)
    }
  }

  const handleEmlFile = async (file: File) => {
    setEmailBusy(true)
    try {
      const fd = new FormData()
      fd.append('file', file)
      fd.append('autoCreateStudio', emailAutoStudio ? 'true' : 'false')
      const res = await apiUpload<EmailImportResult>('/v1/connectors/email/import', fd)
      setEmailResult(res)
      toast.show(res.projectId ? `已导入邮件并自动建好工作室《${res.proposal.projectTitle}》` : '邮件已导入记忆库')
      onImported?.()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '导入 .eml 邮件失败')
    } finally {
      setEmailBusy(false)
    }
  }

  const submitEmailPaste = async () => {
    if (!emailSubj.trim() && !emailBody.trim()) {
      toast.show('请填写邮件主题或粘贴正文')
      return
    }
    setEmailBusy(true)
    try {
      const res = await api<EmailImportResult>('/v1/connectors/email/import', {
        subject: emailSubj.trim(),
        from: emailFrom.trim(),
        body: emailBody.trim(),
        autoCreateStudio: emailAutoStudio,
      })
      setEmailResult(res)
      setEmailSubj('')
      setEmailFrom('')
      setEmailBody('')
      toast.show(res.projectId ? `已自动建好工作室《${res.proposal.projectTitle}》` : '邮件已导入记忆库')
      onImported?.()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '导入邮件失败')
    } finally {
      setEmailBusy(false)
    }
  }

  const handleIcsFile = async (file: File) => {
    setIcsBusy(true)
    setIcsMsg('')
    try {
      const fd = new FormData()
      fd.append('file', file)
      fd.append('timezone', Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC')
      const res = await apiUpload<{ imported: number; conflicts?: unknown[] }>('/v1/connectors/calendar/import', fd)
      const msg = `已导入 ${res.imported} 条日历日程${res.conflicts?.length ? `，检测到 ${res.conflicts.length} 处时间冲突` : '，暂未发现冲突'}`
      setIcsMsg(msg)
      toast.show(msg)
      onImported?.()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '导入 .ics 日历失败')
    } finally {
      setIcsBusy(false)
    }
  }

  const submitIcsPaste = async () => {
    if (!icsText.trim()) return
    setIcsBusy(true)
    setIcsMsg('')
    try {
      const res = await api<{ imported: number; conflicts?: unknown[] }>('/v1/connectors/calendar/import', {
        ics: icsText,
        timezone: Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC',
      })
      const msg = `已导入 ${res.imported} 条日历日程${res.conflicts?.length ? `，检测到 ${res.conflicts.length} 处时间冲突` : ''}`
      setIcsMsg(msg)
      setIcsText('')
      toast.show(msg)
      onImported?.()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '解析 ICS 内容失败')
    } finally {
      setIcsBusy(false)
    }
  }

  return (
    <div className="stack">
      {/* 1. Universal Smart Dropzone */}
      <section className="in-card in-card-featured">
        <div className="in-card-head">
          <div className="in-card-title">
            <span className="in-icon-badge"><Upload size={17} /></span>
            <div>
              <h2>智能文件与归档导入（自动识别格式）</h2>
              <p className="small muted">全站唯一导入入口：直接拖入 ChatGPT/Claude ZIP、Telegram JSON、WhatsApp TXT、Yufolo 转录（.srt/.vtt/.json）、邮件 .eml 或日历 .ics。</p>
            </div>
          </div>
          <div className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
            <Tag tone="info">AI 聊天</Tag>
            <Tag tone="info">IM / 转录</Tag>
            <Tag tone="info">.eml / .ics</Tag>
          </div>
        </div>

        <FileDrop
          key={archivePick}
          file={null}
          accept=".zip,.json,.jsonl,.txt,.md,.srt,.vtt,.eml,.ics,.pdf,.png,.jpg,.jpeg,.webp,.tiff,.mp3,.wav,.m4a"
          hint="拖拽归档、聊天导出、PDF/图片/音频、.eml 邮件或 .ics 日历到这里，系统自动识别通道"
          onClear={() => {}}
          onFile={(file) => void handleArchiveFile(file)}
        />
        {archiveSent !== null && <Progress value={archiveSent} />}
        {archiveErr && <p className="form-error" role="alert">{archiveErr}</p>}
        {archiveMsg && <p className="in-status-note" role="status">{archiveMsg}</p>}

        {chatFile && (
          <SideSheet title="预览并导入聊天记录" onClose={() => setChatFile(null)}>
            <ChatImportFlow
              file={chatFile}
              onCancel={() => setChatFile(null)}
              onStarted={() => {
                setChatFile(null)
                imports.reload()
                onImported?.()
              }}
            />
          </SideSheet>
        )}

        <div style={{ marginTop: 12 }}>
          <ImportList imports={imports} />
        </div>
      </section>

      {/* 1.5. Plain Text / Notes Paste */}
      <section className="in-card">
        <div className="in-card-head">
          <div className="in-card-title">
            <span className="in-icon-badge"><FileText size={16} /></span>
            <div>
              <h3>粘贴文字或笔记</h3>
              <p className="tiny muted">直接贴入文章、纪要或任意长文本，保留原文并进入后台检索与整理。</p>
            </div>
          </div>
        </div>
        <div className="stack-sm">
          <label className="field">
            <span className="tiny muted">标题</span>
            <input
              className="input"
              placeholder="例如：项目会议纪要、读书摘录…"
              value={textTitle}
              onChange={(e) => setTextTitle(e.target.value)}
            />
          </label>
          <label className="field">
            <span className="tiny muted">原文</span>
            <textarea
              className="textarea"
              rows={4}
              placeholder="粘贴你想保存并让助手随时查到的原文内容…"
              value={textBody}
              onChange={(e) => setTextBody(e.target.value)}
            />
          </label>
          <div className="row" style={{ justifyContent: 'flex-end' }}>
            <Button size="sm" variant="primary" disabled={textBusy || !textBody.trim()} onClick={() => void submitPlainText()}>
              导入
            </Button>
          </div>
        </div>
      </section>

      {/* 2. Quick Two-Column Specialized Importers: School Email -> Studio & Calendar ICS */}
      <div className="in-two-col">
        <section className="in-card">
          <div className="in-card-head">
            <div className="in-card-title">
              <span className="in-icon-badge"><Mail size={16} /></span>
              <div>
                <h3>作业 / 项目邮件快速导入</h3>
                <p className="tiny muted">粘贴或上传 `.eml`，自动识别截止日期与工作量并一键筹备工作室。</p>
              </div>
            </div>
          </div>

          <div className="stack-sm">
            <label className="field">
              <span className="tiny muted">邮件主题</span>
              <input
                className="input"
                placeholder="例如：COMP3121 Assignment 2 — due in 7 days"
                value={emailSubj}
                onChange={(e) => setEmailSubj(e.target.value)}
              />
            </label>
            <label className="field">
              <span className="tiny muted">发件人（可选）</span>
              <input
                className="input"
                placeholder="prof@university.edu"
                value={emailFrom}
                onChange={(e) => setEmailFrom(e.target.value)}
              />
            </label>
            <label className="field">
              <span className="tiny muted">邮件正文</span>
              <textarea
                className="textarea"
                rows={4}
                placeholder="粘贴课程作业通知、项目说明或需求邮件正文…"
                value={emailBody}
                onChange={(e) => setEmailBody(e.target.value)}
              />
            </label>
            <div className="spread" style={{ gap: 10, flexWrap: 'wrap' }}>
              <div className="row" style={{ gap: 8 }}>
                <Switch label="自动建工作室" checked={emailAutoStudio} onChange={setEmailAutoStudio} />
                <span className="small">识别到作业/项目时自动建工作室</span>
              </div>
              <Button size="sm" variant="primary" disabled={emailBusy} onClick={() => void submitEmailPaste()}>
                <Sparkles size={13} /> 导入并自动准备
              </Button>
            </div>

            {emailResult && (
              <div className="callout stack-sm">
                <div className="row" style={{ gap: 6 }}>
                  <FolderKanban size={15} />
                  <strong>{emailResult.proposal.detected ? emailResult.proposal.projectTitle : emailResult.email.subject}</strong>
                </div>
                <p className="tiny muted" style={{ margin: 0 }}>{emailResult.proposal.reason}</p>
                {emailResult.projectId && (
                  <Link className="btn btn-primary btn-sm" to={`/t/${emailResult.projectId}`}>
                    打开自动建好的工作室 <ArrowUpRight size={13} />
                  </Link>
                )}
              </div>
            )}
          </div>
        </section>

        <section className="in-card">
          <div className="in-card-head">
            <div className="in-card-title">
              <span className="in-icon-badge"><CalendarDays size={16} /></span>
              <div>
                <h3>日历 ICS 快速导入（0 Token）</h3>
                <p className="tiny muted">直接粘贴 `.ics` 文本或上传文件，即时写入日程并触发冲突雷达。</p>
              </div>
            </div>
          </div>

          <div className="stack-sm">
            <label className="field">
              <span className="tiny muted">粘贴 ICS 日历内容</span>
              <textarea
                className="textarea mono"
                rows={6}
                placeholder={'BEGIN:VCALENDAR\nBEGIN:VEVENT\nSUMMARY:COMP3121 Lecture\nDTSTART:20261210T020000Z\nDTEND:20261210T040000Z\nEND:VEVENT\nEND:VCALENDAR'}
                value={icsText}
                onChange={(e) => setIcsText(e.target.value)}
              />
            </label>
            <div className="spread" style={{ gap: 8 }}>
              <label className="btn btn-quiet btn-sm" style={{ cursor: 'pointer' }}>
                <MessageSquare size={13} /> 选择 .ics 文件
                <input
                  type="file"
                  accept=".ics,text/calendar"
                  className="visually-hidden"
                  onChange={(e) => {
                    const f = e.target.files?.[0]
                    if (f) void handleIcsFile(f)
                    e.target.value = ''
                  }}
                />
              </label>
              <Button size="sm" variant="primary" disabled={icsBusy || !icsText.trim()} onClick={() => void submitIcsPaste()}>
                导入日历并检测冲突
              </Button>
            </div>
            {icsMsg && <p className="in-status-note" role="status">{icsMsg}</p>}
          </div>
        </section>
      </div>
    </div>
  )
}
