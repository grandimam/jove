import { useEffect, useState } from "react"

// Inside the jove desktop app (desktop/), the page gets window.jove: its way
// to start and stop runners on this computer, any number per project. In a
// browser it's undefined, and the web app shows the terminal commands
// instead. These types mirror desktop/src/types.ts.

export type DesktopAgent = "claude" | "codex" | "opencode"

export type LocalRunnerState = "starting" | "signing-in" | "running" | "stopping" | "failed"

export interface LocalRunner {
  name: string // unique on this computer; a project can have several runners
  project: string
  agent: DesktopAgent
  trustTasks: boolean
  state: LocalRunnerState
  error?: string
  current?: string
}

export interface DesktopBridge {
  desktop: true
  version: string
  platform: string
  listRunners(): Promise<LocalRunner[]>
  // startRunner adds a runner for the project, or with name, starts that
  // one again. It resolves with the runner.
  startRunner(options: { project: string; agent: DesktopAgent; trustTasks: boolean; name?: string }): Promise<LocalRunner>
  stopRunner(name: string): Promise<void>
  showLog(name: string): Promise<void>
  onRunners(listener: (runners: LocalRunner[]) => void): () => void
}

declare global {
  interface Window {
    jove?: DesktopBridge
  }
}

export function getDesktop(): DesktopBridge | undefined {
  return typeof window === "undefined" ? undefined : window.jove
}

// useLocalRunners is the runners this computer runs, kept up to date. It's
// empty outside the desktop app.
export function useLocalRunners(): LocalRunner[] {
  const [runners, setRunners] = useState<LocalRunner[]>([])
  useEffect(() => {
    const desktop = getDesktop()
    if (!desktop) return
    let live = true
    desktop.listRunners().then((list) => live && setRunners(list), () => {})
    const off = desktop.onRunners(setRunners)
    return () => {
      live = false
      off()
    }
  }, [])
  return runners
}

// desktopError is the app's own message, without Electron's
// "Error invoking remote method '…': Error: " in front.
export function desktopError(err: unknown): string {
  const msg = err instanceof Error ? err.message : String(err)
  return msg.replace(/^Error invoking remote method '[^']*': (?:Error: )?/, "")
}

// localRunnerStatus says what a runner on this computer is doing.
export function localRunnerStatus(r: LocalRunner): string {
  switch (r.state) {
    case "running":
      return r.current ? `Working on ${r.current}` : "Waiting for tasks"
    case "starting":
      return "Starting…"
    case "signing-in":
      return "Waiting for you to approve this computer's sign-in"
    case "stopping":
      return "Stopping, handing its task back…"
    case "failed":
      return r.error ? `Stopped: ${r.error}` : "Stopped"
  }
}
