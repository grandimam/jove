import { Outlet } from "react-router"
import { AuthGate } from "@/components/AuthGate"
import { AppSidebar } from "@/components/AppSidebar"
import { PublicMode } from "@/components/mode"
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
      <main className="flex min-h-svh flex-col">
        <Outlet />
      </main>
    </PublicMode.Provider>
  )
}
