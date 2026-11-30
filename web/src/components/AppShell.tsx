import { Compass } from "lucide-react"
import { Link, Outlet, useLocation } from "react-router"
import { AuthGate } from "@/components/AuthGate"
import { AppSidebar } from "@/components/AppSidebar"
import { Logo } from "@/components/Logo"
import { PublicMode } from "@/components/mode"
import { Button } from "@/components/ui/button"
import { SidebarInset, SidebarProvider } from "@/components/ui/sidebar"
import { useViewer } from "@/lib/queries"

export function AppShell() {
  return (
    <AuthGate>
      <Shell />
    </AuthGate>
  )
}

// Signed-in people get the sidebar; signed-out visitors browsing public
// groups get a light top bar instead.
function Shell() {
  const { signedIn } = useViewer()
  if (signedIn) {
    return (
      <SidebarProvider>
        <AppSidebar />
        <SidebarInset className="min-w-0">
          <Outlet />
        </SidebarInset>
      </SidebarProvider>
    )
  }
  return (
    <PublicMode.Provider value={true}>
      <PublicTopBar />
      <main className="flex min-h-[calc(100svh-3rem)] flex-col">
        <Outlet />
      </main>
    </PublicMode.Provider>
  )
}

function PublicTopBar() {
  const { pathname, search } = useLocation()
  return (
    <header className="sticky top-0 z-30 flex h-12 items-center gap-4 border-b bg-sidebar px-4">
      <Link to="/" className="flex items-center gap-2 font-semibold tracking-tight">
        <Logo small className="size-6" /> jove
      </Link>
      <Link to="/explore" className="inline-flex items-center gap-1.5 text-[13px] text-muted-foreground hover:text-foreground">
        <Compass className="size-4" /> Explore
      </Link>
      <Button asChild size="sm" className="ml-auto h-7">
        <a href={`/auth/github/login?return_to=${encodeURIComponent(pathname + search)}`}>Sign in</a>
      </Button>
    </header>
  )
}
