import type { UseQueryResult } from "@tanstack/react-query"
import { useOutletContext } from "react-router"
import type { Project, Runner, Task } from "@/lib/types"

// ProjectContext is what the project layout shares with its tabs.
export interface ProjectContext {
  owner: string
  project: string
  info?: Project
  tasks: UseQueryResult<Task[], Error>
  runners: UseQueryResult<Runner[], Error>
  newTask: () => void
  canAdd: boolean // may add, cancel and retry tasks
  canRun: boolean // may start a runner for this project
}

export function useProject() {
  return useOutletContext<ProjectContext>()
}
