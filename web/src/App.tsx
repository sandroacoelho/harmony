import { useEffect, useMemo, useRef, useState } from 'react'
import type { User } from 'oidc-client-ts'
import { authEnabled, currentUserName, identityFromUser, initAuth, logout, type Identity } from './auth'
import { connectEvents, createTask, listTasks, listWorkers } from './api'
import type { Capability, Harness, Status, Task, WorkerInfo } from './types'

type BoardMode = 'kanban' | 'scrum'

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
  const [mode, setMode] = useState<BoardMode>('kanban')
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

  useEffect(() => {
    if (!ready) return
    let ws: WebSocket | null = null
    let closed = false

    listTasks()
      .then((ts) => setTasks(Object.fromEntries(ts.map((t) => [t.id, t]))))
      .catch(() => undefined)
    listWorkers().then(setWorkers).catch(() => undefined)

    connectEvents((msg) => {
      if (msg.kind === 'snapshot') {
        setTasks(Object.fromEntries(msg.payload.tasks.map((t) => [t.id, t])))
        setWorkers(msg.payload.workers)
      } else if (msg.kind === 'task') {
        setTasks((prev) => ({ ...prev, [msg.payload.id]: msg.payload }))
      } else if (msg.kind === 'workers') {
        setWorkers(msg.payload)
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

  const columns = useMemo(
    () => COLUMNS.filter((c) => mode === 'scrum' || !c.scrumOnly),
    [mode],
  )

  const byColumn = useMemo(() => {
    const groups: Record<string, Task[]> = {}
    for (const c of columns) groups[c.status] = []
    for (const t of Object.values(tasks)) {
      const col = columnOf(t.status)
      if (groups[col]) groups[col].push(t)
    }
    return groups
  }, [tasks, columns])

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
        <div className="mode">
          <button className={mode === 'kanban' ? 'active' : ''} onClick={() => setMode('kanban')}>
            Kanban
          </button>
          <button className={mode === 'scrum' ? 'active' : ''} onClick={() => setMode('scrum')}>
            Scrum
          </button>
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
          <CreateTaskForm identity={identity} />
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

function CreateTaskForm({ identity }: { identity: Identity | null }) {
  // Members may only create tasks for their own client, so lock the field to it
  // and mirror the API's rule in the UI; admins (and the open core profile) can
  // target any client.
  const memberClient = identity && !identity.isAdmin ? identity.clients[0] ?? '' : null
  const clientLocked = memberClient !== null
  const [title, setTitle] = useState('')
  const [client, setClient] = useState(memberClient ?? 'acme')
  const [harness, setHarness] = useState<Harness>('claude')
  const [repo, setRepo] = useState('github.com/acme/web')
  const [specialty, setSpecialty] = useState('frontend')
  const [system, setSystem] = useState('webapp')
  const [instruction, setInstruction] = useState('')
  const [caps, setCaps] = useState('')
  const [error, setError] = useState('')

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    setError('')
    try {
      await createTask({
        client_id: client,
        board_id: 'default',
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
      <h2>New task</h2>
      <input placeholder="Title" value={title} onChange={(e) => setTitle(e.target.value)} />
      <div className="row">
        <input
          placeholder="Client"
          value={client}
          onChange={(e) => setClient(e.target.value)}
          disabled={clientLocked}
          title={clientLocked ? 'Members can only create tasks for their own client' : undefined}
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
