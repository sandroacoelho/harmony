import { useEffect, useMemo, useRef, useState } from 'react'
import type { User } from 'oidc-client-ts'
import { authEnabled, currentUserName, identityFromUser, initAuth, logout, type Identity } from './auth'
import { addNote, connectEvents, createBoard, createClient, createTask, deleteBoard, listBoards, listClients, listTasks, listWorkers } from './api'
import type { Board, BoardType, Capability, Client, Harness, Status, Task, WorkerInfo } from './types'

const MARK = '/harmony-mark.png'

const COLUMNS: { status: Status; label: string; empty: string; scrumOnly?: boolean }[] = [
  { status: 'backlog', label: 'Backlog', empty: 'Nothing planned.', scrumOnly: true },
  { status: 'queued', label: 'Queued', empty: 'No tasks waiting.' },
  { status: 'in_progress', label: 'In progress', empty: 'Nothing running.' },
  { status: 'review', label: 'Review', empty: 'Nothing to review.' },
  { status: 'done', label: 'Done', empty: 'No finished work yet.' },
  { status: 'blocked', label: 'Blocked', empty: 'Nothing is stuck.' },
]

// Map a task status onto the column it renders in.
function columnOf(status: Status): Status {
  if (status === 'assigned') return 'in_progress'
  if (status === 'failed') return 'blocked'
  return status
}

// upsertById replaces an item with the same id or appends it, keeping live
// board/client updates idempotent.
function upsertById<T extends { id: string }>(items: T[], item: T): T[] {
  const idx = items.findIndex((i) => i.id === item.id)
  if (idx === -1) return [...items, item]
  const next = items.slice()
  next[idx] = item
  return next
}

function parseCapabilities(input: string): Capability[] {
  return input
    .split(',')
    .map((p) => p.trim())
    .filter(Boolean)
    .map((p) => {
      const [kind, value] = p.split('=')
      return { kind: (kind ?? '').trim(), value: (value ?? '').trim() }
    })
    .filter((c) => c.kind && c.value)
}

export default function App() {
  const [ready, setReady] = useState(!authEnabled)
  const [user, setUser] = useState<User | null>(null)
  const [tasks, setTasks] = useState<Record<string, Task>>({})
  const [workers, setWorkers] = useState<WorkerInfo[]>([])
  const [boards, setBoards] = useState<Board[]>([])
  const [clients, setClients] = useState<Client[]>([])
  const [selectedBoardId, setSelectedBoardId] = useState<string>('')
  const [fallbackMode, setFallbackMode] = useState<BoardType>('kanban')
  const [connected, setConnected] = useState(false)
  const [taskOpen, setTaskOpen] = useState(false)
  const [openTaskId, setOpenTaskId] = useState<string | null>(null)
  const identity = useMemo(() => identityFromUser(user), [user])
  // Re-render periodically so the fleet's relative "last seen" times keep ticking
  // even when no worker events are arriving (e.g. the whole fleet is offline).
  const [, setClock] = useState(0)
  useEffect(() => {
    const id = setInterval(() => setClock((c) => c + 1), 15000)
    return () => clearInterval(id)
  }, [])
  // Guard so the sign-in redirect callback runs exactly once. React StrictMode
  // invokes effects twice in development, and exchanging the authorization code
  // a second time fails ("code not valid"); the ref persists across the remount.
  const authStarted = useRef(false)

  useEffect(() => {
    if (!authEnabled || authStarted.current) return
    authStarted.current = true
    initAuth()
      .then((u) => {
        if (u) {
          setUser(u)
          setReady(true)
        }
      })
      .catch((e) => console.error('auth', e))
  }, [])

  const refreshCatalog = () => {
    listBoards().then(setBoards).catch(() => undefined)
    listClients().then(setClients).catch(() => undefined)
  }

  useEffect(() => {
    if (!ready) return
    let ws: WebSocket | null = null
    let closed = false

    listTasks()
      .then((ts) => setTasks(Object.fromEntries(ts.map((t) => [t.id, t]))))
      .catch(() => undefined)
    listWorkers().then(setWorkers).catch(() => undefined)
    refreshCatalog()

    connectEvents((msg) => {
      if (msg.kind === 'snapshot') {
        setTasks(Object.fromEntries(msg.payload.tasks.map((t) => [t.id, t])))
        setWorkers(msg.payload.workers)
        if (msg.payload.boards) setBoards(msg.payload.boards)
        if (msg.payload.clients) setClients(msg.payload.clients)
      } else if (msg.kind === 'task') {
        setTasks((prev) => ({ ...prev, [msg.payload.id]: msg.payload }))
      } else if (msg.kind === 'workers') {
        setWorkers(msg.payload)
      } else if (msg.kind === 'board') {
        setBoards((prev) => upsertById(prev, msg.payload))
      } else if (msg.kind === 'board_deleted') {
        const removed = msg.payload
        setBoards((prev) => prev.filter((b) => b.id !== removed.id))
        setSelectedBoardId((cur) => (cur === removed.id ? '' : cur))
      } else if (msg.kind === 'client') {
        setClients((prev) => upsertById(prev, msg.payload))
      }
    })
      .then((sock) => {
        if (closed) {
          sock.close()
          return
        }
        ws = sock
        ws.onopen = () => setConnected(true)
        ws.onclose = () => setConnected(false)
      })
      .catch((e) => console.error('ws', e))

    return () => {
      closed = true
      if (ws) ws.close()
    }
  }, [ready])

  const selectedBoard = useMemo(
    () => boards.find((b) => b.id === selectedBoardId) ?? null,
    [boards, selectedBoardId],
  )
  // A board's own type drives its columns; the free toggle only applies to the
  // "all boards" overview.
  const mode: BoardType = selectedBoard ? selectedBoard.type : fallbackMode

  const columns = useMemo(
    () => COLUMNS.filter((c) => mode === 'scrum' || !c.scrumOnly),
    [mode],
  )

  const byColumn = useMemo(() => {
    const groups: Record<string, Task[]> = {}
    for (const c of columns) groups[c.status] = []
    for (const t of Object.values(tasks)) {
      if (selectedBoard && t.board_id !== selectedBoard.id) continue
      const col = columnOf(t.status)
      if (groups[col]) groups[col].push(t)
    }
    return groups
  }, [tasks, columns, selectedBoard])

  const clientName = (id: string) => clients.find((c) => c.id === id)?.name ?? id

  const onDeleteBoard = async () => {
    if (!selectedBoard) return
    if (!window.confirm(`Delete board "${selectedBoard.name}"? Its tasks are kept.`)) return
    const removed = selectedBoard
    try {
      await deleteBoard(removed.id)
      setBoards((prev) => prev.filter((b) => b.id !== removed.id))
      setSelectedBoardId('')
    } catch (e) {
      window.alert(e instanceof Error ? e.message : 'Could not delete the board.')
    }
  }

  if (!ready) {
    return (
      <div className="loading">
        <img className="mark" src={MARK} alt="" />
        <span>Signing you in…</span>
      </div>
    )
  }

  return (
    <div className="app">
      <header className="topbar">
        <div className="brand">
          <img className="mark" src={MARK} alt="Harmony" />
          <h1 className="wordmark">Harmony</h1>
        </div>
        <span className={connected ? 'live on' : 'live'}>
          <span className="dot" />
          {connected ? 'Live' : 'Offline'}
        </span>

        <span className="spacer" />

        <div className="switcher">
          <span className="select">
            <select value={selectedBoardId} onChange={(e) => setSelectedBoardId(e.target.value)} aria-label="Board">
              <option value="">All boards</option>
              {boards.map((b) => (
                <option key={b.id} value={b.id}>
                  {clientName(b.client_id)} — {b.name}
                </option>
              ))}
            </select>
          </span>
          {selectedBoard ? (
            <span className={`type-chip ${selectedBoard.type}`}>{selectedBoard.type}</span>
          ) : (
            <div className="mode" role="group" aria-label="Column style">
              <button className={mode === 'kanban' ? 'active' : ''} onClick={() => setFallbackMode('kanban')}>
                Kanban
              </button>
              <button className={mode === 'scrum' ? 'active' : ''} onClick={() => setFallbackMode('scrum')}>
                Scrum
              </button>
            </div>
          )}
          {selectedBoard && identity?.isAdmin && (
            <button className="icon-btn" onClick={onDeleteBoard} title="Delete this board" aria-label="Delete this board">
              <TrashIcon />
            </button>
          )}
        </div>

        <button className="btn-primary new-task" onClick={() => setTaskOpen(true)}>
          <span className="plus">+</span> New task
        </button>

        {authEnabled && (
          <div className="session">
            {identity && (
              <span className={`role-chip ${identity.isAdmin ? 'admin' : 'member'}`}>
                {identity.isAdmin ? 'Admin' : identity.roles[0] ?? 'Member'}
                {!identity.isAdmin && identity.clients[0] ? ` · ${identity.clients[0]}` : ''}
              </span>
            )}
            <span className="who">{currentUserName(user)}</span>
            <button className="btn-ghost" onClick={() => logout()}>
              Sign out
            </button>
          </div>
        )}
      </header>

      <div className="layout">
        <aside className="rail">
          <div className="rail-head">
            <h2>Fleet</h2>
            <span className="n">{workers.length} {workers.length === 1 ? 'machine' : 'machines'}</span>
          </div>
          {workers.length === 0 && <p className="empty">No machines have joined yet.</p>}
          {workers.map((w) => (
            <div key={w.name} className={`worker${w.online ? '' : ' offline'}`}>
              <div className="worker-head">
                <span className={`status-dot ${w.online ? (w.busy ? 'busy' : 'idle') : 'offline'}`} />
                <strong>{w.name}</strong>
                <span className="meta">
                  {w.os}/{w.arch}
                </span>
              </div>
              <div className="caps">
                {w.capabilities.map((c) => (
                  <span key={c.kind + c.value} className={`cap ${c.kind === 'harness' ? 'harness' : ''}`}>
                    {c.kind}={c.value}
                  </span>
                ))}
              </div>
              <div className="worker-foot">
                <span className={`wstate ${w.online ? (w.busy ? 'busy' : 'online') : 'offline'}`}>
                  {w.online ? (w.busy ? 'Busy' : 'Online') : 'Offline'}
                </span>
                <span className="seen">
                  {w.online ? 'active' : 'last seen'} {timeAgo(w.last_seen)}
                </span>
              </div>
            </div>
          ))}
          <div className="rail-actions">
            <NewClientForm
              identity={identity}
              onCreated={(c) => setClients((prev) => upsertById(prev, c))}
            />
            <NewBoardForm
              identity={identity}
              clients={clients}
              onCreated={(b) => {
                setBoards((prev) => upsertById(prev, b))
                setSelectedBoardId(b.id)
              }}
            />
          </div>
        </aside>

        <main className="board">
          {columns.map((c) => {
            const items = byColumn[c.status] ?? []
            return (
              <section key={c.status} className={`column col-${c.status}`}>
                <div className="column-head">
                  <span className="bar" />
                  <h3>{c.label}</h3>
                  <span className="count">{items.length}</span>
                </div>
                <div className="cards">
                  {items.length === 0 ? (
                    <p className="col-empty">{c.empty}</p>
                  ) : (
                    items.map((t) => <TaskCard key={t.id} task={t} onOpen={() => setOpenTaskId(t.id)} />)
                  )}
                </div>
              </section>
            )
          })}
        </main>
      </div>

      {taskOpen && (
        <TaskDrawer
          identity={identity}
          board={selectedBoard}
          onClose={() => setTaskOpen(false)}
        />
      )}

      {openTaskId && tasks[openTaskId] && (
        <TaskDetailDrawer
          task={tasks[openTaskId]}
          clientLabel={clientName(tasks[openTaskId].client_id)}
          boardLabel={boards.find((b) => b.id === tasks[openTaskId].board_id)?.name ?? tasks[openTaskId].board_id}
          onClose={() => setOpenTaskId(null)}
        />
      )}
    </div>
  )
}

function TaskCard({ task, onOpen }: { task: Task; onOpen: () => void }) {
  const noteCount = task.notes?.length ?? 0
  return (
    <article
      className={`card card-${task.status} clickable`}
      onClick={onOpen}
      onKeyDown={(e) => {
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault()
          onOpen()
        }
      }}
      role="button"
      tabIndex={0}
    >
      <div className="title">{task.title || task.instruction.slice(0, 60) || 'Untitled task'}</div>
      <div className="meta">
        <span className="pill">{task.harness}</span>
        <span className="specialty">{task.specialty}</span>
      </div>
      <div className="repo">{task.target_repository}</div>
      {task.assigned_worker && <div className="worker-ref">→ {task.assigned_worker}</div>}
      {task.rejection_count > 0 && <div className="reject">rejected ×{task.rejection_count}</div>}
      {task.result?.branch && <div className="branch">{task.result.branch}</div>}
      {noteCount > 0 && <div className="note-count">{noteCount} {noteCount === 1 ? 'note' : 'notes'}</div>}
    </article>
  )
}

const STATUS_LABEL: Record<Status, string> = {
  backlog: 'Backlog',
  queued: 'Queued',
  assigned: 'Assigned',
  in_progress: 'In progress',
  review: 'Review',
  done: 'Done',
  blocked: 'Blocked',
  failed: 'Failed',
}

function formatTime(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  return d.toLocaleString(undefined, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })
}

// Coarse "time since" for the fleet view — enough to tell at a glance how long
// ago a machine last reported.
function timeAgo(iso: string): string {
  const then = new Date(iso).getTime()
  if (Number.isNaN(then)) return ''
  const secs = Math.max(0, Math.round((Date.now() - then) / 1000))
  if (secs < 10) return 'just now'
  if (secs < 60) return `${secs}s ago`
  const mins = Math.round(secs / 60)
  if (mins < 60) return `${mins}m ago`
  const hrs = Math.round(mins / 60)
  if (hrs < 24) return `${hrs}h ago`
  return `${Math.round(hrs / 24)}d ago`
}

function TaskDetailDrawer({
  task,
  clientLabel,
  boardLabel,
  onClose,
}: {
  task: Task
  clientLabel: string
  boardLabel: string
  onClose: () => void
}) {
  const [body, setBody] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const notes = task.notes ?? []
  const runLog = task.run_log ?? []
  const running = task.status === 'in_progress' || task.status === 'assigned'
  const logRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose])

  // Keep the live log pinned to the newest line.
  useEffect(() => {
    if (logRef.current) logRef.current.scrollTop = logRef.current.scrollHeight
  }, [runLog.length])

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    const text = body.trim()
    if (!text) return
    setBusy(true)
    setError('')
    try {
      await addNote(task.id, text)
      setBody('')
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not add the note.')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="overlay" onMouseDown={(e) => { if (e.target === e.currentTarget) onClose() }}>
      <section className="drawer detail">
        <div className="drawer-head">
          <div className="detail-title">
            <span className={`status-badge st-${task.status}`}>{STATUS_LABEL[task.status]}</span>
            <h2>{task.title || 'Untitled task'}</h2>
          </div>
          <button type="button" className="icon-btn" onClick={onClose} aria-label="Close">✕</button>
        </div>

        <div className="drawer-body">
          <dl className="detail-meta">
            <div><dt>Company</dt><dd>{clientLabel}</dd></div>
            <div><dt>Board</dt><dd>{boardLabel}</dd></div>
            <div><dt>Harness</dt><dd>{task.harness}</dd></div>
            <div><dt>Specialty</dt><dd>{task.specialty || '—'}</dd></div>
            <div className="wide"><dt>Repository</dt><dd className="mono">{task.target_repository}</dd></div>
            {task.assigned_worker && <div><dt>Worker</dt><dd>{task.assigned_worker}</dd></div>}
            {task.created_by && <div><dt>Created by</dt><dd>{task.created_by}</dd></div>}
            {task.result?.branch && <div><dt>Branch</dt><dd className="mono">{task.result.branch}</dd></div>}
            {task.result?.pr_url && (
              <div className="wide"><dt>Pull request</dt><dd><a href={task.result.pr_url} target="_blank" rel="noreferrer">{task.result.pr_url}</a></dd></div>
            )}
          </dl>

          {task.instruction && (
            <div className="detail-section">
              <h3>Instruction</h3>
              <p className="detail-instruction">{task.instruction}</p>
            </div>
          )}

          {(running || runLog.length > 0) && (
            <div className="detail-section">
              <h3>
                {running ? <span className="running-dot" /> : null}
                {running ? 'Running' : 'Last run'}
              </h3>
              {runLog.length === 0 ? (
                <p className="col-empty">Waiting for the worker to report…</p>
              ) : (
                <div className="live-log" ref={logRef}>
                  {runLog.map((step, i) => (
                    <div key={i} className="live-line">{step.line}</div>
                  ))}
                </div>
              )}
            </div>
          )}

          <div className="detail-section">
            <h3>Activity {notes.length > 0 && <span className="muted-count">{notes.length}</span>}</h3>
            {notes.length === 0 ? (
              <p className="col-empty">No observations yet. Add the first one below.</p>
            ) : (
              <ul className="notes">
                {notes.map((n) => (
                  <li key={n.id} className={`note note-${n.kind}`}>
                    <div className="note-head">
                      <span className={`note-kind ${n.kind}`}>{n.kind === 'worker' ? 'Worker' : 'Observation'}</span>
                      <span className="note-author">{n.author}</span>
                      <span className="note-time">{formatTime(n.at)}</span>
                    </div>
                    <div className="note-body">{n.body}</div>
                  </li>
                ))}
              </ul>
            )}
          </div>
        </div>

        <form className="drawer-foot detail-foot" onSubmit={submit}>
          <textarea
            placeholder="Add an observation…"
            value={body}
            onChange={(e) => setBody(e.target.value)}
            rows={2}
          />
          {error && <div className="form-error">{error}</div>}
          <button type="submit" className="btn-primary" disabled={busy || !body.trim()}>
            {busy ? 'Adding…' : 'Add observation'}
          </button>
        </form>
      </section>
    </div>
  )
}

function TrashIcon() {
  return (
    <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M3 6h18M8 6V4a1 1 0 0 1 1-1h6a1 1 0 0 1 1 1v2m2 0v14a1 1 0 0 1-1 1H6a1 1 0 0 1-1-1V6" />
      <path d="M10 11v6M14 11v6" />
    </svg>
  )
}

function NewClientForm({
  identity,
  onCreated,
}: {
  identity: Identity | null
  onCreated: (c: Client) => void
}) {
  // Clients are tenants; only admins may create them (the API enforces this too).
  const canCreate = !identity || identity.isAdmin
  const [open, setOpen] = useState(false)
  const [name, setName] = useState('')
  const [error, setError] = useState('')

  if (!canCreate) return null

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    setError('')
    try {
      const c = await createClient({ name })
      setName('')
      setOpen(false)
      onCreated(c)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not create the company.')
    }
  }

  if (!open) {
    return (
      <button className="add-board" onClick={() => setOpen(true)}>
        + New company
      </button>
    )
  }

  return (
    <form className="board-form" onSubmit={submit}>
      <h3>New company</h3>
      <div className="field">
        <label>Name</label>
        <input placeholder="e.g. Initech" value={name} onChange={(e) => setName(e.target.value)} autoFocus />
      </div>
      {error && <div className="form-error">{error}</div>}
      <div className="actions">
        <button type="submit" className="btn-primary">Create company</button>
        <button type="button" className="btn-ghost" onClick={() => setOpen(false)}>
          Cancel
        </button>
      </div>
    </form>
  )
}

function NewBoardForm({
  identity,
  clients,
  onCreated,
}: {
  identity: Identity | null
  clients: Client[]
  onCreated: (b: Board) => void
}) {
  const memberClient = identity && !identity.isAdmin ? identity.clients[0] ?? '' : null
  const clientLocked = memberClient !== null
  const [open, setOpen] = useState(false)
  const [name, setName] = useState('')
  const [type, setType] = useState<BoardType>('kanban')
  const [client, setClient] = useState(memberClient ?? clients[0]?.id ?? '')
  const [error, setError] = useState('')

  // Keep the admin's client selection valid once clients load.
  useEffect(() => {
    if (!clientLocked && !client && clients[0]) setClient(clients[0].id)
  }, [clients, client, clientLocked])

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    setError('')
    try {
      const b = await createBoard({ client_id: clientLocked ? memberClient! : client, name, type })
      setName('')
      setOpen(false)
      onCreated(b)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not create the board.')
    }
  }

  if (!open) {
    return (
      <button className="add-board" onClick={() => setOpen(true)}>
        + New board
      </button>
    )
  }

  return (
    <form className="board-form" onSubmit={submit}>
      <h3>New board</h3>
      <div className="field">
        <label>Name</label>
        <input placeholder="e.g. Payments web" value={name} onChange={(e) => setName(e.target.value)} autoFocus />
      </div>
      <div className="row">
        <div className="field">
          <label>Client</label>
          {clientLocked ? (
            <input value={memberClient ?? ''} disabled title="Your client" />
          ) : (
            <select value={client} onChange={(e) => setClient(e.target.value)}>
              {clients.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </select>
          )}
        </div>
        <div className="field">
          <label>Style</label>
          <select value={type} onChange={(e) => setType(e.target.value as BoardType)}>
            <option value="kanban">Kanban</option>
            <option value="scrum">Scrum</option>
          </select>
        </div>
      </div>
      {error && <div className="form-error">{error}</div>}
      <div className="actions">
        <button type="submit" className="btn-primary">Create board</button>
        <button type="button" className="btn-ghost" onClick={() => setOpen(false)}>
          Cancel
        </button>
      </div>
    </form>
  )
}

function TaskDrawer({
  identity,
  board,
  onClose,
}: {
  identity: Identity | null
  board: Board | null
  onClose: () => void
}) {
  // A selected board fixes the client and board; otherwise a member is still
  // locked to their own client, mirroring what the API enforces.
  const memberClient = identity && !identity.isAdmin ? identity.clients[0] ?? '' : null
  const fixedClient = board ? board.client_id : memberClient
  const clientLocked = fixedClient !== null
  const [title, setTitle] = useState('')
  const [client, setClient] = useState(fixedClient ?? 'acme')
  const [harness, setHarness] = useState<Harness>('claude')
  const [repo, setRepo] = useState('github.com/acme/web')
  const [specialty, setSpecialty] = useState('frontend')
  const [system, setSystem] = useState('webapp')
  const [instruction, setInstruction] = useState('')
  const [caps, setCaps] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    if (fixedClient !== null) setClient(fixedClient)
  }, [fixedClient])

  // Close on Escape.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose])

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    setError('')
    setBusy(true)
    try {
      await createTask({
        client_id: client,
        board_id: board ? board.id : 'default',
        title,
        harness,
        target_repository: repo,
        instruction,
        specialty,
        system,
        required_capabilities: parseCapabilities(caps),
      })
      onClose()
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not create the task.')
      setBusy(false)
    }
  }

  return (
    <div className="overlay" onMouseDown={(e) => { if (e.target === e.currentTarget) onClose() }}>
      <form className="drawer" onSubmit={submit}>
        <div className="drawer-head">
          <h2>
            New task{board ? <span className="on-board"> · {board.name}</span> : null}
          </h2>
          <button type="button" className="icon-btn" onClick={onClose} aria-label="Close">✕</button>
        </div>
        <div className="drawer-body">
          <div className="field">
            <label>Title</label>
            <input placeholder="Short summary of the work" value={title} onChange={(e) => setTitle(e.target.value)} autoFocus />
          </div>
          <div className="row">
            <div className="field">
              <label>Client</label>
              <input
                value={client}
                onChange={(e) => setClient(e.target.value)}
                disabled={clientLocked}
                title={clientLocked ? 'Fixed by your role or the selected board' : undefined}
              />
            </div>
            <div className="field">
              <label>Harness</label>
              <select value={harness} onChange={(e) => setHarness(e.target.value as Harness)}>
                <option value="claude">claude</option>
                <option value="opencode">opencode</option>
                <option value="codex">codex</option>
              </select>
            </div>
          </div>
          <div className="field">
            <label>Target repository</label>
            <input placeholder="github.com/acme/web" value={repo} onChange={(e) => setRepo(e.target.value)} />
          </div>
          <div className="row">
            <div className="field">
              <label>Specialty</label>
              <input placeholder="frontend" value={specialty} onChange={(e) => setSpecialty(e.target.value)} />
            </div>
            <div className="field">
              <label>System</label>
              <input placeholder="webapp" value={system} onChange={(e) => setSystem(e.target.value)} />
            </div>
          </div>
          <div className="field">
            <label>Instruction</label>
            <textarea
              placeholder="What should the agent do?"
              value={instruction}
              onChange={(e) => setInstruction(e.target.value)}
              rows={4}
            />
          </div>
          <div className="field">
            <label>Required capabilities</label>
            <input placeholder="os=linux, tool=docker" value={caps} onChange={(e) => setCaps(e.target.value)} />
            <span className="hint">Comma-separated kind=value pairs the worker must advertise.</span>
          </div>
          {error && <div className="form-error">{error}</div>}
        </div>
        <div className="drawer-foot">
          <button type="button" className="btn-ghost" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="btn-primary" disabled={busy}>
            {busy ? 'Creating…' : 'Create task'}
          </button>
        </div>
      </form>
    </div>
  )
}
