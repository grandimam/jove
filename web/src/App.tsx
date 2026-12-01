import { QueryCache, QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { ThemeProvider } from "next-themes"
import { createBrowserRouter, RouterProvider } from "react-router"
import { AppShell } from "@/components/AppShell"
import { Toaster } from "@/components/ui/sonner"
import { TooltipProvider } from "@/components/ui/tooltip"
import { APIError, isSignedOut } from "@/lib/api"
import { keys } from "@/lib/queries"
import { HomePage } from "@/pages/HomePage"
import { NotFoundPage } from "@/pages/NotFoundPage"
import { ActivatePage } from "@/pages/ActivatePage"
import { ExplorePage } from "@/pages/ExplorePage"
import { InvitePage } from "@/pages/InvitePage"
import { OwnerPage } from "@/pages/OwnerPage"
import { BoardView } from "@/pages/project-views/BoardView"
import { InsightsTab } from "@/pages/project-views/InsightsTab"
import { ListView } from "@/pages/project-views/ListView"
import { RunnersView } from "@/pages/project-views/RunnersView"
import { SettingsView } from "@/pages/project-views/SettingsView"
import { LegacyTaskRedirect, ProjectLayout } from "@/pages/ProjectLayout"

const queryClient: QueryClient = new QueryClient({
  queryCache: new QueryCache({
    // A session that ends mid-visit sends you back to sign in.
    onError: (err, query) => {
      if (isSignedOut(err) && query.queryKey[0] !== keys.auth[0]) {
        queryClient.invalidateQueries({ queryKey: keys.auth })
      }
    },
  }),
  defaultOptions: {
    queries: {
      // Client errors (404, 403, ...) won't fix themselves; network blips might.
      retry: (count, err) => !(err instanceof APIError && err.status >= 400 && err.status < 500) && count < 2,
    },
  },
})

const router = createBrowserRouter([
  {
    element: <AppShell />,
    children: [
      { path: "/", element: <HomePage /> },
      { path: "/activate", element: <ActivatePage /> },
      { path: "/explore", element: <ExplorePage /> },
      { path: "/invite/:code", element: <InvitePage /> },
      { path: "/:owner", element: <OwnerPage /> },
      {
        path: "/:owner/:project",
        element: <ProjectLayout />,
        children: [
          { index: true, element: <BoardView /> },
          { path: "list", element: <ListView /> },
          { path: "runners", element: <RunnersView /> },
          { path: "insights", element: <InsightsTab /> },
          { path: "settings", element: <SettingsView /> },
          { path: ":number", element: <LegacyTaskRedirect /> },
        ],
      },
      { path: "*", element: <NotFoundPage /> },
    ],
  },
])

export function App() {
  return (
    <ThemeProvider attribute="class" defaultTheme="system" enableSystem disableTransitionOnChange>
      <QueryClientProvider client={queryClient}>
        <TooltipProvider delayDuration={300}>
          <RouterProvider router={router} />
          <Toaster position="bottom-right" />
        </TooltipProvider>
      </QueryClientProvider>
    </ThemeProvider>
  )
}
