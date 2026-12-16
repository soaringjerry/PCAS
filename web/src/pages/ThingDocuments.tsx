import { useRef, useState } from 'react'
import { useSearchParams } from 'react-router'
import { Ellipsis, FileText, Plus } from 'lucide-react'
import { Popover } from '../components/controls'
import { DocVersions } from '../components/DocVersions'
import { Markdown } from '../components/Markdown'
import { newId } from '../domain/ids'
import type { Thing } from '../domain/things'
import { formatAgo } from '../domain/time'
import type { Doc } from '../domain/types'
import { useStore } from '../store/context'
import { useArrive } from './useArrive'

/* ---------- Documents ---------- */

/** The row already shows the title; drop a leading heading that repeats it. */
function withoutTitle(doc: Doc): string {
  const [first, ...rest] = doc.body.split('\n')
  return first.replace(/^#+\s*/, '').trim() === doc.title.trim() ? rest.join('\n').trimStart() : doc.body
}

/** A heading on the first line names the document; a fresh one takes its first line. */
function titleFor(doc: Doc, body: string): string {
  const first = body.split('\n')[0].trim()
  if (/^#+\s/.test(first)) return first.replace(/^#+\s*/, '').slice(0, 40) || doc.title
  if (doc.title === '新文档' && first) return first.slice(0, 40)
  return doc.title
}

/** `asked` is the version a link pointed at: the row opens on its versions with that one picked. */
function DocRow({ doc, fresh, asked }: { doc: Doc; fresh: boolean; asked?: number }) {
  const { state, dispatch, dispatchUndoable } = useStore()
  const [open, setOpen] = useState(fresh || asked !== undefined)
  const [editing, setEditing] = useState(fresh)
  const [versions, setVersions] = useState(asked !== undefined)
  const [menu, setMenu] = useState(false)
  const more = useRef<HTMLButtonElement>(null)
  const row = useArrive<HTMLDivElement>(asked !== undefined)

  const [unsaved, setUnsaved] = useState(false)
  const editor = useRef<HTMLTextAreaElement>(null)

  // The editor closes only once the text is safely stored: a failed save
  // leaves it open with what was typed, to send again.
  const save = async (body: string) => {
    if (body === doc.body) { setUnsaved(false); setEditing(false); return }
    const ok = await dispatch({ type: 'updateDoc', id: doc.id, patch: { body, title: titleFor(doc, body) } })
    setUnsaved(!ok)
    if (ok) setEditing(false)
  }

  return (
    <div ref={row} className={`doc-row${open ? ' open' : ''}`}>
      <div className="doc-head">
        <button type="button" className="doc-open" aria-expanded={open} onClick={() => setOpen((v) => !v)}>
          <FileText size={15} />
          <span className="doc-name">{doc.title}</span>
          <span className="doc-meta">
            {doc.by === 'ai' || doc.by === 'deputy' ? '副手写的' : doc.by === 'secretary' ? '秘书写的' : '你写的'}
            {doc.version ? ` · 第 ${doc.version} 版` : ''} · {formatAgo(doc.updatedAt, state.settings.timezone ?? 'UTC')}
          </span>
        </button>
        <button ref={more} type="button" className="doc-more" aria-label={`文档「${doc.title}」的更多操作`} aria-expanded={menu} onClick={() => setMenu((v) => !v)}>
          <Ellipsis size={16} />
        </button>
        {menu && (
          <Popover anchor={more} onClose={() => setMenu(false)}>
            <div className="menu" role="menu">
              <button
                type="button"
                role="menuitem"
                className="menu-item danger"
                onClick={() => {
                  setMenu(false)
                  void dispatchUndoable({ type: 'deleteDoc', id: doc.id }, `删掉了「${doc.title}」`)
                }}
              >
                删除
              </button>
            </div>
          </Popover>
        )}
      </div>
      {open && unsaved && (
        <p className="form-error" role="alert">
          没保存上，你写的内容还在下面。
          <button type="button" className="fact add" onClick={() => editor.current && void save(editor.current.value)}>再保存一次</button>
        </p>
      )}
      {open && !fresh && (
        <div className="doc-versions">
          <button type="button" className="act-btn" aria-expanded={versions} onClick={() => setVersions((v) => !v)}>
            {versions ? '收起版本' : '版本'}
          </button>
          {versions && <DocVersions doc={doc} asked={asked} />}
        </div>
      )}
      {open &&
        !versions &&
        (editing ? (
          <textarea
            ref={editor}
            className="doc-editor"
            defaultValue={doc.body}
            aria-label={`${doc.title} 的内容`}
            placeholder="在这里写正文，离开就保存"
            autoFocus
            onBlur={(e) => void save(e.target.value)}
          />
        ) : (
          <div className="doc-body" role="textbox" tabIndex={0} aria-label={`${doc.title} 的内容`} onClick={() => setEditing(true)} onFocus={() => setEditing(true)}>
            <Markdown text={withoutTitle(doc) || '（空）'} />
          </div>
        ))}
    </div>
  )
}

/** The documents a thing produced, each one line until opened. */
export function Docs({ thing }: { thing: Thing }) {
  const { state, dispatch } = useStore()
  const [params] = useSearchParams()
  const askedDoc = params.get('doc')
  const askedVersion = Number(params.get('v')) || undefined
  const [fresh, setFresh] = useState<string>()
  const docs = state.docs.filter((d) => d.thingId === thing.id).sort((a, b) => b.updatedAt.localeCompare(a.updatedAt))
  const write = (
    <button
      type="button"
      className="doc-new"
      title="给这件事写一份文档，比如草稿、方案、清单"
      onClick={async () => {
        const at = new Date().toISOString()
        const id = newId()
        if (await dispatch({ type: 'createDoc', doc: { id, thingId: thing.id, title: '新文档', body: '', by: 'user', createdAt: at, updatedAt: at } })) setFresh(id)
      }}
    >
      <Plus size={14} aria-hidden />
      新建文档
    </button>
  )
  // With no documents yet, the block is just the line that starts one.
  if (docs.length === 0) return <div className="docs-empty">{write}</div>

  return (
    <section className="section">
      <div className="section-label">
        文档<span className="faint"> · {docs.length} 份</span>
      </div>
      <div className="group docs">
        {docs.map((d) => (
          <DocRow key={d.id === askedDoc ? `${d.id}@${askedVersion}` : d.id} doc={d} fresh={d.id === fresh} asked={d.id === askedDoc ? askedVersion : undefined} />
        ))}
        {write}
      </div>
    </section>
  )
}
