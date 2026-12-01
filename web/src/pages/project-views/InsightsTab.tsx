import { InsightsView } from "@/components/insights/InsightsView"
import { usePageClass } from "@/components/mode"
import { useProject } from "@/pages/project"

export function InsightsTab() {
  const pageClass = usePageClass("mx-auto w-full max-w-5xl p-6", "py-6")
  const { owner, project } = useProject()
  return (
    <div className={pageClass}>
      <InsightsView owner={owner} project={project} />
    </div>
  )
}
