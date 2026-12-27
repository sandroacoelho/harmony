import { useEffect, useMemo, useRef, useState } from 'react'
import type { User } from 'oidc-client-ts'
import { authEnabled, currentUserName, identityFromUser, initAuth, logout, type Identity } from './auth'
import { connectEvents, createBoard, createTask, deleteBoard, listBoards, listClients, listTasks, listWorkers } from './api'
import type { Board, BoardType, Capability, Client, Harness, Status, Task, WorkerInfo } from './types'

const COLUMNS: { status: Status; label: string; scrumOnly?: boolean }[] = [
  { status: 'backlog', label: 'Backlog', scrumOnly: true },
  { status: 'queued', label: 'Queued' },
  { status: 'in_progress', label: 'In progress' },
  { status: 'review', label: 'Review' },
  { status: 'done', label: 'Done' },
  { status: 'blocked', label: 'Blocked' },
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
  const identity = useMemo(() => identityFromUser(user), [user])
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
      window.alert(e instanceof Error ? e.message : 'failed to delete board')
    }
  }

  if (!ready) {
    return <div className="loading">Signing in…</div>
  }

  return (
    <div className="app">
      <header className="topbar">
        <div className="brand">
          <h1>Harmony</h1>
          <span className={connected ? 'dot on' : 'dot off'} title={connected ? 'live' : 'offline'} />
        </div>
        <div className="board-pick">
          <select value={selectedBoardId} onChange={(e) => setSelectedBoardId(e.target.value)}>
            <option value="">All boards</option>
            {boards.map((b) => (
              <option key={b.id} value={b.id}>
                {clientName(b.client_id)} · {b.name} ({b.type})
              </option>
            ))}
          </select>
          {selectedBoard ? (
            <span className={`board-type ${selectedBoard.type}`}>{selectedBoard.type}</span>
          ) : (
            <div className="mode">
              <button className={mode === 'kanban' ? 'active' : ''} onClick={() => setFallbackMode('kanban')}>
                Kanban
              </button>
              <button className={mode === 'scrum' ? 'active' : ''} onClick={() => setFallbackMode('scrum')}>
                Scrum
              </button>
            </div>
          )}
          {selectedBoard && identity?.isAdmin && (
            <button className="delete-board" onClick={onDeleteBoard} title="Delete this board (admin only)">
              Delete board
            </button>
          )}
        </div>
        {authEnabled && (
          <div className="session">
            {identity && (
              <span className={`role-chip ${identity.isAdmin ? 'admin' : 'member'}`}>
                {identity.isAdmin ? 'admin' : identity.roles[0] ?? 'member'}
                {!identity.isAdmin && identity.clients[0] ? ` · ${identity.clients[0]}` : ''}
              </span>
            )}
            <span className="muted">{currentUserName(user)}</span>
            <button onClick={() => logout()}>Sign out</button>
          </div>
        )}
      </header>

      <div className="layout">
        <aside className="team">
          <h2>Team ({workers.length})</h2>
          {workers.length === 0 && <p className="muted">No machines have joined yet.</p>}
          {workers.map((w) => (
            <div key={w.name} className="worker">
              <div className="worker-head">
                <span className={w.busy ? 'dot busy' : 'dot on'} />
                <strong>{w.name}</strong>
                <span className="muted">
                  {w.os}/{w.arch}
                </span>
              </div>
              <div className="caps">
                {w.capabilities.map((c) => (
                  <span key={c.kind + c.value} className="cap">
                    {c.kind}={c.value}
                  </span>
                ))}
              </div>
            </div>
          ))}
          <NewBoardForm
            identity={identity}
            clients={clients}
            onCreated={(b) => {
              setBoards((prev) => upsertById(prev, b))
              setSelectedBoardId(b.id)
            }}
          />
          <CreateTaskForm identity={identity} board={selectedBoard} />
        </aside>

        <main className="board">
          {columns.map((c) => (
            <section key={c.status} className="column">
              <h3>
                {c.label} <span className="count">{byColumn[c.status]?.length ?? 0}</span>
              </h3>
              <div className="cards">
                {(byColumn[c.status] ?? []).map((t) => (
                  <TaskCard key={t.id} task={t} />
                ))}
              </div>
            </section>
          ))}
        </main>
      </div>
    </div>
  )
}

function TaskCard({ task }: { task: Task }) {
  return (
    <article className={`card status-${task.status}`}>
      <div className="card-title">{task.title || task.instruction.slice(0, 48)}</div>
      <div className="card-meta">
        <span className="pill">{task.harness}</span>
        <span className="muted">{task.specialty}</span>
      </div>
      <div className="repo">{task.target_repository}</div>
      {task.assigned_worker && <div className="muted">→ {task.assigned_worker}</div>}
      {task.rejection_count > 0 && <div className="reject">rejected ×{task.rejection_count}</div>}
      {task.result?.branch && <div className="branch">{task.result.branch}</div>}
    </article>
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
      setError(err instanceof Error ? err.message : 'failed to create board')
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
    <form className="create" onSubmit={submit}>
      <h2>New board</h2>
      <input placeholder="Board name" value={name} onChange={(e) => setName(e.target.value)} />
      <div className="row">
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
        <select value={type} onChange={(e) => setType(e.target.value as BoardType)}>
          <option value="kanban">kanban</option>
          <option value="scrum">scrum</option>
        </select>
      </div>
      {error && <div className="form-error">{error}</div>}
      <div className="row">
        <button type="submit">Create board</button>
        <button type="button" className="ghost" onClick={() => setOpen(false)}>
          Cancel
        </button>
      </div>
    </form>
  )
}

function CreateTaskForm({ identity, board }: { identity: Identity | null; board: Board | null }) {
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

  // Follow the selected board's client when it changes.
  useEffect(() => {
    if (fixedClient !== null) setClient(fixedClient)
  }, [fixedClient])

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    setError('')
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
      setTitle('')
      setInstruction('')
      setCaps('')
    } catch (err) {
      setError(err instanceof Error ? err.message : 'failed to create task')
    }
  }

  return (
    <form className="create" onSubmit={submit}>
      <h2>New task {board ? <span className="muted">· {board.name}</span> : null}</h2>
      <input placeholder="Title" value={title} onChange={(e) => setTitle(e.target.value)} />
      <div className="row">
        <input
          placeholder="Client"
          value={client}
          onChange={(e) => setClient(e.target.value)}
          disabled={clientLocked}
          title={clientLocked ? 'Fixed by your role or the selected board' : undefined}
        />
        <select value={harness} onChange={(e) => setHarness(e.target.value as Harness)}>
          <option value="claude">claude</option>
          <option value="opencode">opencode</option>
          <option value="codex">codex</option>
        </select>
      </div>
      <input placeholder="Target repository" value={repo} onChange={(e) => setRepo(e.target.value)} />
      <div className="row">
        <input placeholder="Specialty" value={specialty} onChange={(e) => setSpecialty(e.target.value)} />
        <input placeholder="System" value={system} onChange={(e) => setSystem(e.target.value)} />
      </div>
      <textarea
        placeholder="Instruction for the harness"
        value={instruction}
        onChange={(e) => setInstruction(e.target.value)}
        rows={3}
      />
      <input
        placeholder="Required capabilities, e.g. os=linux, tool=docker"
        value={caps}
        onChange={(e) => setCaps(e.target.value)}
      />
      {error && <div className="form-error">{error}</div>}
      <button type="submit">Create task</button>
    </form>
  )
}
