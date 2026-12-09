import { useEffect, useRef, useState } from 'react'
import { api, apiUpload } from '../store/api'
import { useToast } from '../store/toast'

/**
 * Reusable browser microphone voice memo hook for Secretary composers.
 * Uses the recorder's native MIME type (works on Chromium webm & Safari mp4),
 * guarantees stream cleanup on unmount, logs a 0-LLM audio_session signal,
 * and delivers transcribed text directly into the current composer.
 */
export function useVoiceMemo(onText: (text: string) => void) {
  const toast = useToast()
  const [recording, setRecording] = useState(false)
  const [transcribing, setTranscribing] = useState(false)
  const recorderRef = useRef<MediaRecorder | null>(null)
  const streamRef = useRef<MediaStream | null>(null)
  const chunksRef = useRef<Blob[]>([])
  const mountedRef = useRef(true)
  const onTextRef = useRef(onText)

  useEffect(() => {
    onTextRef.current = onText
  }, [onText])

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
      if (recorderRef.current && recorderRef.current.state !== 'inactive') {
        try {
          recorderRef.current.stop()
        } catch {
          // Ignore teardown errors on already-stopped recorder.
        }
      }
      streamRef.current?.getTracks().forEach((t) => t.stop())
      streamRef.current = null
    }
  }, [])

  const toggle = async () => {
    if (transcribing) return
    if (recording) {
      recorderRef.current?.stop()
      setRecording(false)
      return
    }
    if (!navigator.mediaDevices?.getUserMedia || typeof MediaRecorder === 'undefined') {
      toast.show('当前浏览器不支持麦克风录音')
      return
    }
    try {
      const stream = await navigator.mediaDevices.getUserMedia({ audio: true })
      streamRef.current = stream
      const mr = new MediaRecorder(stream)
      chunksRef.current = []
      mr.ondataavailable = (ev) => {
        if (ev.data.size > 0) chunksRef.current.push(ev.data)
      }
      mr.onstop = async () => {
        stream.getTracks().forEach((t) => t.stop())
        streamRef.current = null
        if (!mountedRef.current || chunksRef.current.length === 0) return
        const mime = mr.mimeType || 'audio/webm'
        const ext = mime.includes('mp4') ? 'm4a' : mime.includes('ogg') ? 'ogg' : 'webm'
        const blob = new Blob(chunksRef.current, { type: mime })
        setTranscribing(true)
        try {
          await api('/v1/signals', { kind: 'audio_session', payload: { bytes: blob.size } }).catch(() => undefined)
          const fd = new FormData()
          fd.append('audio', blob, `voice-memo.${ext}`)
          const tr = await apiUpload<{ text?: string; configured?: boolean }>('/v1/workspace/transcribe', fd)
          if (!mountedRef.current) return
          if (tr.text?.trim()) {
            onTextRef.current(tr.text.trim())
            toast.show('语音已转写到输入框')
          } else if (tr.configured === false) {
            toast.show('已记录语音片段（未配置转写模型）')
          } else {
            toast.show('未识别到清晰语音，请再试一次')
          }
        } catch (e) {
          if (mountedRef.current) toast.show(e instanceof Error ? e.message : '语音转写失败')
        } finally {
          if (mountedRef.current) setTranscribing(false)
        }
      }
      recorderRef.current = mr
      mr.start()
      setRecording(true)
    } catch {
      toast.show('未能获取麦克风权限')
    }
  }

  return { recording, transcribing, toggle }
}
