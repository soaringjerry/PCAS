import { useState } from 'react'
import { Compass, Layers, MapPin, User } from 'lucide-react'
import { formatHitPct, type Situation } from '../domain/team'
import { api } from '../store/api'
import { useShell } from '../store/shell'
import { useToast } from '../store/toast'
import { SideSheet } from './Overlay'
import { Button, Fold, Spinner, Tag } from './ui'

function SituationBody({ situation, onClose }: { situation: Situation; onClose: () => void }) {
  const { refreshSituation } = useShell()
  const toast = useToast()

  const [identitySummary, setIdentitySummary] = useState(situation.pin.identitySummary ?? '')
  const [locationPin, setLocationPin] = useState(situation.pin.locationPin ?? '')
  const [focusPin, setFocusPin] = useState(situation.pin.focusPin ?? '')
  const [saving, setSaving] = useState(false)

  const save = async () => {
    setSaving(true)
    try {
      await api(
        '/v1/workspace/situation',
        {
          identitySummary: identitySummary.trim(),
          locationPin: locationPin.trim(),
          focusPin: focusPin.trim(),
        },
        'PUT',
      )
      await refreshSituation()
      toast.show('已同步此刻现场，全团队成员已实时知晓')
      onClose()
    } catch (e) {
      toast.show(e instanceof Error ? e.message : '保存此刻现场失败')
    } finally {
      setSaving(false)
    }
  }

  return (
    <>
      <div className="playbook-section">
        <h3>团队成员协作时会参考的此刻现场</h3>
        <div className="dossier-meta-grid" style={{ marginBottom: 0 }}>
          <div className="dossier-cell">
            <div className="dossier-cell-label"><User size={12} /> 我是谁 {situation.who.pinned && <Tag tone="accent">已设定</Tag>}</div>
            <div className="dossier-cell-value">{situation.who.summary}</div>
            <div className="small muted" style={{ marginTop: 4 }}>来源：{situation.who.source}</div>
          </div>
          <div className="dossier-cell">
            <div className="dossier-cell-label"><MapPin size={12} /> 我在哪 {situation.where.pinned && <Tag tone="accent">已设定</Tag>}</div>
            <div className="dossier-cell-value">{situation.where.summary}</div>
            <div className="small muted" style={{ marginTop: 4 }}>本地时间：{situation.localTime}</div>
          </div>
          <div className="dossier-cell">
            <div className="dossier-cell-label"><Compass size={12} /> 我在干什么 {situation.what.pinned && <Tag tone="accent">已设定</Tag>}</div>
            <div className="dossier-cell-value">{situation.what.summary}</div>
            <div className="small muted" style={{ marginTop: 4 }}>来源：{situation.what.source}</div>
          </div>
        </div>
      </div>

      <div className="playbook-section">
        <h3>手动调整或纠偏（留空则自动从记忆、常用地点与日程推导）</h3>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
          <div className="playbook-field">
            <label htmlFor="sit-who">我是谁（身份与长期风格偏好）</label>
            <textarea
              id="sit-who"
              rows={2}
              maxLength={600}
              value={identitySummary}
              placeholder="例如：在悉尼读计算机，平时用 Go/TypeScript，喜欢先给结论表格、少写废话"
              onChange={(e) => setIdentitySummary(e.target.value)}
            />
          </div>
          <div className="playbook-field">
            <label htmlFor="sit-where">我在哪（此刻所在地点）</label>
            <input
              id="sit-where"
              maxLength={160}
              value={locationPin}
              placeholder="例如：悉尼大学图书馆 3F / 在家书房 / 机场候机"
              onChange={(e) => setLocationPin(e.target.value)}
            />
          </div>
          <div className="playbook-field">
            <label htmlFor="sit-what">我在干什么（此刻首要焦点）</label>
            <input
              id="sit-what"
              maxLength={240}
              value={focusPin}
              placeholder="例如：正在冲刺 CS101 期末项目，今天优先把实验报告写完"
              onChange={(e) => setFocusPin(e.target.value)}
            />
          </div>
        </div>
        <div className="row" style={{ marginTop: 12, justifyContent: 'flex-end', gap: 8 }}>
          <Button variant="quiet" onClick={onClose}>取消</Button>
          <Button variant="primary" disabled={saving} onClick={() => void save()}>
            {saving ? '同步中…' : '同步给全团队'}
          </Button>
        </div>
      </div>

      <div className="playbook-section" style={{ padding: 0, overflow: 'hidden' }}>
        <Fold
          title={<span style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}><Layers size={14} /> 技术详情：三层上下文缓存布局</span>}
          summary={`稳定前缀占比 ${formatHitPct(situation.cache.stablePrefixRatio)}`}
        >
          <p className="small muted" style={{ marginTop: 0, marginBottom: 10 }}>
            L1 + L2 按版本号与固定排序冻结，连续协作时可直接命中模型 Prompt Cache；易变的当前时间与位置放在最末尾 L3，兼顾准确度与调用成本。
          </p>
          <div className="cache-layers">
            {[situation.cache.l1, situation.cache.l2, situation.cache.l3].map((layer) => (
              <div key={layer.tier} className="cache-layer-card">
                <div className="cache-layer-head">
                  <span>
                    <span className={`cache-tier-tag ${layer.tier}`}>{layer.tier}</span>
                    {layer.label}
                  </span>
                  <span className="muted" style={{ fontWeight: 500, fontFamily: 'var(--mono)', fontSize: 11 }}>
                    ~{layer.approxTokens} tok · #{layer.hash}
                  </span>
                </div>
                <div className="cache-layer-meta">{layer.stability}</div>
              </div>
            ))}
          </div>
        </Fold>
      </div>
    </>
  )
}

/** Displays and lets the owner pin "我是谁 · 我在哪 · 我在干什么",
 *  with the technical L1/L2/L3 Prompt Cache structure folded by default. */
export function SituationSheet({ onClose }: { onClose: () => void }) {
  const { situation } = useShell()
  return (
    <SideSheet title="此刻现场 · 团队眼中的你" className="playbook-sheet" onClose={onClose}>
      {!situation ? (
        <div className="row" style={{ padding: 24, justifyContent: 'center' }}>
          <Spinner />
          <span>正在读取现场状态…</span>
        </div>
      ) : (
        <SituationBody key={situation.pin.updatedAt ?? 'default'} situation={situation} onClose={onClose} />
      )}
    </SideSheet>
  )
}
