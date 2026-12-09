import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { useMatch, useNavigate } from 'react-router'
import { Activity, BookOpen, Compass, FolderPlus, House, Lightbulb, ListPlus, PenLine, Radio, Settings, Upload, Users } from 'lucide-react'
import { newId } from '../domain/ids'
import { allThings, findThing, isOpenTask, thingProjectId, thingTitle } from '../domain/things'
import { useStore } from '../store/context'
import { useMemorySearch } from '../store/memories'
import { useShell } from '../store/shell'
import { useToast } from '../store/toast'
import { KindLabel } from './Marks'

interface Entry {
  key: string
  group: string
  icon?: ReactNode
  label: ReactNode
  text: string
  hint?: string
  run: () => void
}

/** One box, Spotlight-style: find, create, or go. */
export function CommandPalette({ onClose }: { onClose: () => void }) {
  const { state, dispatch } = useStore()
  const { openImport, openPlaybook, openSituation } = useShell()
  const navigate = useNavigate()
  const toast = useToast()
  const match = useMatch('/t/:id')
  const current = findThing(state, match?.params.id ?? '')
  const [query, setQuery] = useState('')
  const [active, setActive] = useState(0)
  const listRef = useRef<HTMLDivElement | null>(null)
  const q = query.trim()
  const qLower = q.toLowerCase()
  // The snapshot holds only the latest memories; an older one is found by asking for it.
  const found = useMemorySearch(q, 3)

  const entries = useMemo<Entry[]>(() => {
    const done = (fn: () => void | Promise<void>) => async () => {
      await fn()
      onClose()
    }
    const go = (to: string) => done(() => navigate(to))

    const nav: Entry[] = [
      { key: 'home', group: '前往', icon: <House size={16} />, label: '首页 · 今日开工台', text: '大厅 首页 今日 home', run: go('/') },
      { key: 'lib', group: '前往', icon: <BookOpen size={16} />, label: '知识库', text: '知识库 资料库 记忆 知识图谱 知识目录 来源 library graph', run: go('/library') },
      { key: 'inputs', group: '前往', icon: <Radio size={16} />, label: '外部接入 · Gmail 与日历', text: '接入 邮件 gmail 日历 冲突 yufolo im 手机 定位 围栏 inputs', run: go('/inputs') },
      { key: 'obs', group: '前往', icon: <Activity size={16} />, label: '观察面板', text: '观察 观察面板 动态 交办 花费 调用 后台 恢复 访问策略 observe', run: go('/observe') },
      { key: 'set', group: '前往', icon: <Settings size={16} />, label: '设置', text: '设置 额度 模型 多模型池 路由 提醒 团队 训练数据 settings models', run: go('/settings') },
      { key: 'act-import', group: '快捷动作', icon: <Upload size={16} />, label: '导入文件与归档', text: '导入 文件 chatgpt claude eml ics zip import', run: done(() => openImport()) },
      { key: 'act-team', group: '快捷动作', icon: <Users size={16} />, label: '团队与岗位说明书', text: '团队 角色 岗位 说明书 掌门人 阿序 team playbook', run: done(() => openPlaybook('secretary')) },
      { key: 'act-sit', group: '快捷动作', icon: <Compass size={16} />, label: '调整此刻现场', text: '此刻 现场 位置 我在哪 专注 situation', run: done(() => openSituation()) },
    ]

    const observeSubNav: Entry[] = [
      { key: 'obs-orders', group: '前往', icon: <Activity size={16} />, label: '观察面板 · 交办记录', text: '交办 委托 执行 记录 orders', run: go('/observe?view=orders') },
      { key: 'obs-usage', group: '前往', icon: <Activity size={16} />, label: '观察面板 · 花费与调用', text: '花费 费用 趋势 调用 用量 token usage cost', run: go('/observe?tab=usage') },
      { key: 'obs-tidy', group: '前往', icon: <Activity size={16} />, label: '观察面板 · 自动收拾', text: '收拾 日期复查 自动建项 放回 tidy cleanup', run: go('/observe?view=tidy') },
      { key: 'obs-bg', group: '前往', icon: <Activity size={16} />, label: '观察面板 · 后台与恢复', text: '后台 恢复 队列 失败 延后 限额 输入覆盖 background', run: go('/observe?tab=background') },
      { key: 'obs-mem', group: '前往', icon: <Activity size={16} />, label: '观察面板 · 访问与策略', text: '记忆权重 活跃度 权限 模型可见 访问 策略 memory access', run: go('/observe?tab=memory') },
    ]

    if (!q) {
      const recent = allThings(state)
        .filter((t) => (t.kind === 'project' ? t.item.status === 'active' : t.kind === 'task' ? isOpenTask(t.item) : t.item.status === 'active' || t.item.status === 'awakened'))
        .sort((a, b) => b.item.updatedAt.localeCompare(a.item.updatedAt))
        .slice(0, 5)
        .map((t) => ({
          key: `recent:${t.id}`,
          group: '最近进行中',
          icon: <KindLabel kind={t.kind} bare />,
          label: thingTitle(t),
          text: '',
          run: go(`/t/${t.id}`),
        }))
      return [...nav, ...recent]
    }

    const projectId = current ? (current.kind === 'project' ? current.id : thingProjectId(current)) : undefined
    const create: Entry[] = [
      {
        key: 'capture',
        group: '新建',
        icon: <PenLine size={16} />,
        label: <>记下“{q}”</>,
        text: q,
        hint: '后台会整理',
        run: done(async () => {
          if (!await dispatch({ type: 'capture', text: q })) return
          toast.show('记下了')
        }),
      },
      {
        key: 'task',
        group: '新建',
        icon: <ListPlus size={16} />,
        label: `待办「${q}」`,
        text: q,
        run: done(async () => {
          if (!await dispatch({ type: 'addTask', title: q, projectId })) return
          toast.show('加好了')
        }),
      },
      {
        key: 'idea',
        group: '新建',
        icon: <Lightbulb size={16} />,
        label: `想法「${q}」`,
        text: q,
        run: done(async () => {
          const id = newId()
          if (!await dispatch({ type: 'addIdea', id, title: q, projectId })) return
          navigate(`/t/${id}`)
        }),
      },
      {
        key: 'project',
        group: '新建',
        icon: <FolderPlus size={16} />,
        label: `项目「${q}」`,
        text: q,
        run: done(async () => {
          const id = newId()
          if (!await dispatch({ type: 'addProject', id, name: q })) return
          navigate(`/t/${id}`)
        }),
      },
    ]
    const things = allThings(state)
      .filter((t) => thingTitle(t).toLowerCase().includes(qLower))
      .slice(0, 6)
      .map((t) => ({ key: t.id, group: '事情', icon: <KindLabel kind={t.kind} bare />, label: thingTitle(t), text: '', run: go(`/t/${t.id}`) }))
    const memories = found
      .map((m) => ({ key: m.id, group: '记忆', label: m.text, text: '', run: go(`/library?m=${m.id}`) }))
    const commands = [...nav, ...observeSubNav].filter((c) => c.text.toLowerCase().includes(qLower))
    return [...things, ...commands, ...create, ...memories]
  }, [q, qLower, state, found, current, dispatch, navigate, onClose, openImport, openPlaybook, openSituation, toast])

  const selected = Math.min(active, entries.length - 1)

  useEffect(() => {
    const activeEl = listRef.current?.querySelector<HTMLElement>('.palette-item.on')
    activeEl?.scrollIntoView({ block: 'nearest' })
  }, [selected])

  return (
    <>
      <div className="scrim palette-scrim" onClick={onClose} />
      <div className="palette" role="dialog" aria-modal="true" aria-label="搜索">
        <div className="palette-input">
          <PenLine size={18} className="faint" />
          <input
            autoFocus
            value={query}
            placeholder="搜索，或者直接写一句记下来"
            aria-label="搜索"
            onChange={(e) => {
              setQuery(e.target.value)
              setActive(0)
            }}
            onKeyDown={(e) => {
              if (e.key === 'Escape') onClose()
              if (e.key === 'ArrowDown') {
                e.preventDefault()
                setActive((i) => Math.min(i + 1, entries.length - 1))
              }
              if (e.key === 'ArrowUp') {
                e.preventDefault()
                setActive((i) => Math.max(i - 1, 0))
              }
              if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                e.preventDefault()
                entries[selected]?.run()
              }
            }}
          />
        </div>
        <div ref={listRef} className="palette-list" role="listbox">
          {entries.map((entry, i) => (
            <div key={entry.key}>
              {(i === 0 || entries[i - 1].group !== entry.group) && <div className="palette-group">{entry.group}</div>}
              <button
                type="button"
                role="option"
                aria-selected={i === selected}
                className={`palette-item${i === selected ? ' on' : ''}`}
                onMouseEnter={() => setActive(i)}
                onClick={entry.run}
              >
                {entry.icon}
                <span className="grow ellipsis">{entry.label}</span>
                {entry.hint && <span className="hint">{entry.hint}</span>}
              </button>
            </div>
          ))}
        </div>
      </div>
    </>
  )
}
