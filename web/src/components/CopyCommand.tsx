import { Check, Copy } from "lucide-react"
import { useState } from "react"
import { Button } from "@/components/ui/button"
import { cn } from "@/lib/utils"

export function CopyCommand({ command, className }: { command: string; className?: string }) {
  const [copied, setCopied] = useState(false)
  return (
    <div className={cn("flex items-start gap-2 rounded-md border bg-muted/50 py-1.5 pr-1 pl-3 font-mono text-xs", className)}>
      <pre className="min-w-0 flex-1 overflow-x-auto py-1 whitespace-pre">{command}</pre>
      <Button
        size="icon"
        variant="ghost"
        className="size-7 shrink-0"
        aria-label="Copy"
        onClick={async () => {
          await navigator.clipboard.writeText(command)
          setCopied(true)
          setTimeout(() => setCopied(false), 1500)
        }}
      >
        {copied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
      </Button>
    </div>
  )
}
