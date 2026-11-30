import { useQueryClient } from "@tanstack/react-query"
import { ChevronDown, ChevronsUpDown, Cpu, Hash, Home, KeyRound, LayoutGrid, LogIn, Monitor, Moon, Plus, Sun } from "lucide-react"
import { useTheme } from "next-themes"
import { useState } from "react"
import { Link, useLocation } from "react-router"
import { AddRunnerDialog } from "@/components/AddRunnerDialog"
import { Avatar, GroupMark } from "@/components/icons"
import { Logo } from "@/components/Logo"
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
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuBadge,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarRail,
} from "@/components/ui/sidebar"
import { accessToken } from "@/lib/api"
import { useGroups, useMe, useMyRunners, useProjects } from "@/lib/queries"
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
    <Sidebar collapsible="icon">
      <SidebarHeader>
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton asChild className="h-9 font-semibold">
              <Link to="/">
                <span className="flex size-6 shrink-0 items-center justify-center"><Logo small className="size-6" /></span>
                <span className="text-sm tracking-tight">jove</span>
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
          </SidebarMenu>
        </SidebarGroup>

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

        <SidebarGroup>
          <SidebarMenu>
            <SidebarMenuItem>
              <SidebarMenuButton onClick={() => setNewGroup(true)} className="text-muted-foreground" tooltip="New group">
                <Plus /> <span>New group</span>
              </SidebarMenuButton>
            </SidebarMenuItem>
          </SidebarMenu>
        </SidebarGroup>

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
  return (
    <Collapsible defaultOpen className="group/collapsible">
      <SidebarGroup>
        <SidebarGroupLabel asChild className="gap-2 pr-8">
          <CollapsibleTrigger>
            <GroupMark handle={owner} className="size-4 text-[9px]" />
            <span className="truncate">{label}</span>
            <ChevronDown className="ml-auto transition-transform group-data-[state=closed]/collapsible:-rotate-90" />
          </CollapsibleTrigger>
        </SidebarGroupLabel>
        {canCreate && (
          <SidebarGroupAction title="New project" onClick={onNewProject}>
            <Plus /> <span className="sr-only">New project</span>
          </SidebarGroupAction>
        )}
        <CollapsibleContent>
          <SidebarGroupContent>
            <SidebarMenu>
              <SidebarMenuItem>
                <SidebarMenuButton asChild isActive={pathname === `/${owner}`} tooltip={`${label} overview`}>
                  <Link to={`/${owner}`}>
                    <LayoutGrid /> <span>Overview</span>
                  </Link>
                </SidebarMenuButton>
              </SidebarMenuItem>
              {projects.map((p) => {
                const href = `/${p.owner}/${p.name}`
                return (
                  <SidebarMenuItem key={p.name}>
                    <SidebarMenuButton
                      asChild
                      tooltip={`${p.owner}/${p.name}`}
                      isActive={pathname === href || pathname.startsWith(href + "/")}
                    >
                      <Link to={href}>
                        <Hash /> <span>{p.name}</span>
                      </Link>
                    </SidebarMenuButton>
                  </SidebarMenuItem>
                )
              })}
            </SidebarMenu>
          </SidebarGroupContent>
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
  const state = !runner.online ? "offline" : runner.current ? "busy" : "idle"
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
        <SidebarMenuButton tooltip={`${runner.name} · ${state}`} className="cursor-default">
          {inner}
        </SidebarMenuButton>
      )}
      <SidebarMenuBadge className="font-normal text-muted-foreground">{state === "busy" ? `#${n}` : state}</SidebarMenuBadge>
    </SidebarMenuItem>
  )
}

function UserMenu() {
  const me = useMe()
  const qc = useQueryClient()
  const { setTheme } = useTheme()
  if (!me.data) return null
  const handle = me.data.handle
  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <SidebarMenuButton size="lg" className="data-[state=open]:bg-sidebar-accent">
              <Avatar name={handle} className="size-7 text-xs" />
              <div className="grid flex-1 text-left leading-tight">
                <span className="truncate text-[13px] font-medium">{handle}</span>
                <span className="truncate text-xs text-muted-foreground">Dev mode</span>
              </div>
              <ChevronsUpDown className="ml-auto size-4" />
            </SidebarMenuButton>
          </DropdownMenuTrigger>
          <DropdownMenuContent side="top" align="start" className="w-(--radix-dropdown-menu-trigger-width) min-w-56">
            <DropdownMenuLabel className="text-xs font-normal text-muted-foreground">
              Everyone with the access token is {handle} until GitHub sign-in lands.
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
            <DropdownMenuSeparator />
            <DropdownMenuItem disabled>
              <LogIn /> Sign in with GitHub (soon)
            </DropdownMenuItem>
            {accessToken.get() && (
              <DropdownMenuItem
                onClick={() => {
                  accessToken.clear()
                  qc.resetQueries()
                }}
              >
                <KeyRound /> Forget access token
              </DropdownMenuItem>
            )}
          </DropdownMenuContent>
        </DropdownMenu>
      </SidebarMenuItem>
    </SidebarMenu>
  )
}
