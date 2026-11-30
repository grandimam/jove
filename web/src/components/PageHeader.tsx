import { ChevronRight, Compass } from "lucide-react"
import type { ReactNode } from "react"
import { Link, useLocation } from "react-router"
import { Logo } from "@/components/Logo"
import { Button } from "@/components/ui/button"
import { Separator } from "@/components/ui/separator"
import { usePublicMode } from "@/components/mode"
import { SidebarTrigger } from "@/components/ui/sidebar"

// PageHeader is the one bar at the top of every page. Signed-in people get
// the sidebar toggle; signed-out visitors get the logo, Explore and Sign in.
export function PageHeader({ children, actions }: { children: ReactNode; actions?: ReactNode }) {
  const publicMode = usePublicMode()
  const { pathname, search } = useLocation()
  return (
    <header className="sticky top-0 z-20 flex h-12 shrink-0 items-center gap-2 border-b bg-background/95 px-3 backdrop-blur">
      {publicMode ? (
        <>
          <Link to="/" className="flex items-center gap-2 pr-1 text-[13px] font-semibold tracking-tight">
            <Logo small className="size-5" /> jove
          </Link>
          {!pathname.startsWith("/explore") && (
            <Link
              to="/explore"
              className="hidden items-center gap-1.5 rounded-md px-2 py-1 text-[13px] text-muted-foreground hover:bg-accent hover:text-foreground sm:inline-flex"
            >
              <Compass className="size-3.5" /> Explore
            </Link>
          )}
          <Separator orientation="vertical" className="mx-1 data-[orientation=vertical]:h-4" />
        </>
      ) : (
        <>
          <SidebarTrigger className="-ml-1 size-7" />
          <Separator orientation="vertical" className="mr-1 data-[orientation=vertical]:h-4" />
        </>
      )}
      <nav className="flex min-w-0 flex-1 items-center gap-1 text-[13px]">{children}</nav>
      {actions && <div className="flex shrink-0 items-center gap-2">{actions}</div>}
      {publicMode && !actions && (
        <Button asChild size="sm" className="h-7">
          <a href={`/auth/github/login?return_to=${encodeURIComponent(pathname + search)}`}>Sign in</a>
        </Button>
      )}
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
