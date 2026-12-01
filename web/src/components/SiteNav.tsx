import type { ReactNode } from "react"
import { Link, useLocation } from "react-router"
import { Logo, Wordmark } from "@/components/Logo"
import { SITE_COLUMN } from "@/components/mode"
import { Button } from "@/components/ui/button"
import { useAuthStatus } from "@/lib/queries"
import { cn } from "@/lib/utils"

export const REPO = "https://github.com/grandimam/jove"

// Wrap is the website's content column.
export function Wrap({ children, className }: { children: ReactNode; className?: string }) {
  return <div className={cn(SITE_COLUMN, className)}>{children}</div>
}

// SiteNav is the website's top bar, the same on the landing page and on every
// page signed-out visitors browse (Explore, public groups and boards).
export function SiteNav({ className }: { className?: string }) {
  const { pathname, search } = useLocation()
  const landing = useAuthStatus().data?.landing
  const here = encodeURIComponent(pathname + search)
  const item = (active: boolean) => cn("transition-colors hover:text-foreground", active && "text-foreground")
  return (
    <header className={cn("sticky top-0 z-30 border-b bg-background/75 backdrop-blur-md", className)}>
      <Wrap className="flex h-14 items-center gap-7">
        <Link to="/" className="flex items-center gap-2 text-[15px]">
          <Logo small className="size-6" />
          <Wordmark />
        </Link>
        <nav className="hidden items-center gap-6 text-[13px] text-muted-foreground md:flex">
          <Link to="/explore" className={item(pathname.startsWith("/explore"))}>
            Explore
          </Link>
          {landing && (
            <a href={pathname === "/" ? "#how-it-works" : "/#how-it-works"} className={item(false)}>
              How it works
            </a>
          )}
          <a href={REPO} className={item(false)}>
            GitHub
          </a>
        </nav>
        <div className="ml-auto flex items-center gap-1">
          <Button asChild variant="ghost" size="sm" className="text-muted-foreground">
            <a href={`/auth/github/login?return_to=${pathname === "/" ? "%2F" : here}`}>Sign in</a>
          </Button>
          <Button asChild size="sm">
            <a href="/auth/github/login?return_to=%2F">Start a group</a>
          </Button>
        </div>
      </Wrap>
    </header>
  )
}
