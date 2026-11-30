import { InsightsView } from "@/components/insights/InsightsView"
import { useProject } from "@/pages/project"

export function InsightsTab() {
  const { owner, project } = useProject()
  return (
    <div className="mx-auto w-full max-w-5xl p-6">
      <InsightsView owner={owner} project={project} />
    </div>
  )
}
