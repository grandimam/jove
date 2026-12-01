import { ChevronRight } from "lucide-react"
import type { ReactNode } from "react"
import { Link } from "react-router"
import { Separator } from "@/components/ui/separator"
import { SITE_COLUMN, usePublicMode } from "@/components/mode"
import { SidebarTrigger } from "@/components/ui/sidebar"
import { cn } from "@/lib/utils"

// PageHeader is the bar at the top of a page: where you are, and what you
// can do there. Signed-in people get the sidebar toggle in it; signed-out
// visitors see it under the website's nav.
export function PageHeader({ children, actions }: { children: ReactNode; actions?: ReactNode }) {
  const publicMode = usePublicMode()
  return (
    <header data-slot="page-header" className={cn("sticky z-20 h-12 shrink-0 border-b bg-background/95 backdrop-blur", publicMode ? "top-14" : "top-0")}>
      <div className={cn("flex h-full items-center gap-2", publicMode ? SITE_COLUMN : "px-3")}>
        {!publicMode && (
          <>
            <SidebarTrigger className="-ml-1 size-7" />
            <Separator orientation="vertical" className="mr-1 data-[orientation=vertical]:h-4" />
          </>
        )}
        <nav className="flex min-w-0 flex-1 items-center gap-1 text-[13px]">{children}</nav>
        {actions && <div className="flex shrink-0 items-center gap-2">{actions}</div>}
      </div>
    </header>
  )
}

export function Crumb({ to, children }: { to?: string; children: ReactNode }) {
  if (!to) return <span className="truncate font-medium">{children}</span>
  return (
    <>
      <Link to={to} className="truncate text-muted-foreground hover:text-foreground">
        {children}
      </Link>
      <ChevronRight className="size-3.5 shrink-0 text-muted-foreground" />
    </>
  )
}
