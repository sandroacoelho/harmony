// These types mirror the Go contract in pkg/task. In a later increment they are
// generated from a shared OpenAPI/JSON Schema instead of hand-written.

export type Harness = 'claude' | 'opencode' | 'codex'

export type Status =
  | 'backlog'
  | 'queued'
  | 'assigned'
  | 'in_progress'
  | 'review'
  | 'done'
  | 'blocked'
  | 'failed'

export interface Capability {
  kind: string
  value: string
}

export interface Result {
  branch?: string
  pr_url?: string
  summary?: string
  log?: string
}

export type NoteKind = 'user' | 'worker'

export interface Note {
  id: string
  author: string
  kind: NoteKind
  body: string
  at: string
}

export interface RunStep {
  worker: string
  line: string
  at: string
}

export interface Task {
  id: string
  client_id: string
  board_id: string
  title: string
  harness: Harness
  target_repository: string
  instruction: string
  required_capabilities: Capability[]
  specialty: string
  system: string
  status: Status
  assigned_worker?: string
  result?: Result
  notes?: Note[]
  run_log?: RunStep[]
  rejection_count: number
  created_by: string
  created_at: string
  updated_at: string
}

export interface WorkerInfo {
  name: string
  os: string
  arch: string
  capabilities: Capability[]
  busy: boolean
  online: boolean
  last_seen: string
}

export type BoardType = 'kanban' | 'scrum'

export interface Client {
  id: string
  name: string
  created_at: string
}

export interface Board {
  id: string
  client_id: string
  name: string
  type: BoardType
  created_at: string
}

export interface CreateBoardInput {
  client_id: string
  name: string
  type: BoardType
}

export interface CreateTaskInput {
  client_id: string
  board_id: string
  title: string
  harness: Harness
  target_repository: string
  instruction: string
  specialty: string
  system: string
  required_capabilities: Capability[]
}
