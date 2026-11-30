import { SearchX } from "lucide-react"
import { Link } from "react-router"
import { Crumb, PageHeader } from "@/components/PageHeader"
import { EmptyState } from "@/components/states"
import { Button } from "@/components/ui/button"

export function NotFoundPage({ message }: { message?: string }) {
  return (
    <>
      <PageHeader>
        <Crumb>Not found</Crumb>
      </PageHeader>
      <div className="mx-auto w-full max-w-xl p-6 pt-16">
        <EmptyState
          icon={SearchX}
          title="Not found"
          action={
            <Button asChild variant="outline">
              <Link to="/">Go home</Link>
            </Button>
          }
        >
          {message ?? "There's nothing at this address, or you don't have access to it."}
        </EmptyState>
      </div>
    </>
  )
}
