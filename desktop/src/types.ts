// Shared between the main process, the preload script and (by copy) the web
// app's lib/desktop.ts. The preload only imports types from here: a sandboxed
// preload can't load other files.

export const AGENTS = ["claude", "codex", "opencode"] as const
export type Agent = (typeof AGENTS)[number]

// A runner this computer runs for one project.
export type LocalRunnerState =
  | "starting" // the jove process is up; the server doesn't list it online yet
  | "signing-in" // waiting for you to approve this computer's sign-in
  | "running"
  | "stopping"
  | "failed"

export interface LocalRunner {
  project: string // owner/name
  agent: Agent
  trustTasks: boolean
  name: string // the runner's name on the server
  state: LocalRunnerState
  error?: string // why it failed, from jove's own output
  current?: string // the task the server says it's working on, e.g. "alice/app#12"
}

export interface StartOptions {
  project: string
  agent: Agent
  trustTasks: boolean
}

// window.jove in the web app.
export interface DesktopBridge {
  desktop: true
  version: string
  platform: string // process.platform: "darwin" hides the window's title bar
  listRunners(): Promise<LocalRunner[]>
  startRunner(options: StartOptions): Promise<void>
  stopRunner(project: string): Promise<void>
  showLog(project: string): Promise<void>
  onRunners(listener: (runners: LocalRunner[]) => void): () => void
}

// IPC channel names.
export const IPC = {
  list: "jove:runners:list",
  start: "jove:runners:start",
  stop: "jove:runners:stop",
  log: "jove:runners:log",
  changed: "jove:runners:changed",
} as const
