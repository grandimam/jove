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
}

export function useProject() {
  return useOutletContext<ProjectContext>()
}
