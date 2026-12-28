import { authEnabled, getAccessToken } from './auth'
import type { Board, Client, CreateBoardInput, CreateTaskInput, Task, WorkerInfo } from './types'

const API_URL: string =
  (import.meta.env.VITE_API_URL as string | undefined) ?? 'http://localhost:8080'

async function authHeaders(): Promise<Record<string, string>> {
  if (!authEnabled) return {}
  const token = await getAccessToken()
  return token ? { Authorization: `Bearer ${token}` } : {}
}

export async function listTasks(): Promise<Task[]> {
  const res = await fetch(`${API_URL}/api/tasks`, { headers: await authHeaders() })
  if (!res.ok) throw new Error(`listTasks: ${res.status}`)
  return res.json()
}

export async function listWorkers(): Promise<WorkerInfo[]> {
  const res = await fetch(`${API_URL}/api/workers`, { headers: await authHeaders() })
  if (!res.ok) throw new Error(`listWorkers: ${res.status}`)
  return res.json()
}

export async function createTask(input: CreateTaskInput): Promise<Task> {
  const res = await fetch(`${API_URL}/api/tasks`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', ...(await authHeaders()) },
    body: JSON.stringify(input),
  })
  if (!res.ok) {
    const body = await res.json().catch(() => ({}))
    throw new Error(body.error ?? `createTask: ${res.status}`)
  }
  return res.json()
}

export async function addNote(taskId: string, body: string): Promise<Task> {
  const res = await fetch(`${API_URL}/api/tasks/${encodeURIComponent(taskId)}/notes`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', ...(await authHeaders()) },
    body: JSON.stringify({ body }),
  })
  if (!res.ok) {
    const b = await res.json().catch(() => ({}))
    throw new Error(b.error ?? `addNote: ${res.status}`)
  }
  return res.json()
}

export async function listClients(): Promise<Client[]> {
  const res = await fetch(`${API_URL}/api/clients`, { headers: await authHeaders() })
  if (!res.ok) throw new Error(`listClients: ${res.status}`)
  return res.json()
}

export async function createClient(input: { name: string; id?: string }): Promise<Client> {
  const res = await fetch(`${API_URL}/api/clients`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', ...(await authHeaders()) },
    body: JSON.stringify(input),
  })
  if (!res.ok) {
    const body = await res.json().catch(() => ({}))
    throw new Error(body.error ?? `createClient: ${res.status}`)
  }
  return res.json()
}

export async function listBoards(): Promise<Board[]> {
  const res = await fetch(`${API_URL}/api/boards`, { headers: await authHeaders() })
  if (!res.ok) throw new Error(`listBoards: ${res.status}`)
  return res.json()
}

export async function createBoard(input: CreateBoardInput): Promise<Board> {
  const res = await fetch(`${API_URL}/api/boards`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', ...(await authHeaders()) },
    body: JSON.stringify(input),
  })
  if (!res.ok) {
    const body = await res.json().catch(() => ({}))
    throw new Error(body.error ?? `createBoard: ${res.status}`)
  }
  return res.json()
}

export async function deleteBoard(id: string): Promise<void> {
  const res = await fetch(`${API_URL}/api/boards/${encodeURIComponent(id)}`, {
    method: 'DELETE',
    headers: await authHeaders(),
  })
  if (!res.ok) {
    const body = await res.json().catch(() => ({}))
    throw new Error(body.error ?? `deleteBoard: ${res.status}`)
  }
}

export type WSMessage =
  | { kind: 'snapshot'; payload: { tasks: Task[]; workers: WorkerInfo[]; boards: Board[]; clients: Client[] } }
  | { kind: 'task'; payload: Task }
  | { kind: 'workers'; payload: WorkerInfo[] }
  | { kind: 'board'; payload: Board }
  | { kind: 'board_deleted'; payload: Board }
  | { kind: 'client'; payload: Client }
  | { kind: 'progress'; payload: { task_id: string; client_id: string; worker: string; line: string; at: string } }

// connectEvents opens the WebSocket. The token travels as a query parameter
// because a browser WebSocket cannot set the Authorization header.
export async function connectEvents(onMessage: (msg: WSMessage) => void): Promise<WebSocket> {
  let wsURL = API_URL.replace(/^http/, 'ws') + '/ws'
  if (authEnabled) {
    const token = await getAccessToken()
    if (token) wsURL += `?access_token=${encodeURIComponent(token)}`
  }
  const ws = new WebSocket(wsURL)
  ws.onmessage = (ev) => {
    try {
      onMessage(JSON.parse(ev.data) as WSMessage)
    } catch {
      // ignore malformed frames
    }
  }
  return ws
}
