import type { CreateTaskInput, Task, WorkerInfo } from './types'

const API_URL: string =
  (import.meta.env.VITE_API_URL as string | undefined) ?? 'http://localhost:8080'

export async function listTasks(): Promise<Task[]> {
  const res = await fetch(`${API_URL}/api/tasks`)
  if (!res.ok) throw new Error(`listTasks: ${res.status}`)
  return res.json()
}

export async function listWorkers(): Promise<WorkerInfo[]> {
  const res = await fetch(`${API_URL}/api/workers`)
  if (!res.ok) throw new Error(`listWorkers: ${res.status}`)
  return res.json()
}

export async function createTask(input: CreateTaskInput): Promise<Task> {
  const res = await fetch(`${API_URL}/api/tasks`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(input),
  })
  if (!res.ok) {
    const body = await res.json().catch(() => ({}))
    throw new Error(body.error ?? `createTask: ${res.status}`)
  }
  return res.json()
}

export type WSMessage =
  | { kind: 'snapshot'; payload: { tasks: Task[]; workers: WorkerInfo[] } }
  | { kind: 'task'; payload: Task }
  | { kind: 'workers'; payload: WorkerInfo[] }

export function connectEvents(onMessage: (msg: WSMessage) => void): WebSocket {
  const wsURL = API_URL.replace(/^http/, 'ws') + '/ws'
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
