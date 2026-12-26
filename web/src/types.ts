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
