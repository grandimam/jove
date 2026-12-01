import { Outlet } from "react-router"
import { AuthGate } from "@/components/AuthGate"
import { AppSidebar } from "@/components/AppSidebar"
import { PublicMode } from "@/components/mode"
import { SiteNav } from "@/components/SiteNav"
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
// groups get the website's nav, as on the landing page.
function Shell() {
  const { signedIn } = useViewer()
  if (signedIn) {
    return (
      <SidebarProvider>
        <AppSidebar />
        {/* Inset: the page floats on the sidebar's grey as a raised panel,
            which scrolls on its own so the sticky page header stays inside
            its rounded corners. */}
        <SidebarInset className="min-w-0 md:h-[calc(100svh-1rem)] md:overflow-y-auto md:border md:border-sidebar-border">
          <Outlet />
        </SidebarInset>
      </SidebarProvider>
    )
  }
  return (
    <PublicMode.Provider value={true}>
      <div className="flex min-h-svh flex-col">
        <SiteNav />
        <main className="flex flex-1 flex-col">
          <Outlet />
        </main>
      </div>
    </PublicMode.Provider>
  )
}
