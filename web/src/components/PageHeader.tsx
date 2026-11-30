import { ChevronRight } from "lucide-react"
import type { ReactNode } from "react"
import { Link } from "react-router"
import { Separator } from "@/components/ui/separator"
import { usePublicMode } from "@/components/mode"
import { SidebarTrigger } from "@/components/ui/sidebar"

export function PageHeader({ children, actions }: { children: ReactNode; actions?: ReactNode }) {
  const publicMode = usePublicMode()
  return (
    <header className="sticky top-12 z-20 flex h-12 shrink-0 items-center gap-2 border-b bg-background/95 px-3 backdrop-blur data-[app=true]:top-0" data-app={!publicMode}>
      {!publicMode && (
        <>
          <SidebarTrigger className="-ml-1 size-7" />
          <Separator orientation="vertical" className="mr-1 data-[orientation=vertical]:h-4" />
        </>
      )}
      <nav className="flex min-w-0 flex-1 items-center gap-1 text-[13px]">{children}</nav>
      {actions && <div className="flex shrink-0 items-center gap-2">{actions}</div>}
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
