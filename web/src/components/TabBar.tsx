import type { ReactNode } from "react"
import { NavLink } from "react-router"
import { SITE_COLUMN, usePublicMode } from "@/components/mode"
import { cn } from "@/lib/utils"

// TabBar is the strip of views under a page header (Board · List · …, or
// Groups · People). Anything passed as children sits at its right end.
export function TabBar({ tabs, children }: { tabs: { to: string; label: string; end?: boolean }[]; children?: ReactNode }) {
  const publicMode = usePublicMode()
  return (
    <div className="h-10 shrink-0 border-b">
      <div className={cn("flex h-full items-center gap-1", publicMode ? SITE_COLUMN : "px-3")}>
      {tabs.map((t) => (
        <NavLink
          key={t.label}
          to={t.to}
          end={t.end}
          className={({ isActive }) =>
            cn(
              "rounded-md px-2.5 py-1 text-[13px] text-muted-foreground transition-colors hover:bg-accent hover:text-foreground",
              isActive && "bg-accent font-medium text-foreground",
            )
          }
        >
          {t.label}
        </NavLink>
      ))}
      {children && <div className="ml-auto flex items-center gap-2">{children}</div>}
      </div>
    </div>
  )
}
