import { Badge } from "@/components/ui/badge"
import { statusBadge } from "@/lib/status"
import { cn } from "@/lib/utils"

export function StatusBadge({ status, className }: { status: string; className?: string }) {
  return (
    <Badge variant="secondary" className={cn("border-transparent capitalize", statusBadge[status], className)}>
      {status}
    </Badge>
  )
}

export function Tag({ children }: { children: string }) {
  return (
    <span className="inline-flex h-5 items-center gap-1 rounded-full border px-2 text-[11px] text-muted-foreground">
      <span className="size-1.5 rounded-full bg-muted-foreground/60" />
      {children}
    </span>
  )
}
