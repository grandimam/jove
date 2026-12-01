import { useQueryClient } from "@tanstack/react-query"
import { ChevronDown, ChevronsUpDown, Compass, Cpu, Home, LogOut, Monitor, Moon, Plus, Sun } from "lucide-react"
import { useTheme } from "next-themes"
import { useState } from "react"
import { Link, useLocation } from "react-router"
import { AddRunnerDialog } from "@/components/AddRunnerDialog"
import { Avatar, GroupMark } from "@/components/icons"
import { Logo, Wordmark } from "@/components/Logo"
import { NewGroupDialog } from "@/components/NewGroupDialog"
import { NewProjectDialog } from "@/components/NewProjectDialog"
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupAction,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuAction,
  SidebarMenuBadge,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarRail,
} from "@/components/ui/sidebar"
import { api } from "@/lib/api"
import { useAuthStatus, useGroups, useMe, useMyRunners, useProjects } from "@/lib/queries"
import { restingFor, runnerState } from "@/lib/runners"
import type { Project, Runner } from "@/lib/types"
import { cn } from "@/lib/utils"

export function AppSidebar() {
  const { pathname } = useLocation()
  const me = useMe()
  const groups = useGroups()
  const projects = useProjects()
  const [newGroup, setNewGroup] = useState(false)
  const [newProjectFor, setNewProjectFor] = useState<string | null>(null)

  const projectsOf = (owner: string) => projects.data?.filter((p) => p.owner === owner) ?? []
  const personal = me.data ? projectsOf(me.data.handle) : []

  return (
    <Sidebar collapsible="icon" variant="inset">
      <SidebarHeader>
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton asChild className="h-9 font-semibold">
              <Link to="/">
                <span className="flex size-6 shrink-0 items-center justify-center"><Logo small className="size-6" /></span>
                <Wordmark className="text-sm" />
              </Link>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarHeader>

      <SidebarContent>
        <SidebarGroup>
          <SidebarMenu>
            <SidebarMenuItem>
              <SidebarMenuButton asChild isActive={pathname === "/"} tooltip="Home">
                <Link to="/">
                  <Home /> <span>Home</span>
                </Link>
              </SidebarMenuButton>
            </SidebarMenuItem>
            <SidebarMenuItem>
              <SidebarMenuButton asChild isActive={pathname.startsWith("/explore")} tooltip="Explore">
                <Link to="/explore">
                  <Compass /> <span>Explore</span>
                </Link>
              </SidebarMenuButton>
            </SidebarMenuItem>
          </SidebarMenu>
        </SidebarGroup>

        {/* One block for the groups, so they sit 12px apart: each section's own
            4px padding top and bottom, plus 4px between them. As separate
            sidebar groups they'd get 8px padding each and 8px between, 24px
            in all, which pulls a group's projects away from its name. */}
        <div className="flex flex-col gap-1">
        {groups.data?.map((g) => (
          <OwnerSection
            key={g.handle}
            owner={g.handle}
            label={g.display_name || g.handle}
            projects={projectsOf(g.handle)}
            pathname={pathname}
            canCreate={g.role === "owner" || g.role === "maintainer"}
            onNewProject={() => setNewProjectFor(g.handle)}
          />
        ))}
        {me.data && personal.length > 0 && (
          <OwnerSection
            owner={me.data.handle}
            label="Personal"
            projects={personal}
            pathname={pathname}
            canCreate
            onNewProject={() => setNewProjectFor(me.data!.handle)}
          />
        )}

        <SidebarGroup className="py-1">
          <SidebarMenu>
            <SidebarMenuItem>
              <SidebarMenuButton onClick={() => setNewGroup(true)} className="text-muted-foreground" tooltip="New group">
                <Plus /> <span>New group</span>
              </SidebarMenuButton>
            </SidebarMenuItem>
          </SidebarMenu>
        </SidebarGroup>
        </div>

        <RunnersSection />
      </SidebarContent>

      <SidebarFooter>
        <UserMenu />
      </SidebarFooter>
      <SidebarRail />

      <NewGroupDialog open={newGroup} onOpenChange={setNewGroup} />
      <NewProjectDialog
        open={newProjectFor !== null}
        onOpenChange={(open) => !open && setNewProjectFor(null)}
        defaultOwner={newProjectFor ?? undefined}
      />
    </Sidebar>
  )
}

function OwnerSection({
  owner,
  label,
  projects,
  pathname,
  canCreate,
  onNewProject,
}: {
  owner: string
  label: string
  projects: Project[]
  pathname: string
  canCreate: boolean
  onNewProject: () => void
}) {
  // The group's own row is its overview link. Projects indent so their # sits
  // under the group's name. The # is a muted text character, centred in the
  // icon slot, so it still marks each project when the sidebar collapses.
  return (
    <Collapsible defaultOpen className="group/collapsible">
      <SidebarGroup className="py-1">
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton
              asChild
              isActive={pathname === `/${owner}`}
              tooltip={label}
              className={cn("font-medium text-sidebar-accent-foreground", canCreate && "group-has-data-[sidebar=menu-action]/menu-item:pr-14")}
            >
              <Link to={`/${owner}`}>
                <GroupMark handle={owner} className="size-4 rounded-[4px] text-[10px]" />
                <span>{label}</span>
              </Link>
            </SidebarMenuButton>
            <CollapsibleTrigger asChild>
              <SidebarMenuAction title="Show or hide projects" className={cn("text-muted-foreground", canCreate && "right-7")}>
                <ChevronDown className="transition-transform group-data-[state=closed]/collapsible:-rotate-90" />
                <span className="sr-only">Show or hide {label}'s projects</span>
              </SidebarMenuAction>
            </CollapsibleTrigger>
            {canCreate && (
              <SidebarMenuAction title="New project" onClick={onNewProject} className="text-muted-foreground">
                <Plus /> <span className="sr-only">New project</span>
              </SidebarMenuAction>
            )}
          </SidebarMenuItem>
        </SidebarMenu>
        <CollapsibleContent>
          <SidebarMenu>
            {projects.map((p) => {
              const href = `/${p.owner}/${p.name}`
              return (
                <SidebarMenuItem key={p.name}>
                  <SidebarMenuButton
                    asChild
                    tooltip={`${p.owner}/${p.name}`}
                    isActive={pathname === href || pathname.startsWith(href + "/")}
                    className="group/project pl-6"
                  >
                    <Link to={href}>
                      <span
                        aria-hidden
                        className="w-4 shrink-0 text-center text-[15px] font-medium text-muted-foreground/80 group-data-[active=true]/project:text-sidebar-accent-foreground/60"
                      >
                        #
                      </span>
                      <span>{p.name}</span>
                    </Link>
                  </SidebarMenuButton>
                </SidebarMenuItem>
              )
            })}
          </SidebarMenu>
        </CollapsibleContent>
      </SidebarGroup>
    </Collapsible>
  )
}

function RunnersSection() {
  const runners = useMyRunners()
  const [adding, setAdding] = useState(false)
  const list = runners.data ?? []
  const online = list.filter((r) => r.online).length
  return (
    <SidebarGroup className="mt-auto">
      <SidebarGroupLabel>
        <span>Your runners</span>
        {list.length > 0 && <span className="ml-auto tabular-nums">{online}/{list.length}</span>}
      </SidebarGroupLabel>
      <SidebarGroupAction title="Add a runner" onClick={() => setAdding(true)} className={list.length > 0 ? "hidden" : undefined}>
        <Plus /> <span className="sr-only">Add a runner</span>
      </SidebarGroupAction>
      <SidebarMenu>
        {list.length === 0 ? (
          <SidebarMenuItem>
            <SidebarMenuButton onClick={() => setAdding(true)} className="text-muted-foreground" tooltip="Add a runner">
              <Cpu /> <span>Add a runner</span>
            </SidebarMenuButton>
          </SidebarMenuItem>
        ) : (
          list.map((r) => <RunnerItem key={r.name} runner={r} />)
        )}
      </SidebarMenu>
      <AddRunnerDialog open={adding} onOpenChange={setAdding} />
    </SidebarGroup>
  )
}

function RunnerItem({ runner }: { runner: Runner }) {
  const state = runnerState(runner)
  const [owner, project, n] = runner.current?.split(/[/#]/) ?? []
  const short = runner.name.split("/")[1] ?? runner.name
  const inner = (
    <>
      <span className="relative flex size-4 items-center justify-center">
        <span
          className={cn(
            "size-2 rounded-full",
            state === "busy" && "animate-pulse bg-running",
            state === "idle" && "bg-review",
            state === "resting" && "bg-running/50",
            state === "offline" && "bg-muted-foreground/50",
          )}
        />
      </span>
      <span className={cn(state === "offline" && "text-muted-foreground")}>{short}</span>
    </>
  )
  return (
    <SidebarMenuItem>
      {state === "busy" && owner ? (
        <SidebarMenuButton asChild tooltip={`${runner.name} · on ${runner.current}`}>
          <Link to={`/${owner}/${project}?task=${n}`}>{inner}</Link>
        </SidebarMenuButton>
      ) : (
        <SidebarMenuButton
          tooltip={`${runner.name} · ${state === "resting" ? `resting ${restingFor(runner)}` : state}`}
          className="cursor-default"
        >
          {inner}
        </SidebarMenuButton>
      )}
      <SidebarMenuBadge className="font-normal text-muted-foreground">{state === "busy" ? `#${n}` : state}</SidebarMenuBadge>
    </SidebarMenuItem>
  )
}

function UserMenu() {
  const me = useMe()
  const status = useAuthStatus()
  const qc = useQueryClient()
  const { setTheme } = useTheme()
  if (!me.data) return null
  const { handle, avatar_url: avatar, display_name: name, github_login: login } = me.data
  const dev = status.data?.dev
  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <SidebarMenuButton size="lg" className="data-[state=open]:bg-sidebar-accent">
              {avatar ? (
                <img src={avatar} alt="" className="size-7 shrink-0 rounded-full" />
              ) : (
                <Avatar name={handle} className="size-7 text-xs" />
              )}
              <div className="grid flex-1 text-left leading-tight">
                <span className="truncate text-[13px] font-medium">{name || handle}</span>
                <span className="truncate text-xs text-muted-foreground">{dev ? "Dev mode" : handle}</span>
              </div>
              <ChevronsUpDown className="ml-auto size-4" />
            </SidebarMenuButton>
          </DropdownMenuTrigger>
          <DropdownMenuContent side="top" align="start" className="w-(--radix-dropdown-menu-trigger-width) min-w-56">
            <DropdownMenuLabel className="text-xs font-normal text-muted-foreground">
              {dev ? "Local dev mode: everyone is this user." : login ? `Signed in with GitHub as ${login}` : `Signed in as ${handle}`}
            </DropdownMenuLabel>
            <DropdownMenuSeparator />
            <DropdownMenuItem onClick={() => setTheme("light")}>
              <Sun /> Light
            </DropdownMenuItem>
            <DropdownMenuItem onClick={() => setTheme("dark")}>
              <Moon /> Dark
            </DropdownMenuItem>
            <DropdownMenuItem onClick={() => setTheme("system")}>
              <Monitor /> System
            </DropdownMenuItem>
            {!dev && (
              <>
                <DropdownMenuSeparator />
                <DropdownMenuItem
                  onClick={async () => {
                    await api.logout()
                    qc.clear()
                    location.assign("/")
                  }}
                >
                  <LogOut /> Sign out
                </DropdownMenuItem>
              </>
            )}
          </DropdownMenuContent>
        </DropdownMenu>
      </SidebarMenuItem>
    </SidebarMenu>
  )
}
